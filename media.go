package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

type mediaKind int

const (
	kindUnknown mediaKind = iota
	kindImage
	kindRaw
	kindVideo
	kindAudio
)

// kindNames 返回媒体类型的中文名（用于界面与提示）。
func (k mediaKind) String() string {
	switch k {
	case kindImage:
		return "图片"
	case kindRaw:
		return "RAW"
	case kindVideo:
		return "视频"
	case kindAudio:
		return "音频"
	}
	return "未知"
}

// key 返回媒体类型的短英文标识（用于设置键等稳定标识）。
func (k mediaKind) key() string {
	switch k {
	case kindImage:
		return "image"
	case kindRaw:
		return "raw"
	case kindVideo:
		return "video"
	case kindAudio:
		return "audio"
	}
	return "unknown"
}

// mediaKindFromKey 是 key 的逆操作：把界面传来的类型名映射为媒体类型。
// 无法识别时返回 kindUnknown。
func mediaKindFromKey(s string) mediaKind {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case kindImage.key():
		return kindImage
	case kindRaw.key():
		return kindRaw
	case kindVideo.key():
		return kindVideo
	case kindAudio.key():
		return kindAudio
	}
	return kindUnknown
}

// 常规位图（可解码；输出编码见 imageFormats）。
var imageExts = map[string]bool{
	".jpg":  true,
	".jpeg": true,
	".png":  true,
	".gif":  true,
	".bmp":  true,
	".tif":  true,
	".tiff": true,
	".webp": true, // 仅解码（golang.org/x/image/webp）
}

// imageFormats 支持的图片输出格式（扩展名，不含点）。webp 由纯 Go 编码器写出。
var imageFormats = map[string]bool{
	"jpg": true, "jpeg": true, "png": true, "webp": true,
	"gif": true, "bmp": true, "tif": true, "tiff": true,
}

// normalizeImageFormat 规范化图片输出格式（去点、转小写）；空值表示保持源格式。
// 也接受界面上表示“原格式”的中文项，统一视为空。
func normalizeImageFormat(s string) string {
	f := strings.ToLower(strings.TrimSpace(s))
	if f == "原格式" || f == "keep" || f == "original" {
		return ""
	}
	return strings.TrimPrefix(f, ".")
}

// 相机 RAW（TIFF 系大部分可提取内嵌预览）。
var rawExts = map[string]bool{
	".arw": true, ".srf": true, ".sr2": true, // Sony
	".cr2": true, ".cr3": true, ".crw": true, // Canon
	".nef": true, ".nrw": true, // Nikon
	".dng": true,               // Adobe / Apple / GoPro
	".raf": true,               // Fujifilm
	".orf": true,               // Olympus
	".rw2": true,               // Panasonic
	".pef": true, ".ptx": true, // Pentax
	".srw": true,               // Samsung
	".rwl": true,               // Leica
	".3fr": true, ".fff": true, // Hasselblad
	".erf": true,                             // Epson
	".mef": true,                             // Mamiya
	".iiq": true,                             // Phase One
	".x3f": true,                             // Sigma
	".gpr": true,                             // GoPro
	".dcr": true, ".k25": true, ".kdc": true, // Kodak
	".mrw": true, // Minolta
	".raw": true, ".rwz": true,
}

var videoExts = map[string]bool{
	".mp4": true, ".m4v": true, ".mov": true, ".avi": true, ".mkv": true,
	".wmv": true, ".flv": true, ".webm": true, ".mpg": true, ".mpeg": true,
	".ts": true, ".mts": true, ".m2ts": true, ".3gp": true, ".3g2": true,
	".vob": true, ".rm": true, ".rmvb": true, ".asf": true, ".f4v": true,
	".ogv": true, ".divx": true, ".mxf": true,
}

// 音频（由 ffmpeg 转码）。
var audioExts = map[string]bool{
	".mp3": true, ".m4a": true, ".aac": true, ".flac": true, ".wav": true,
	".ogg": true, ".oga": true, ".opus": true, ".wma": true,
	".aiff": true, ".aif": true, ".ape": true, ".mka": true,
}

