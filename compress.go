package main

import (
	"context"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/KarpelesLab/gowebp"
	"github.com/disintegration/imaging"
	_ "golang.org/x/image/webp"
)

type Config struct {
	SrcPaths  []string // 一个或多个源目录/图片/RAW/视频文件
	DstPath   string
	Ratio     float64
	Quality   int
	MaxDim    int
	Recursive bool
	Workers   int
	Overwrite bool

	// 输出布局：true 时在输出目录中复刻源的目录结构；false 时全部平铺在输出目录
	PreserveStructure bool

	// 输出到源文件夹：把结果写到每个源文件所在目录（忽略 DstPath 与 PreserveStructure）
	OutputToSource bool

	// 媒体类型开关（大类型；为 true 表示该类别参与处理）
	EnableImage bool
	EnableRaw   bool
	EnableVideo bool
	EnableAudio bool

	// 具体格式筛选：EnabledExts 为允许的扩展名集合（小写、含点）。
	// 为 nil 时退回到仅按 EnableXxx 大类型开关判断（兼容旧调用/测试）。
	EnabledExts map[string]bool
	// CustomExtKind 记录自定义扩展名（不在内置表中）归属的媒体类型。
	CustomExtKind map[string]mediaKind

	// 过滤条件（选择性压缩）
	// 文件大小按媒体类型分别设置（字节，0 表示不限）：图片/RAW/视频/音频各自区间，
	// 避免出现“这个大小限制到底卡谁”的歧义。
	ImageMinSize int64
	ImageMaxSize int64
	RawMinSize   int64
	RawMaxSize   int64
	VideoMinSize int64
	VideoMaxSize int64
	AudioMinSize int64
	AudioMaxSize int64

	ModifiedAfter  time.Time // 修改时间不早于该时刻（含），零值表示不限
	ModifiedBefore time.Time // 修改时间早于该时刻（不含，即上界），零值表示不限
	NamePattern    string    // 文件名通配（不区分大小写，匹配文件名），空表示不限

	// 排除规则（仅匹配文件名/目录名，不改变类型筛选）。ExcludePresets 置入
	// "archive"（压缩包）与 "cache"（缓存/构建目录）等预设；ExcludePatterns 为
	// 自定义规则，默认按文件名通配（* ?），形如 /re/ 的规则按正则（不区分大小写）。
	ExcludePresets  []string
	ExcludePatterns []string
	// compiledExcludes 预编译的排除正则（由 validate 填充，避免热路径重复编译）。
	compiledExcludes []compiledExclude

	// 视频参数
	VideoCRF       int    // 0 表示默认(23)
	VideoPreset    string // 留空默认 veryfast
	VideoAudioCopy bool

	// 音频参数
	AudioFormat  string // 输出格式，如 mp3/m4a/flac/wav/flac；空则 mp3
	AudioBitrate int    // 码率 kbps（对无损格式忽略）；0 则默认

	// 图片输出格式：空表示保持源格式；否则转换为指定格式（如 jpg/png/webp）。
	ImageFormat string

	// 元数据保留策略（界面默认全勾）。
	// KeepShootInfo：把源文件的 EXIF（拍摄时间、相机、GPS）写进 JPEG 输出；
	// KeepFileTimes：把源文件的创建/修改/访问时间复制到输出；
	// UseShootTime：源文件时间明显晚于拍摄时间时，改用拍摄时间（修正“拷贝时间”）。
	KeepShootInfo bool
	KeepFileTimes bool
	UseShootTime  bool

	// 外部工具路径（留空则自动探测）
	FFmpegPath  string
	FFprobePath string
	DCrawPath   string
	MagickPath  string
}

// compiledExclude 预编译的排除规则：preset 为预设名（archive/cache）时按预设
// 判断；isRegex 标记是否为正则模式，re 为编译后的正则；pattern 为通配符模式。
type compiledExclude struct {
	preset  string
	isRegex bool
	re      *regexp.Regexp
	pattern string // 通配符模式（非正则时使用）
}

// mapMetadataArgs 决定 ffmpeg 是否搬运源文件的全局元数据。
// 勾选「保留拍摄信息」时用 -map_metadata 0（带上 creation_time、GPS 等）；
// 关闭时用 -1 明确清空，避免“开关关了元数据还在”的口径不一致。
// 视频流里的旋转矩阵不受影响（重编码时已按 autorotate 转正）。
func mapMetadataArgs(cfg Config) []string {
	if cfg.KeepShootInfo {
		return []string{"-map_metadata", "0"}
	}
	return []string{"-map_metadata", "-1"}
}

