package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// jobItem 是一个待处理文件及其“已经确定”的输出路径。
// 规划阶段就把目标算好（含重名去冲突、源侧 _compressed 后缀），
// 压缩与预检因此看到的是同一份结果，不会出现“预检说 10 个、实际跳过 3 个”之外的偏差。
type jobItem struct {
	src string
	dst string
	fi  os.FileInfo
}

// jobPlan 是一次压缩任务的完整计划。
type jobPlan struct {
	absDst   string // 输出目录（输出到源时为源文件所在目录，此处为空）
	items    []jobItem
	warnings []string
	tools    Tools
	workers  int
}

// buildPlan 扫描源并规划全部输出路径。它不创建输出目录、不写任何文件，
// 因此预检可以安全地调用；真正开始处理时再由 compressImage 创建目录。
// 注意必须使用指针接收者：缺少 ffmpeg 时会把视频从本次任务里剔除。
func (c *Config) buildPlan() (*jobPlan, error) {
	var absDst string
	if !c.OutputToSource {
		d, err := filepath.Abs(c.DstPath)
		if err != nil || d == "" {
			d = c.DstPath
		}
		if d == "" {
			return nil, errNoDst
		}
		absDst = d
	}

	tools := DiscoverTools().resolve(*c)
	// 顺手刷新“HEIC/AVIF 解码后端”：用户在依赖工具里指定了 magick 路径后要立即生效，
	// 缩略图/判重走的也是这同一份探测结果。
	DetectStillDecoder(tools)

	// 缺 ffmpeg 时视频无法处理，先把它从本次任务里剔掉并说明原因。
	var warnings []string
	warnings = append(warnings, excludeWithoutFFmpeg(c, tools)...)

	files, dirs, err := classifySources(*c)
	if err != nil {
		return nil, err
	}

	base := commonParent(append(dirs, dirsOf(files)...))

	var items []srcItem
	seen := map[string]bool{}
	// 低于体积门槛的文件不算失败，只是“不压”。单独计数并在预检里说清楚，
	// 否则用户看到“只扫出 12 个”会以为筛选写错了。
	undersized := 0
	noteUndersized := func(path string, fi os.FileInfo) {
		if !c.extAllowed(filepath.Ext(path)) {
			return
		}
		if lo := c.minSize(c.kindOfPath(path)); lo > 0 && fi.Size() < lo {
			undersized++
		}
	}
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
		if !c.PreserveStructure {
			rel = filepath.Base(path)
		}
		items = append(items, srcItem{src: path, rel: rel, fi: fi})
	}

	for _, d := range dirs {
		if c.Recursive {
			if werr := filepath.Walk(d, func(path string, fi os.FileInfo, werr error) error {
				if werr != nil {
					return werr
				}
				// 跳过符号链接，防止处理输出目录之外的文件。
				if fi.Mode()&os.ModeSymlink != 0 {
					if fi.IsDir() {
						return filepath.SkipDir
					}
					return nil
				}
				if fi.IsDir() {
					if absDst != "" && strings.EqualFold(filepath.Clean(path), filepath.Clean(absDst)) {
						return filepath.SkipDir
					}
					return nil
				}
				if c.passFilter(path, fi) {
					add(path, fi)
				} else {
					noteUndersized(path, fi)
				}
				return nil
			}); werr != nil {
				return nil, werr
			}
		} else {
			entries, rerr := os.ReadDir(d)
			if rerr != nil {
				return nil, rerr
			}
			for _, e := range entries {
				if e.IsDir() || e.Type()&os.ModeSymlink != 0 {
					continue
				}
				fi, ierr := e.Info()
				if ierr != nil {
					continue
				}
				p := filepath.Join(d, e.Name())
				if c.passFilter(p, fi) {
					add(p, fi)
				} else {
					noteUndersized(p, fi)
				}
			}
		}
	}
	for _, f := range files {
		fi, serr := os.Stat(f)
		if serr != nil {
			continue
		}
		if c.passFilter(f, fi) {
			add(f, fi)
		} else {
			noteUndersized(f, fi)
		}
	}

	sort.Slice(items, func(i, j int) bool { return items[i].src < items[j].src })

	seenDst := map[string]bool{}
	jobs := make([]jobItem, 0, len(items))
	for _, it := range items {
		var dst string
		if c.OutputToSource {
			dst = c.sourceSideOutput(it.src)
		} else {
			dst = avoidSelfOverwrite(c.outputPath(absDst, it.rel, it.src), it.src)
		}
		dst = dedupeOutput(dst, seenDst)
		jobs = append(jobs, jobItem{src: it.src, dst: dst, fi: it.fi})
	}

	// 没有解码后端时，HEIC/AVIF 解不出像素：从本次任务里剔除并说明原因，
	// 不让整批任务在第一个文件上失败（混选目录时其余格式照常处理）。
	if currentStillDecoder() == nil {
		var skipped int
		jobs, skipped = filterUndecodableStills(*c, jobs)
		if skipped > 0 {
			warnings = append(warnings, fmt.Sprintf(
				"%d 个 HEIC/AVIF 已跳过：未检测到解码器（安装 ImageMagick 或 heif-convert 后即可处理）", skipped))
		}
	}

	if undersized > 0 {
		warnings = append(warnings, fmt.Sprintf(
			"%d 个文件低于体积门槛已跳过（图片 <%s、视频 <%s，可在「文件筛选」里调整）",
			undersized, gateText(c.ImageMinSize), gateText(c.VideoMinSize)))
	}

	workers := c.Workers
	for _, j := range jobs {
		if c.kindOfPath(j.src) == kindVideo {
			// 视频转码本身就把 CPU 吃满，并发压在 2 以内。
			workers = min(workers, 2)
			break
		}
	}

	return &jobPlan{absDst: absDst, items: jobs, warnings: warnings, tools: tools, workers: workers}, nil
}