// extsForKind 返回某媒体类型内置的扩展名映射。
func extsForKind(k mediaKind) map[string]bool {
	switch k {
	case kindImage:
		return imageExts
	case kindRaw:
		return rawExts
	case kindVideo:
		return videoExts
	case kindAudio:
		return audioExts
	}
	return nil
}

// sortedExts 返回映射中的扩展名列表（已排序，便于界面稳定展示）。
func sortedExts(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for ext := range m {
		out = append(out, ext)
	}
	sort.Strings(out)
	return out
}

// extOption 描述界面上的一个“格式选项”。Primary 是该选项的主扩展名（含点），
// 同时作为勾选状态与设置持久化的稳定标识；Exts 是它覆盖的全部扩展名（含点），
// 用于把 jpg/jpeg、ts/m2ts/mts 等同义后缀合并处理。Label 为界面显示名（可空，默认取主扩展名）。
type extOption struct {
	Primary string
	Exts    []string
	Label   string
}

// extOptions 返回某媒体类型界面上的具名格式选项（不含“其他”兜底项）。
func extOptions(k mediaKind) []extOption {
	switch k {
	case kindImage:
		return []extOption{
			{Primary: ".jpg", Exts: []string{".jpg", ".jpeg"}, Label: "jpg/jpeg"},
			{Primary: ".png", Exts: []string{".png"}},
			{Primary: ".gif", Exts: []string{".gif"}},
			{Primary: ".bmp", Exts: []string{".bmp"}},
			{Primary: ".tif", Exts: []string{".tif"}},
			{Primary: ".tiff", Exts: []string{".tiff"}},
			{Primary: ".webp", Exts: []string{".webp"}},
		}
	case kindRaw:
		return []extOption{
			{Primary: ".arw", Exts: []string{".arw", ".srf", ".sr2"}}, // Sony
			{Primary: ".cr2", Exts: []string{".cr2", ".cr3", ".crw"}}, // Canon
			{Primary: ".nef", Exts: []string{".nef", ".nrw"}},         // Nikon
			{Primary: ".dng", Exts: []string{".dng", ".raw"}},         // DNG / 通用
			{Primary: ".raf", Exts: []string{".raf"}},                 // Fujifilm
			{Primary: ".orf", Exts: []string{".orf"}},                 // Olympus
			{Primary: ".rw2", Exts: []string{".rw2", ".rwz"}},         // Panasonic
			{Primary: ".pef", Exts: []string{".pef", ".ptx"}},         // Pentax
		}
	case kindVideo:
		return []extOption{
			{Primary: ".mp4", Exts: []string{".mp4", ".m4v"}},
			{Primary: ".mov", Exts: []string{".mov"}},
			{Primary: ".mkv", Exts: []string{".mkv"}},
			{Primary: ".webm", Exts: []string{".webm"}},
			{Primary: ".avi", Exts: []string{".avi"}},
			{Primary: ".ts", Exts: []string{".ts", ".m2ts", ".mts"}},
		}
	case kindAudio:
		return []extOption{
			{Primary: ".mp3", Exts: []string{".mp3"}},
			{Primary: ".m4a", Exts: []string{".m4a"}},
			{Primary: ".aac", Exts: []string{".aac"}},
			{Primary: ".flac", Exts: []string{".flac"}},
			{Primary: ".wav", Exts: []string{".wav"}},
			{Primary: ".ogg", Exts: []string{".ogg", ".oga"}},
			{Primary: ".opus", Exts: []string{".opus"}},
			{Primary: ".wma", Exts: []string{".wma"}},
		}
	}
	return nil
}

// miscExts 返回某媒体类型内置、但未被任何具名选项覆盖的扩展名（含点，已排序）；
// 界面用“其他”选项统一囊括它们，避免这些后缀被静默漏掉。
func miscExts(k mediaKind) []string {
	covered := map[string]bool{}
	for _, o := range extOptions(k) {
		for _, e := range o.Exts {
			covered[e] = true
		}
	}
	var out []string
	for e := range extsForKind(k) {
		if !covered[e] {
			out = append(out, e)
		}
	}
	sort.Strings(out)
	return out
}