// typeEnabled 判断某媒体类型的大类开关是否被启用（选择性压缩）。
func (cfg Config) typeEnabled(k mediaKind) bool {
	switch k {
	case kindImage:
		return cfg.EnableImage
	case kindRaw:
		return cfg.EnableRaw
	case kindVideo:
		return cfg.EnableVideo
	case kindAudio:
		return cfg.EnableAudio
	}
	return false
}

// sizeRange 返回某媒体类型的文件大小上下限（字节，0 表示不限）。
// 未知类型不设限：类型筛选已经在 extAllowed 里拦掉了。
func (cfg Config) sizeRange(k mediaKind) (min, max int64) {
	switch k {
	case kindImage:
		return cfg.ImageMinSize, cfg.ImageMaxSize
	case kindRaw:
		return cfg.RawMinSize, cfg.RawMaxSize
	case kindVideo:
		return cfg.VideoMinSize, cfg.VideoMaxSize
	case kindAudio:
		return cfg.AudioMinSize, cfg.AudioMaxSize
	}
	return 0, 0
}

// kindOfPath 判定文件所属媒体类型，优先使用自定义扩展名映射。
func (cfg Config) kindOfPath(path string) mediaKind {
	ext := strings.ToLower(filepath.Ext(path))
	if k, ok := cfg.CustomExtKind[ext]; ok && k != kindUnknown {
		return k
	}
	return kindOf(ext)
}

// extAllowed 判断某扩展名（小写、含点）是否允许处理：既要通过具体格式筛选，
// 也要其所属大类型处于启用状态。
func (cfg Config) extAllowed(ext string) bool {
	ext = strings.ToLower(ext)
	if !cfg.typeEnabled(cfg.kindOfPath("x" + ext)) {
		return false
	}
	if cfg.EnabledExts == nil || cfg.EnabledExts[ext] {
		return true
	}
	// 内置但界面没有单独列出的后缀（.mxf/.vob/.x3f/.ape 等）按大类放行，
	// 即界面语义上的“其他”项，避免这些格式被白名单静默漏掉。
	return miscExtSet[ext]
}

// 排除预设置：archive 按扩展名、cache 按路径中的目录名判断。
var archiveExts = map[string]bool{
	".zip": true, ".rar": true, ".7z": true, ".tar": true, ".gz": true,
	".bz2": true, ".xz": true, ".tgz": true, ".tbz2": true, ".cab": true,
}

var cacheDirs = map[string]bool{
	"node_modules": true, "__pycache__": true, ".cache": true, ".git": true,
	".svn": true, ".hg": true, ".idea": true, ".vscode": true, "dist": true,
	"build": true, ".gradle": true, "target": true, "venv": true, ".venv": true,
}

// isRegexRule 判断自定义排除规则是否为正则形式（/.../）。
func isRegexRule(pat string) bool {
	return len(pat) >= 2 && strings.HasPrefix(pat, "/") && strings.HasSuffix(pat, "/")
}

// excludedByCompiled 使用 validate 预编译的规则判断路径是否命中（预设与自定义规则
// 统一走这一条通道，避免热路径重复编译正则）。
func (cfg Config) excludedByCompiled(path string) bool {
	name := filepath.Base(path)
	low := strings.ToLower(name)
	ext := strings.ToLower(filepath.Ext(name))
	for _, ce := range cfg.compiledExcludes {
		switch ce.preset {
		case "archive":
			if archiveExts[ext] {
				return true
			}
			continue
		case "cache":
			for _, part := range strings.Split(filepath.ToSlash(path), "/") {
				if cacheDirs[strings.ToLower(part)] {
					return true
				}
			}
			continue
		}
		if ce.isRegex {
			if regexMatchSafe(ce.re, name) {
				return true
			}
		} else if ok, err := filepath.Match(ce.pattern, low); err == nil && ok {
			return true
		}
	}
	return false
}

// regexMatchTimeoutConst 是单次正则匹配的超时时间，防止恶意正则导致灾难性回溯。
const regexMatchTimeoutConst = 100 * time.Millisecond

// looksDangerous 静态检测正则是否可能导致灾难性回溯（ReDoS）。
// 典型危险模式：嵌套量词，如 (a+)+、(a*)*、(a|aa)+。
// 这类模式对特定输入会指数级展开，虽然 regexMatchSafe 有超时兜底，
// 但提前拒绝能从源头减少 goroutine 泄漏。
func looksDangerous(re *regexp.Regexp) bool {
	src := re.String()
	// 栈中每项记录对应括号内是否含量词。
	// 当闭括号后紧跟量词、且括号内含量词时，判定为危险。
	type frame struct {
		hasQuantifier bool
	}
	var stack []frame
	for i := 0; i < len(src); i++ {
		switch src[i] {
		case '(':
			stack = append(stack, frame{})
		case ')':
			if len(stack) == 0 {
				continue
			}
			f := &stack[len(stack)-1]
			// 检查闭括号后是否紧跟量词
			if i+1 < len(src) {
				next := src[i+1]
				if next == '+' || next == '*' || next == '?' {
					if f.hasQuantifier {
						return true // 嵌套量词：(a+)+
					}
				}
			}
			stack = stack[:len(stack)-1]
		case '+', '*', '?':
			if len(stack) > 0 {
				stack[len(stack)-1].hasQuantifier = true
			}
		}
	}
	return false
}