// gateText 把体积门槛写成可读文本（0 表示不限）。
func gateText(n int64) string {
	if n <= 0 {
		return "不限"
	}
	return humanBytes(n)
}

// filterUndecodableStills 剔除本次任务里“没有解码后端就解不出像素”的图片，
// 返回保留项与被剔除数量。独立成函数便于单独验证，
// 也让 buildPlan 的主流程保持“规划输出路径”这一件事。
func filterUndecodableStills(c Config, jobs []jobItem) ([]jobItem, int) {
	kept := make([]jobItem, 0, len(jobs))
	skipped := 0
	for _, j := range jobs {
		if c.kindOfPath(j.src) == kindImage && isExtStillPath(j.src) {
			skipped++
			continue
		}
		kept = append(kept, j)
	}
	return kept, skipped
}

// dirsOf 返回一组文件所在目录，用于计算公共父目录。
func dirsOf(files []string) []string {
	out := make([]string, 0, len(files))
	for _, f := range files {
		out = append(out, filepath.Dir(f))
	}
	return out
}

var errNoDst = fmt.Errorf("未指定输出目录")

// planKindStat 是预检里按媒体类型统计的一项。
type planKindStat struct {
	Count int   `json:"count"`
	Bytes int64 `json:"bytes"`
}

// compressPlan 是开始前的“体检单”：处理多少、多大、写到哪里、会不会跳过、磁盘够不够。
type compressPlan struct {
	Files        int                     `json:"files"`
	ByKind       map[string]planKindStat `json:"byKind"`
	TotalBytes   int64                   `json:"totalBytes"`
	Estimated    int64                   `json:"estimated"`
	FreeBytes    int64                   `json:"freeBytes"`
	SkipExisting int                     `json:"skipExisting"`
	Dst          string                  `json:"dst"`
	ToSource     bool                    `json:"toSource"`
	Warnings     []string                `json:"warnings"`
	Samples      []string                `json:"samples"`
}