// miscExtSet 是所有“内置、但界面上没有单独列出的”扩展名（.mxf/.vob/.x3f/.ape 等）。
// 界面没有对应的“其他”复选框，若它们也走白名单校验就永远无法被处理；
// 因此校验时对这批后缀按所属大类放行，等同于隐式的“其他”选项。
var miscExtSet = func() map[string]bool {
	m := map[string]bool{}
	for _, k := range []mediaKind{kindImage, kindRaw, kindVideo, kindAudio} {
		for _, e := range miscExts(k) {
			m[e] = true
		}
	}
	return m
}()

func kindOf(name string) mediaKind {
	ext := strings.ToLower(filepath.Ext(name))
	switch {
	case imageExts[ext]:
		return kindImage
	case rawExts[ext]:
		return kindRaw
	case videoExts[ext]:
		return kindVideo
	case audioExts[ext]:
		return kindAudio
	}
	return kindUnknown
}

// Tools 保存可用的外部程序绝对路径（找不到则为空串）。
type Tools struct {
	FFmpeg  string
	FFprobe string
	DCraw   string
	Magick  string
}

func (t Tools) HasFFmpeg() bool { return t.FFmpeg != "" }

// exeNames 返回用于匹配工具可执行文件的候选模式（不区分大小写，支持通配符）。
// 文件名未必与工具名完全一致，例如 ffmpeg-master-win64-gpl.exe、dcraw_9.28.exe 等。
func exeNames(base string) []string {
	return []string{base + ".exe", base + "*.exe", base}
}

// exeDirs 返回用于查找外部工具的目录，按优先级排列：程序目录、其 bin 子目录，
// 以及 bin 下（解压后的工具包）各级子目录和程序目录下的顶层子目录及其 bin。
func exeDirs() []string {
	var roots []string
	if exe, err := os.Executable(); err == nil {
		roots = append(roots, filepath.Dir(exe))
	}
	if wd, err := os.Getwd(); err == nil {
		roots = append(roots, wd)
	}

	seen := map[string]bool{}
	var dirs []string
	add := func(p string) {
		p = filepath.Clean(p)
		if !seen[p] {
			seen[p] = true
			dirs = append(dirs, p)
		}
	}
	for _, root := range roots {
		add(root)
		bin := filepath.Join(root, "bin")
		add(bin)
		// 解压后的工具包可能带多级子目录，例如 bin\ffmpeg-9.0-bin\bin\ffmpeg.exe。
		for _, d := range collectSubdirs(bin, 6, 2000) {
			add(d)
		}
		// 直接解压在程序目录下的工具包，例如 ffmpeg-9.0\bin\ffmpeg.exe。
		for _, d := range collectSubdirs(root, 2, 1000) {
			add(d)
			add(filepath.Join(d, "bin"))
		}
	}
	return dirs
}

// collectSubdirs 递归收集 root 下的子目录（含自身不包含），最多下探 maxDepth 层、
// 最多返回 limit 个，避免在超大目录上耗时。
func collectSubdirs(root string, maxDepth, limit int) []string {
	var out []string
	if maxDepth < 1 || limit <= 0 {
		return out
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return out
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		p := filepath.Join(root, e.Name())
		out = append(out, p)
		if len(out) >= limit {
			return out
		}
		out = append(out, collectSubdirs(p, maxDepth-1, limit-len(out))...)
	}
	return out
}

func commonToolDirs() []string {
	var dirs []string
	if pf := os.Getenv("ProgramFiles"); pf != "" {
		dirs = append(dirs, filepath.Join(pf, "ffmpeg", "bin"))
	}
	if pfx := os.Getenv("ProgramFiles(x86)"); pfx != "" {
		dirs = append(dirs, filepath.Join(pfx, "ffmpeg", "bin"))
	}
	if la := os.Getenv("LOCALAPPDATA"); la != "" {
		dirs = append(dirs, filepath.Join(la, "Microsoft", "WinGet", "Links"))
	}
	if ci := os.Getenv("ChocolateyInstall"); ci != "" {
		dirs = append(dirs, filepath.Join(ci, "bin"))
	}
	dirs = append(dirs, imageMagickDirs()...)
	return dirs
}