// regexMatchSafe 在 goroutine 中执行正则匹配，超时则返回 false（防 ReDoS）。
// 注意：select 的 done 分支必须接住值并直接返回——若先消费再在下方二次
// `<-done`，会因 goroutine 只发送一次而永久阻塞（历史死锁 bug）。
func regexMatchSafe(re *regexp.Regexp, s string) bool {
	done := make(chan bool, 1)
	go func() {
		done <- re.MatchString(s)
	}()
	select {
	case v := <-done:
		return v // 正常返回
	case <-time.After(regexMatchTimeoutConst):
		return false // 超时：视为不匹配，避免冻结
	}
}

// passFilter 判断文件是否通过类型 / 大小 / 修改时间 / 文件名过滤。
// fi 可为 nil，此时会自行 os.Stat。
func (cfg Config) passFilter(path string, fi os.FileInfo) bool {
	if !cfg.extAllowed(filepath.Ext(path)) {
		return false
	}
	// 预设（archive/cache）与自定义规则统一走预编译通道。
	if cfg.excludedByCompiled(path) {
		return false
	}
	if fi == nil {
		var err error
		fi, err = os.Stat(path)
		if err != nil {
			return false
		}
	}
	if fi.IsDir() {
		return false
	}
	sz := fi.Size()
	// 大小限制按文件所属类型取对应的区间：图片的“小于 1MB 跳过”不该影响视频。
	if lo, hi := cfg.sizeRange(cfg.kindOfPath(path)); (lo > 0 && sz < lo) || (hi > 0 && sz > hi) {
		return false
	}
	mt := fi.ModTime()
	if !cfg.ModifiedAfter.IsZero() && mt.Before(cfg.ModifiedAfter) {
		return false
	}
	if !cfg.ModifiedBefore.IsZero() && !mt.Before(cfg.ModifiedBefore) {
		return false
	}
	if cfg.NamePattern != "" {
		ok, err := filepath.Match(strings.ToLower(cfg.NamePattern), strings.ToLower(filepath.Base(path)))
		if err != nil || !ok {
			return false
		}
	}
	return true
}

type jobResult struct {
	src     string
	dst     string
	saved   int64
	skipped bool
	err     error
	raw     rawMode // RAW 文件的解码方式（非 RAW 为 rawModeNone）
	note    string  // 结果补充说明（如“RAW 全解码（dcraw）”）
}

// expandEnabledExts 把界面提交的主扩展名展开为同组全部别名。
// 例如勾选 .jpg 时 .jpeg 也要处理；显式提交的别名状态优先保留。
func (c *Config) expandEnabledExts() {
	if c.EnabledExts == nil {
		return
	}
	expanded := make(map[string]bool, len(c.EnabledExts))
	for ext, on := range c.EnabledExts {
		expanded[strings.ToLower(strings.TrimSpace(ext))] = on
	}
	for _, k := range []mediaKind{kindImage, kindRaw, kindVideo, kindAudio} {
		for _, o := range extOptions(k) {
			if !expanded[o.Primary] {
				continue
			}
			for _, alias := range o.Exts {
				if _, exists := expanded[alias]; !exists {
					expanded[alias] = true
				}
			}
		}
	}
	c.EnabledExts = expanded
}