// estimateFactor 给“粗估输出体积”用。不同媒体差别很大，这里只求数量级正确：
// 位图按面积与质量估，RAW 压成 jpg 通常只剩两三成，视频按常见码率比。
func estimateOutput(cfg Config, path string, in int64) int64 {
	if in <= 0 {
		return 0
	}
	factor := 0.6
	switch cfg.kindOfPath(path) {
	case kindImage:
		area := cfg.Ratio * cfg.Ratio
		if area <= 0 || area > 1 {
			area = 1
		}
		q := float64(cfg.Quality) / 85.0
		if q < 0.7 {
			q = 0.7
		}
		if q > 1.2 {
			q = 1.2
		}
		format := normalizeImageFormat(cfg.ImageFormat)
		if format == "" {
			format = strings.TrimPrefix(strings.ToLower(filepath.Ext(path)), ".")
		}
		switch format {
		case "jpg", "jpeg", "webp":
			factor = area * 0.55 * q
		case "png", "tif", "tiff":
			// 无损/无压缩格式：体积随像素数走，质量旋钮不起作用。
			factor = area
		default:
			factor = area * 0.6 * q
		}
	case kindRaw:
		factor = 0.22
	case kindVideo:
		factor = 0.55
	}
	out := int64(float64(in) * factor)
	if out > in {
		out = in
	}
	return out
}

// summarizeCompression 执行一次不落盘的规划，生成预检单。
func summarizeCompression(cfg *Config) (compressPlan, error) {
	plan, err := cfg.buildPlan()
	if err != nil {
		return compressPlan{}, err
	}
	p := compressPlan{
		ByKind:   map[string]planKindStat{},
		Dst:      plan.absDst,
		ToSource: cfg.OutputToSource,
		Warnings: plan.warnings,
	}
	p.Files = len(plan.items)
	for _, job := range plan.items {
		size := int64(0)
		if job.fi != nil {
			size = job.fi.Size()
		}
		kind := cfg.kindOfPath(job.src)
		if kind == kindUnknown {
			kind = kindOf(job.src)
		}
		st := p.ByKind[kind.key()]
		st.Count++
		st.Bytes += size
		p.ByKind[kind.key()] = st
		p.TotalBytes += size
		p.Estimated += estimateOutput(*cfg, job.src, size)
		if !cfg.Overwrite {
			if _, err := os.Stat(job.dst); err == nil {
				p.SkipExisting++
			}
		}
		if len(p.Samples) < 3 {
			p.Samples = append(p.Samples, job.dst)
		}
	}
	if plan.absDst != "" {
		p.FreeBytes = diskFree(nearestExistingDir(plan.absDst))
	}
	if p.Files == 0 {
		p.Warnings = append(p.Warnings, "没有符合当前筛选条件的文件：检查源目录、媒体类型与筛选条件")
	}
	if p.FreeBytes > 0 && p.Estimated > 0 && p.FreeBytes < p.Estimated {
		p.Warnings = append(p.Warnings, fmt.Sprintf("目标磁盘可用 %s，粗估需要 %s，可能写不下",
			humanBytes(p.FreeBytes), humanBytes(p.Estimated)))
	}
	if cfg.Overwrite && p.SkipExisting == 0 {
		p.Warnings = append(p.Warnings, "已勾选「覆盖已存在文件」：输出目录里的同名文件会被替换")
	}
	return p, nil
}

// nearestExistingDir 从 path 向上找到第一个真实存在的目录（预检时输出目录可能还不存在）。
func nearestExistingDir(path string) string {
	if path == "" {
		return ""
	}
	p := filepath.Clean(path)
	for {
		if fi, err := os.Stat(p); err == nil && fi.IsDir() {
			return p
		}
		parent := filepath.Dir(p)
		if parent == p {
			return ""
		}
		p = parent
	}
}