// imageMagickDirs 查找通过官方安装包安装到常见目录下的 ImageMagick（目录名形如 ImageMagick-7.x）。
func imageMagickDirs() []string {
	var dirs []string
	for _, env := range []string{"ProgramFiles", "ProgramFiles(x86)", "LOCALAPPDATA", "ProgramData"} {
		base := os.Getenv(env)
		if base == "" {
			continue
		}
		entries, err := os.ReadDir(base)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() && strings.HasPrefix(strings.ToLower(e.Name()), "imagemagick") {
				dirs = append(dirs, filepath.Join(base, e.Name()))
			}
		}
	}
	return dirs
}

// findProgram 依次在各目录中查找匹配 patterns 的可执行文件；patterns 不区分大小写、
// 支持通配符。全部目录未命中时再回退到 PATH。
func findProgram(patterns []string, dirs []string) string {
	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		if p := matchInDir(dir, patterns); p != "" {
			return p
		}
	}
	for _, pat := range patterns {
		if strings.ContainsAny(pat, "*?") {
			continue
		}
		if p, err := exec.LookPath(pat); err == nil {
			return p
		}
	}
	return ""
}

// matchInDir 在单个目录中按 patterns 顺序查找可执行文件，不区分大小写并支持通配符。
// 非通配符模式要求完全（忽略大小写）相等；通配符模式匹配时优先返回名字最短的项，
// 以便在 ffmpeg.exe 与 ffmpeg-master.exe 并存时选中前者。
func matchInDir(dir string, patterns []string) string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	for _, pat := range patterns {
		lp := strings.ToLower(pat)
		wild := strings.ContainsAny(pat, "*?")
		var best string
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			name := e.Name()
			if wild {
				if ok, _ := filepath.Match(lp, strings.ToLower(name)); ok {
					if best == "" || len(name) < len(best) {
						best = name
					}
				}
			} else if strings.EqualFold(name, pat) {
				return filepath.Join(dir, name)
			}
		}
		if best != "" {
			return filepath.Join(dir, best)
		}
	}
	return ""
}

// DiscoverTools 在给定目录、程序目录/内置 bin、常见安装目录与 PATH 中查找外部工具。
func DiscoverTools(extraDirs ...string) Tools {
	dirs := make([]string, 0, len(extraDirs)+8)
	dirs = append(dirs, extraDirs...)
	dirs = append(dirs, exeDirs()...)
	dirs = append(dirs, commonToolDirs()...)

	t := Tools{}
	t.FFmpeg = findProgram(exeNames("ffmpeg"), dirs)
	t.FFprobe = findProgram(exeNames("ffprobe"), dirs)
	t.DCraw = findProgram(exeNames("dcraw"), dirs)
	t.Magick = findProgram(exeNames("magick"), dirs)
	if t.Magick == "" {
		// ImageMagick 6 的可执行名是 convert，但 Windows 自带的
		// C:\Windows\System32\convert.exe 是 FAT 转 NTFS 工具，必须排除。
		if c := findProgram(exeNames("convert"), dirs); c != "" && !inWindowsDir(c) {
			t.Magick = c
		}
	}
	return t
}

// inWindowsDir 判断路径是否位于 Windows 系统目录下（用于排除 System32\convert.exe）。
func inWindowsDir(p string) bool {
	root := os.Getenv("SystemRoot")
	if root == "" {
		root = `C:\Windows`
	}
	absRoot, err1 := filepath.Abs(strings.ToLower(root))
	absP, err2 := filepath.Abs(strings.ToLower(p))
	if err1 != nil || err2 != nil {
		return false
	}
	rel, err := filepath.Rel(absRoot, absP)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

// resolve 用 Config 中的显式路径覆盖自动探测结果，并在必要时补齐 ffprobe。
func (t Tools) resolve(cfg Config) Tools {
	if cfg.FFmpegPath != "" {
		t.FFmpeg = cfg.FFmpegPath
	}
	if cfg.FFprobePath != "" {
		t.FFprobe = cfg.FFprobePath
	}
	if t.FFprobe == "" && t.FFmpeg != "" {
		dir := filepath.Dir(t.FFmpeg)
		t.FFprobe = findProgram(exeNames("ffprobe"), []string{dir})
	}
	if cfg.DCrawPath != "" {
		t.DCraw = cfg.DCrawPath
	}
	if cfg.MagickPath != "" {
		t.Magick = cfg.MagickPath
	}
	return t
}