// validate 校验配置并预编译排除规则。注意：必须使用指针接收者，
// 否则编译结果（compiledExcludes）写不回调用方，规则将静默失效。
func (c *Config) validate() error {
	if len(c.SrcPaths) == 0 {
		return errors.New("未指定源目录")
	}
	if c.DstPath == "" && !c.OutputToSource {
		return errors.New("未指定输出目录")
	}
	// 界面上的“jpg/jpeg”等选项只提交主扩展名（.jpg），但 .jpeg 等别名
	// 也应一并处理。这里按 extOptions 展开别名；显式提交的条目优先保留。
	c.expandEnabledExts()
	absDst, _ := filepath.Abs(c.DstPath)
	for _, sp := range c.SrcPaths {
		if strings.TrimSpace(sp) == "" {
			return errors.New("源路径不能为空")
		}
		info, err := os.Stat(sp)
		if err != nil {
			return fmt.Errorf("源路径不存在或不可访问: %v", err)
		}
		if info.IsDir() {
			if !c.OutputToSource {
				absSrc, _ := filepath.Abs(sp)
				if pathsNested(absSrc, absDst) {
					return errors.New("输出目录不能在源目录内部: " + absDst)
				}
			}
			continue
		}
		switch c.kindOfPath(sp) {
		case kindUnknown:
			return fmt.Errorf("不支持的文件类型: %s", sp)
		case kindImage, kindRaw, kindVideo, kindAudio:
			if !c.extAllowed(filepath.Ext(sp)) {
				return fmt.Errorf("未启用该类型处理（或格式未勾选）: %s", sp)
			}
		}
	}
	if c.Ratio <= 0 || c.Ratio > 1 {
		return fmt.Errorf("无效的压缩比例 %v（应为 0<r<=1）", c.Ratio)
	}
	if c.Quality < 1 || c.Quality > 100 {
		return fmt.Errorf("无效的 JPEG 质量 %d（应为 1-100）", c.Quality)
	}
	if c.MaxDim < 0 {
		return fmt.Errorf("无效的最大边长 %d", c.MaxDim)
	}
	if c.Workers < 1 {
		return fmt.Errorf("无效的并发数 %d", c.Workers)
	}
	if c.VideoCRF < 0 || c.VideoCRF > 51 {
		return fmt.Errorf("无效的视频质量 CRF %d（0 表示默认，范围 1-51）", c.VideoCRF)
	}
	if p := strings.TrimSpace(c.VideoPreset); p != "" {
		validPresets := map[string]bool{
			"ultrafast": true, "superfast": true, "veryfast": true, "faster": true,
			"fast": true, "medium": true, "slow": true, "slower": true, "veryslow": true,
			"placebo": true,
		}
		if !validPresets[strings.ToLower(p)] {
			return fmt.Errorf("无效的视频预设 %q（可选：ultrafast~placebo）", c.VideoPreset)
		}
	}
	if f := normalizeAudioFormat(c.AudioFormat); audioCodecs[f] == "" {
		return fmt.Errorf("不支持的音频输出格式 %q（可用：%s）", c.AudioFormat, strings.Join(sortedExts(audioExts), " "))
	}
	imgFmt := normalizeImageFormat(c.ImageFormat)
	if imgFmt != "" && !imageFormats[imgFmt] {
		return fmt.Errorf("不支持的图片输出格式 %q（可用：%s）", c.ImageFormat, strings.Join(sortedExts(imageFormats), " "))
	}
	// “原格式”下输出扩展名沿用源扩展名。若自定义的图片输入扩展名无法确定输出编码，
	// 提前报错，避免逐个文件失败在 imaging.Open/编码环节。
	if imgFmt == "" {
		for ext, k := range c.CustomExtKind {
			if k == kindImage && !imageFormats[strings.TrimPrefix(strings.ToLower(ext), ".")] {
				return fmt.Errorf("图片自定义扩展名 %q 无法确定输出格式，请选择“图片输出格式”后再试", ext)
			}
		}
	}
	if c.AudioBitrate < 0 {
		return errors.New("音频码率不能为负数")
	}
	// 四类文件大小的上下限各自校验：负数或下限大于上限都要在开跑前拦住。
	for _, k := range []mediaKind{kindImage, kindRaw, kindVideo, kindAudio} {
		lo, hi := c.sizeRange(k)
		if lo < 0 || hi < 0 {
			return fmt.Errorf("%s的文件大小不能为负数", k)
		}
		if hi > 0 && lo > hi {
			return fmt.Errorf("%s的最小文件大小不能大于最大文件大小", k)
		}
	}
	if !c.ModifiedAfter.IsZero() && !c.ModifiedBefore.IsZero() && !c.ModifiedAfter.Before(c.ModifiedBefore) {
		return errors.New("起始日期不能晚于结束日期")
	}
	if c.NamePattern != "" {
		if _, err := filepath.Match(strings.ToLower(c.NamePattern), "x"); err != nil {
			return fmt.Errorf("无效的文件名通配符 %q", c.NamePattern)
		}
	}
	// 预编译排除规则（预设 + 自定义），避免热路径中每文件重复编译正则。
	c.compiledExcludes = c.compiledExcludes[:0]
	for _, p := range c.ExcludePresets {
		switch strings.ToLower(strings.TrimSpace(p)) {
		case "archive", "cache":
			c.compiledExcludes = append(c.compiledExcludes, compiledExclude{preset: strings.ToLower(strings.TrimSpace(p))})
		}
	}
	for _, pat := range c.ExcludePatterns {
		pat = strings.TrimSpace(pat)
		if pat == "" {
			continue
		}
		if isRegexRule(pat) {
			re, err := regexp.Compile("(?i)" + pat[1:len(pat)-1])
			if err != nil {
				return fmt.Errorf("无效的排除正则 %q：%v", pat, err)
			}
			if looksDangerous(re) {
				return fmt.Errorf("排除正则 %q 可能导致灾难性回溯，请简化模式", pat)
			}
			c.compiledExcludes = append(c.compiledExcludes, compiledExclude{isRegex: true, re: re})
			continue
		}
		if _, err := filepath.Match(strings.ToLower(pat), "x"); err != nil {
			return fmt.Errorf("无效的排除通配符 %q", pat)
		}
		c.compiledExcludes = append(c.compiledExcludes, compiledExclude{isRegex: false, pattern: strings.ToLower(pat)})
	}
	return nil
}

// excludeWithoutFFmpeg 在缺少 ffmpeg 时把视频/音频从本次任务里剔除，返回要提示的文案。
// 前端已按置灰状态排除过一次，这里是兜底：直接调用核心逻辑、或处理途中工具被移走时，
// 也不至于让整批文件逐个报“未找到 ffmpeg”，最后以失败收场。
func excludeWithoutFFmpeg(cfg *Config, tools Tools) []string {
	if tools.HasFFmpeg() {
		return nil
	}
	var msgs []string
	if cfg.EnableVideo {
		msgs = append(msgs, "未找到 ffmpeg：本次跳过视频文件（可在「依赖工具」页指定 ffmpeg.exe）")
	}
	if cfg.EnableAudio {
		msgs = append(msgs, "未找到 ffmpeg：本次跳过音频文件（可在「依赖工具」页指定 ffmpeg.exe）")
	}
	cfg.EnableVideo = false
	cfg.EnableAudio = false
	return msgs
}

type srcItem struct {
	src string
	rel string
	fi  os.FileInfo // 扫描阶段已获取的 FileInfo，避免处理时重复 os.Stat
}

// classifySources 把源列表拆分为“媒体文件”和“目录”，返回绝对路径。
func classifySources(cfg Config) (files []string, dirs []string, err error) {
	for _, sp := range cfg.SrcPaths {
		if strings.TrimSpace(sp) == "" {
			continue
		}
		ap, aerr := filepath.Abs(sp)
		if aerr == nil {
			sp = ap
		}
		info, serr := os.Stat(sp)
		if serr != nil {
			return nil, nil, fmt.Errorf("源路径不存在或不可访问: %v", serr)
		}
		if info.IsDir() {
			dirs = append(dirs, filepath.Clean(sp))
			continue
		}
		switch cfg.kindOfPath(sp) {
		case kindUnknown:
			return nil, nil, fmt.Errorf("不支持的文件类型: %s", sp)
		case kindImage, kindRaw, kindVideo, kindAudio:
			if !cfg.extAllowed(filepath.Ext(sp)) {
				return nil, nil, fmt.Errorf("未启用该类型处理（或格式未勾选）: %s", sp)
			}
		}
		files = append(files, filepath.Clean(sp))
	}
	if len(files) == 0 && len(dirs) == 0 {
		return nil, nil, errors.New("未指定有效源")
	}
	return files, dirs, nil
}

// commonParent 返回多个(绝对)路径的公共祖先目录。
func commonParent(paths []string) string {
	var abs []string
	for _, p := range paths {
		if strings.TrimSpace(p) == "" {
			continue
		}
		ap, err := filepath.Abs(p)
		if err != nil {
			ap = p
		}
		abs = append(abs, filepath.Clean(ap))
	}
	if len(abs) == 0 {
		return ""
	}
	if len(abs) == 1 {
		return abs[0]
	}

	sep := string(filepath.Separator)
	split := func(s string) []string {
		parts := strings.Split(s, sep)
		if len(parts) > 0 && parts[len(parts)-1] == "" {
			parts = parts[:len(parts)-1]
		}
		return parts
	}

	first := split(abs[0])
	n := len(first)
	for _, p := range abs[1:] {
		parts := split(p)
		k := 0
		for k < n && k < len(parts) && parts[k] == first[k] {
			k++
		}
		n = k
		if n == 0 {
			break
		}
	}
	if n == 0 {
		if v := filepath.VolumeName(abs[0]); v != "" {
			return v + sep
		}
		return filepath.Dir(abs[0])
	}
	prefix := first[:n]
	if n == 1 && strings.HasSuffix(first[0], ":") {
		return first[0] + sep
	}
	return strings.Join(prefix, sep)
}

// pathsNested 判断 child 是否位于 parent 内部（含相等）。
// Windows 路径不区分大小写，必须先统一大小写再算相对路径，否则
// "D://Photos" 与 "d://photos//out" 会被当成两个无关目录，嵌套校验形同虚设。
func pathsNested(parent, child string) bool {
	if parent == "" || child == "" {
		return false
	}
	if runtime.GOOS == "windows" {
		parent, child = strings.ToLower(parent), strings.ToLower(child)
	}
	rel, err := filepath.Rel(parent, child)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// outputName 返回源文件对应的输出文件名（RAW→jpg、视频→mp4、音频→所选格式，
// 图片→所选输出格式或保持原名，其余保持原名）。
func (cfg Config) outputName(src string) string {
	switch cfg.kindOfPath(src) {
	case kindVideo:
		return replaceExt(filepath.Base(src), ".mp4")
	case kindRaw:
		return replaceExt(filepath.Base(src), ".jpg")
	case kindAudio:
		return replaceExt(filepath.Base(src), "."+normalizeAudioFormat(cfg.AudioFormat))
	case kindImage:
		if f := normalizeImageFormat(cfg.ImageFormat); f != "" {
			return replaceExt(filepath.Base(src), "."+f)
		}
	}
	return filepath.Base(src)
}

// safeJoin 将 name 拼接到 baseDir 下，并确保结果仍在 baseDir 内部（防路径穿越）。
// 如果拼接后逃逸 baseDir，则回退到 baseDir 根目录下的文件名。
func safeJoin(baseDir, name string) string {
	joined := filepath.Join(baseDir, name)
	cleanBase := filepath.Clean(baseDir)
	cleanJoined := filepath.Clean(joined)
	rel, err := filepath.Rel(cleanBase, cleanJoined)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		// 逃逸了：直接用 baseDir 下的文件名（仅取 Base 部分）
		return filepath.Join(cleanBase, filepath.Base(name))
	}
	return joined
}

func (cfg Config) outputPath(absDst, rel, src string) string {
	return safeJoin(absDst, filepath.Join(filepath.Dir(rel), cfg.outputName(src)))
}

// sourceSideOutput 返回“输出到源文件夹”时某文件的目标路径（与源文件同目录）。
// 当目标与源文件同名时（例如同格式再压缩），追加 _compressed 后缀以避免覆盖源文件。
func (cfg Config) sourceSideOutput(src string) string {
	dir := filepath.Dir(src)
	name := cfg.outputName(src)
	if strings.EqualFold(filepath.Clean(filepath.Join(dir, name)), filepath.Clean(src)) {
		ext := filepath.Ext(name)
		name = strings.TrimSuffix(name, ext) + "_compressed" + ext
	}
	return safeJoin(dir, name)
}

func replaceExt(p, ext string) string {
	return strings.TrimSuffix(p, filepath.Ext(p)) + ext
}

// avoidSelfOverwrite 在输出路径与源文件是同一个文件时追加 _compressed 后缀。
// 场景：源选了单个文件、输出目录正好是它所在目录、格式又保持原样。
// 不处理的话，“覆盖”模式下会把源文件本身写掉，原图就没了。
func avoidSelfOverwrite(dst, src string) string {
	da, err1 := filepath.Abs(dst)
	sa, err2 := filepath.Abs(src)
	if err1 != nil || err2 != nil {
		return dst
	}
	if !strings.EqualFold(filepath.Clean(da), filepath.Clean(sa)) {
		return dst
	}
	ext := filepath.Ext(dst)
	return strings.TrimSuffix(dst, ext) + "_compressed" + ext
}

func compressImage(ctx context.Context, cfg Config, rep Reporter) error {
	var absDst string
	if !cfg.OutputToSource {
		d, err := filepath.Abs(cfg.DstPath)
		if err != nil || d == "" {
			d = cfg.DstPath
		}
		if d == "" {
			return errors.New("未指定输出目录")
		}
		if err := os.MkdirAll(d, 0755); err != nil {
			return fmt.Errorf("创建输出目录 %s 失败: %v", d, err)
		}
		absDst = d
	}

	tools := DiscoverTools().resolve(cfg)

	// 缺 ffmpeg 时视频/音频无法处理，先把它们从本次任务里剔掉并说明原因。
	for _, msg := range excludeWithoutFFmpeg(&cfg, tools) {
		reportWarn(rep, msg)
	}

	files, dirs, err := classifySources(cfg)
	if err != nil {
		return err
	}

	var anchors []string
	anchors = append(anchors, dirs...)
	for _, f := range files {
		anchors = append(anchors, filepath.Dir(f))
	}
	base := commonParent(anchors)

	var items []srcItem
	seen := map[string]bool{}
	add := func(path string, fi os.FileInfo) {
		ap, aerr := filepath.Abs(path)
		if aerr != nil {
			ap = filepath.Clean(path)
		}
		key := filepath.Clean(ap)
		if seen[key] {
			return
		}
		seen[key] = true
		rel, rerr := filepath.Rel(base, filepath.Clean(path))
		if rerr != nil {
			rel = filepath.Base(path)
		}
		if !cfg.PreserveStructure {
			rel = filepath.Base(path)
		}
		items = append(items, srcItem{src: path, rel: rel, fi: fi})
	}

	for _, d := range dirs {
		if cfg.Recursive {
			if werr := filepath.Walk(d, func(path string, fi os.FileInfo, err error) error {
				if err != nil {
					return err
				}
				// 跳过符号链接，防止处理输出目录之外的文件。
				if fi.Mode()&os.ModeSymlink != 0 {
					if fi.IsDir() {
						return filepath.SkipDir
					}
					return nil
				}
				if fi.IsDir() {
					if strings.EqualFold(filepath.Clean(path), filepath.Clean(absDst)) {
						return filepath.SkipDir
					}
					return nil
				}
				if cfg.passFilter(path, fi) {
					add(path, fi)
				}
				return nil
			}); werr != nil {
				return werr
			}
		} else {
			entries, rerr := os.ReadDir(d)
			if rerr != nil {
				return rerr
			}
			for _, e := range entries {
				if e.IsDir() {
					continue
				}
				// 跳过符号链接。
				if e.Type()&os.ModeSymlink != 0 {
					continue
				}
				fi, ierr := e.Info()
				if ierr != nil {
					continue
				}
				p := filepath.Join(d, e.Name())
				if cfg.passFilter(p, fi) {
					add(p, fi)
				}
			}
		}
	}
	for _, f := range files {
		fi, serr := os.Stat(f)
		if serr != nil {
			continue
		}
		if cfg.passFilter(f, fi) {
			add(f, fi)
		}
	}

	sort.Slice(items, func(i, j int) bool { return items[i].src < items[j].src })

	workers := cfg.Workers
	for _, it := range items {
		if k := cfg.kindOfPath(it.src); k == kindVideo || k == kindAudio {
			if workers > 2 {
				workers = 2
			}
			break
		}
	}

	total := len(items)
	if rep != nil {
		rep.OnStart(total)
	}
	if total == 0 {
		if rep != nil {
			rep.OnFinish(Stats{})
		}
		return nil
	}

	start := time.Now()
	sem := make(chan struct{}, workers)
	var (
		mu      sync.Mutex
		wg      sync.WaitGroup
		results = make([]jobResult, 0, total)
		done    int
	)

	seenDst := map[string]bool{}
loop:
	for _, it := range items {
		select {
		case <-ctx.Done():
			break loop
		case sem <- struct{}{}:
		}

		var dst string
		if cfg.OutputToSource {
			dst = cfg.sourceSideOutput(it.src)
		} else {
			dst = avoidSelfOverwrite(cfg.outputPath(absDst, it.rel, it.src), it.src)
		}
		dst = dedupeOutput(dst, seenDst)

		wg.Add(1)
		go func(src, dst string, fi os.FileInfo) {
			defer wg.Done()
			defer func() { <-sem }()

			if ctx.Err() != nil {
				return
			}
			r := processFile(ctx, src, dst, cfg, tools, rep, fi)

			mu.Lock()
			results = append(results, r)
			done++
			d := done
			mu.Unlock()

			if rep != nil {
				rep.OnResult(d, total, r)
			}
		}(it.src, dst, it.fi)
	}
	wg.Wait()

	var stats Stats
	stats.Total = len(results)
	for _, r := range results {
		switch {
		case r.err != nil:
			stats.Failed++
		case r.skipped:
			stats.Skipped++
		default:
			stats.OK++
			stats.Saved += r.saved
		}
		switch r.raw {
		case rawModeFull:
			stats.RawFull++
		case rawModePreview:
			stats.RawPreview++
		}
	}
	stats.Elapsed = time.Since(start)
	if rep != nil {
		rep.OnFinish(stats)
	}

	if ctx.Err() != nil {
		// 用户取消：未出现失败时明确返回“已取消”，避免误报“全部处理完成”。
		if stats.Failed == 0 {
			return errors.New("已取消")
		}
		return fmt.Errorf("%d 个文件处理失败", stats.Failed)
	}
	if stats.Failed > 0 {
		return fmt.Errorf("%d 个文件处理失败", stats.Failed)
	}
	return nil
}

// dedupeOutput 避免不同源（如 a.cr2 与 a.arw）映射到同一输出名时相互覆盖。
func dedupeOutput(dst string, seen map[string]bool) string {
	key := strings.ToLower(dst)
	if !seen[key] {
		seen[key] = true
		return dst
	}
	ext := filepath.Ext(dst)
	stem := strings.TrimSuffix(dst, ext)
	for i := 2; ; i++ {
		cand := fmt.Sprintf("%s_%d%s", stem, i, ext)
		ck := strings.ToLower(cand)
		if !seen[ck] {
			seen[ck] = true
			return cand
		}
	}
}

func processFile(ctx context.Context, src, dst string, cfg Config, tools Tools, rep Reporter, fi os.FileInfo) jobResult {
	switch cfg.kindOfPath(src) {
	case kindVideo:
		return processVideo(ctx, src, dst, cfg, tools, rep, fi)
	case kindAudio:
		return processAudio(ctx, src, dst, cfg, tools, rep, fi)
	case kindRaw:
		return processRaw(ctx, src, dst, cfg, tools, rep, fi)
	}
	return processImage(src, dst, cfg, rep, fi)
}

func processImage(srcFile, dstFile string, cfg Config, rep Reporter, fi os.FileInfo) jobResult {
	res := jobResult{src: srcFile, dst: dstFile}

	if !cfg.Overwrite {
		if _, err := os.Stat(dstFile); err == nil {
			res.skipped = true
			return res
		}
	}
	if err := encodeImage(srcFile, dstFile, cfg); err != nil {
		res.err = err
		return res
	}
	if err := copyMetadata(srcFile, dstFile, kindImage, cfg); err != nil {
		reportWarn(rep, err.Error())
	}
	if fi != nil {
		res.saved = savedBytes(fi.Size(), dstFile)
	}
	return res
}

// encodeImage 解码 srcFile，按 cfg 缩放/压缩后写入 dstFile。
func encodeImage(srcFile, dstFile string, cfg Config) error {
	if _, err := os.Stat(srcFile); err != nil {
		return fmt.Errorf("读取源文件失败: %v", err)
	}

	srcImg, err := imaging.Open(srcFile, imaging.AutoOrientation(true))
	if err != nil {
		return fmt.Errorf("打开图片失败: %v", err)
	}

	img := srcImg
	if cfg.Ratio != 1 {
		b := img.Bounds()
		newW := int(float64(b.Dx()) * cfg.Ratio)
		newH := int(float64(b.Dy()) * cfg.Ratio)
		if newW < 1 {
			newW = 1
		}
		if newH < 1 {
			newH = 1
		}
		img = imaging.Resize(img, newW, newH, imaging.Lanczos)
	}
	if cfg.MaxDim > 0 {
		b := img.Bounds()
		if b.Dx() > cfg.MaxDim || b.Dy() > cfg.MaxDim {
			img = imaging.Fit(img, cfg.MaxDim, cfg.MaxDim, imaging.Lanczos)
		}
	}

	if err := os.MkdirAll(filepath.Dir(dstFile), 0755); err != nil {
		return fmt.Errorf("创建输出目录失败: %v", err)
	}

	f, err := os.Create(dstFile)
	if err != nil {
		return fmt.Errorf("创建输出文件失败: %v", err)
	}

	if err := encodeImageTo(f, img, dstFile, cfg.Quality); err != nil {
		f.Close()
		// 写了一半的文件必须删掉：否则下次运行时它会被当成“输出已存在”而跳过，
		// 用户就永远拿到一张损坏的图。
		os.Remove(dstFile)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(dstFile)
		return fmt.Errorf("写入图片失败: %v", err)
	}

	return nil
}

// encodeImageTo 把 img 按目标文件名推断的格式写入 w。WebP 由纯 Go 编码器处理，
// 其余格式交给 imaging。
func encodeImageTo(w io.Writer, img image.Image, dstFile string, quality int) error {
	if strings.EqualFold(filepath.Ext(dstFile), ".webp") {
		if quality < 1 || quality > 100 {
			quality = 75
		}
		if err := gowebp.Encode(w, img, &gowebp.Options{Lossy: true, Quality: float32(quality)}); err != nil {
			return fmt.Errorf("保存图片失败: %v", err)
		}
		return nil
	}

	format, err := imaging.FormatFromFilename(dstFile)
	if err != nil {
		return fmt.Errorf("不支持输出格式: %v", err)
	}
	var opts []imaging.EncodeOption
	if format == imaging.JPEG {
		opts = append(opts, imaging.JPEGQuality(quality))
	}
	if err := imaging.Encode(w, img, format, opts...); err != nil {
		return fmt.Errorf("保存图片失败: %v", err)
	}
	return nil
}

// savedBytes 返回输出文件相对基准大小节省的字节数（输出不存在时返回 0）。
func savedBytes(basis int64, dst string) int64 {
	if fi, err := os.Stat(dst); err == nil {
		return basis - fi.Size()
	}
	return 0
}

func humanBytes(n int64) string {
	neg := n < 0
	if neg {
		n = -n
	}
	const unit = 1024
	if n < unit {
		if neg {
			return fmt.Sprintf("-%dB", n)
		}
		return fmt.Sprintf("%dB", n)
	}
	div, exp := int64(unit), 0
	for v := n / unit; v >= unit; v /= unit {
		div *= unit
		exp++
	}
	s := fmt.Sprintf("%.1f%cB", float64(n)/float64(div), "KMGTPE"[exp])
	if neg {
		return "-" + s
	}
	return s
}
