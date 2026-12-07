package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const duplicateDir = "重复照片"

// 无任何可用日期的照片单独存放，便于人工修复日期属性后重新整理。
const noDateDir = "待修复日期"

// defaultDatePattern 默认按「年-月」归档，例如 2026-12。
const defaultDatePattern = "{yyyy}-{mm}"

// legacyDatePresets 兼容旧版设置文件里保存的示例式取值。
// 这些取值曾经是下拉框的选项（"2026-01" 之类），现在统一映射成占位符格式，
// 否则升级后老用户的自定义目录会变成字面的 "2026-01" 单层目录。
var legacyDatePresets = map[string]string{
	"2026-01":    "{yyyy}-{mm}",
	"2026/01":    "{yyyy}/{mm}",
	"2026-01-15": "{yyyy}-{mm}-{dd}",
	"2026/01/15": "{yyyy}/{mm}/{dd}",
}

// 归档目录模板支持的占位符（花括号包裹、大小写不敏感）。
// 花括号之外的文字原样保留，所以「照片-{yyyy}」「{yyyy}年{mm}月」也是合法模板。
var knownPlaceholders = map[string]bool{
	"yyyy": true, "yy": true, // 2026 / 26
	"mm": true, "m": true, // 12 / 12
	"mon": true, "month": true, // Dec / December
	"dd": true, "d": true, // 07 / 7
	"hh": true, "nn": true, "ss": true, // 时 / 分 / 秒
	"q": true, "qq": true, // 4 / Q4
	"ww": true, "w": true, // ISO 周 49 / 49
	"weekday": true, // 周一 … 周日
}

// datePlaceholderRe 只匹配白名单内的占位符。长名写在前面，
// 否则 {ww} 会被 {w} 抢先吃掉、{month} 会被 {mon} 抢先吃掉。
var datePlaceholderRe = regexp.MustCompile(`\{(?i:yyyy|yy|month|mon|mm|m|dd|d|hh|nn|ss|qq|q|ww|w|weekday)\}`)

// anyPlaceholderRe 匹配任意花括号片段，用来找出用户写错/记混的占位符。
var anyPlaceholderRe = regexp.MustCompile(`\{[^{}]*\}`)

var monthNamesEN = [12]string{
	"January", "February", "March", "April", "May", "June",
	"July", "August", "September", "October", "November", "December",
}

var weekdayNamesZH = [7]string{"周日", "周一", "周二", "周三", "周四", "周五", "周六"}

// normalizeDatePattern 规整用户输入的日期目录格式，空值回退到默认年月。
func normalizeDatePattern(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return defaultDatePattern
	}
	if v, ok := legacyDatePresets[p]; ok {
		return v
	}
	return p
}

// formatDateDir 按占位符渲染日期目录："{yyyy}/{mm}" -> 2026/12。
// 未识别的占位符原样保留，便于用户看见自己写错了哪个。
func formatDateDir(t time.Time, pattern string) string {
	return datePlaceholderRe.ReplaceAllStringFunc(normalizeDatePattern(pattern), func(tok string) string {
		switch strings.ToLower(tok[1 : len(tok)-1]) {
		case "yyyy":
			return fmt.Sprintf("%04d", t.Year())
		case "yy":
			return fmt.Sprintf("%02d", t.Year()%100)
		case "mm":
			return fmt.Sprintf("%02d", int(t.Month()))
		case "m":
			return strconv.Itoa(int(t.Month()))
		case "mon":
			return monthNamesEN[t.Month()-1][:3]
		case "month":
			return monthNamesEN[t.Month()-1]
		case "dd":
			return fmt.Sprintf("%02d", t.Day())
		case "d":
			return strconv.Itoa(t.Day())
		case "hh":
			return fmt.Sprintf("%02d", t.Hour())
		case "nn":
			return fmt.Sprintf("%02d", t.Minute())
		case "ss":
			return fmt.Sprintf("%02d", t.Second())
		case "q":
			return strconv.Itoa(quarterOf(t))
		case "qq":
			return "Q" + strconv.Itoa(quarterOf(t))
		case "ww":
			_, week := t.ISOWeek()
			return fmt.Sprintf("%02d", week)
		case "w":
			_, week := t.ISOWeek()
			return strconv.Itoa(week)
		case "weekday":
			return weekdayNamesZH[int(t.Weekday())]
		}
		return tok
	})
}

func quarterOf(t time.Time) int {
	return (int(t.Month())-1)/3 + 1
}

// unknownPlaceholders 找出花括号里不在白名单的占位符，用于界面提示。
func unknownPlaceholders(p string) []string {
	var out []string
	seen := make(map[string]bool)
	for _, tok := range anyPlaceholderRe.FindAllString(p, -1) {
		inner := strings.ToLower(strings.TrimSpace(tok[1 : len(tok)-1]))
		if knownPlaceholders[inner] || seen[tok] {
			continue
		}
		seen[tok] = true
		out = append(out, tok)
	}
	return out
}

// dateFmtInfo 是给界面用的模板体检结果。Dir 与 BuildTarget 走的是同一套渲染与清洗，
// 所以预览里看到什么，落盘就是什么。
type dateFmtInfo struct {
	Dir       string   `json:"dir"`       // 渲染后的相对目录，用 / 分隔
	Segments  []string `json:"segments"`  // 逐层目录名（已按 Windows 规范修正）
	Unknown   []string `json:"unknown"`   // 写错的占位符，原样回显
	Fallback  bool     `json:"fallback"`  // 整段非法，已退回默认年-月
	Empty     bool     `json:"empty"`     // 没有任何占位符，照片会全部同级
	Sanitized bool     `json:"sanitized"` // 含非法字符或超长，已按命名规范修正
}

// inspectDateFmt 用一张照片的日期试渲染模板，并把命名规范上的问题一并报给界面。
// date 为空或非法时用今天。
func inspectDateFmt(pattern, date string) dateFmtInfo {
	t := time.Now()
	if dt, err := time.ParseInLocation("2006-01-02", strings.TrimSpace(date), time.Local); err == nil {
		t = dt
	}
	p := normalizeDatePattern(pattern)
	segs, changed := splitDateDirSegments(formatDateDir(t, p))
	info := dateFmtInfo{
		Unknown:   unknownPlaceholders(p),
		Empty:     !datePlaceholderRe.MatchString(p),
		Sanitized: changed,
	}
	if len(segs) == 0 {
		// 与 BuildTarget 一致：整段非法时退回默认年月。
		info.Fallback = true
		info.Sanitized = false
		segs = dateDirSegments(formatDateDir(t, defaultDatePattern))
	}
	info.Segments = segs
	info.Dir = strings.Join(segs, "/")
	return info
}

// maxDirSegmentRunes 单层目录名的上限。Windows 单段上限是 255 个字符，
// 这里留出余量给文件名和上层目录，避免整条路径撞 MAX_PATH。
const maxDirSegmentRunes = 120

// windowsReservedNames 是 Windows 不允许的文件/目录名（不区分大小写）。
var windowsReservedNames = map[string]bool{
	"con": true, "prn": true, "aux": true, "nul": true,
	"com1": true, "com2": true, "com3": true, "com4": true,
	"com5": true, "com6": true, "com7": true, "com8": true, "com9": true,
	"lpt1": true, "lpt2": true, "lpt3": true, "lpt4": true,
	"lpt5": true, "lpt6": true, "lpt7": true, "lpt8": true, "lpt9": true,
}

// isWindowsReservedName 判断目录名是否撞上保留设备名。
// Windows 连 "CON.txt" 这种带扩展名的写法也拒绝，所以要比到第一个点之前。
func isWindowsReservedName(seg string) bool {
	base := seg
	if i := strings.IndexByte(base, '.'); i >= 0 {
		base = base[:i]
	}
	return windowsReservedNames[strings.ToLower(strings.TrimSpace(base))]
}

// splitDateDirSegments 把渲染结果按 / 与 \ 切成目录层级，并就地修正成合法目录名：
// 剔除空段、"."、".."，替换 Windows 非法字符，去掉结尾的空格与点，
// 截断超长段，避开保留设备名。返回值 changed 表示"用户写的内容被改过"，
// 用于界面提示，避免预览与实际落盘不一致时让人困惑。
// 这些修正同时保证自定义格式不能把照片写到目标目录之外。
func splitDateDirSegments(s string) (segs []string, changed bool) {
	raw := strings.FieldsFunc(s, func(r rune) bool { return r == '/' || r == '\\' })
	out := make([]string, 0, len(raw))
	for _, seg := range raw {
		orig := seg
		seg = strings.Map(func(r rune) rune {
			switch r {
			case '<', '>', ':', '"', '|', '?', '*':
				return '-'
			}
			if r < 0x20 {
				return -1
			}
			return r
		}, seg)
		// Windows 不允许目录名以空格或点结尾。
		seg = strings.TrimRight(strings.TrimSpace(seg), ".")
		if r := []rune(seg); len(r) > maxDirSegmentRunes {
			seg = strings.TrimRight(string(r[:maxDirSegmentRunes]), " .")
		}
		if seg == "" {
			continue
		}
		// 保留设备名（CON/PRN/AUX/NUL/COM1..9/LPT1..9）不能用作目录名。
		if isWindowsReservedName(seg) {
			seg = seg + "_"
		}
		if seg != orig {
			changed = true
		}
		out = append(out, seg)
	}
	return out, changed
}

// dateDirSegments 只要清洗后的层级，忽略"是否被修正"。
func dateDirSegments(s string) []string {
	segs, _ := splitDateDirSegments(s)
	return segs
}

// BuildTarget 计算单张照片的目标路径：目标/日期目录/文件名。
// 日期目录由 dateFmt 决定（默认 年-月），重复照片进“重复照片”，无有效日期的进“待修复日期”。
func BuildTarget(item PhotoItem, dest, dateFmt string, byType bool) string {
	if item.IsDuplicate {
		return filepath.Join(dest, duplicateDir, filepath.Base(item.Path))
	}
	if item.IsNoDate() {
		return filepath.Join(dest, noDateDir, filepath.Base(item.Path))
	}
	parts := append([]string{dest}, dateDirSegments(formatDateDir(item.ResolvedDate, dateFmt))...)
	// 自定义格式被清空或整段非法时，退回默认年月，避免所有照片平铺在一个目录里。
	if len(parts) == 1 {
		parts = append(parts, dateDirSegments(formatDateDir(item.ResolvedDate, defaultDatePattern))...)
	}
	if byType {
		ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(item.Path)), ".")
		if ext == "" {
			ext = "其他"
		}
		parts = append(parts, ext)
	}
	return filepath.Join(append(parts, filepath.Base(item.Path))...)
}

// UniqueTarget 目标已存在时自动加序号，避免覆盖：photo.jpg -> photo (1).jpg。
func UniqueTarget(target string) string {
	return uniqueTarget(target, nil)
}

// uniqueTarget 与 UniqueTarget 相同，但还会检查 reserved 中“本批次已规划但尚未落盘”
// 的目标。否则不同源目录下的同名文件会规划出同一个目标，执行时相互覆盖。
func uniqueTarget(target string, reserved map[string]bool) string {
	exists := func(p string) bool {
		if reserved != nil && reserved[strings.ToLower(p)] {
			return true
		}
		_, err := os.Stat(p)
		return err == nil
	}
	if !exists(target) {
		if reserved != nil {
			reserved[strings.ToLower(target)] = true
		}
		return target
	}
	dir := filepath.Dir(target)
	stem := strings.TrimSuffix(filepath.Base(target), filepath.Ext(target))
	ext := filepath.Ext(target)
	for i := 1; i < 1000; i++ {
		cand := filepath.Join(dir, fmt.Sprintf("%s (%d)%s", stem, i, ext))
		if !exists(cand) {
			if reserved != nil {
				reserved[strings.ToLower(cand)] = true
			}
			return cand
		}
	}
	// 极端情况（同名文件上千个）兜底：用纳秒时间戳，绝不 panic。
	// 界面线程因文件名冲突崩掉，比文件名难看严重得多。
	cand := filepath.Join(dir, fmt.Sprintf("%s_%d%s", stem, time.Now().UnixNano(), ext))
	if reserved != nil {
		reserved[strings.ToLower(cand)] = true
	}
	return cand
}

// MoveResult 一条整理结果。
type MoveResult struct {
	Item   PhotoItem
	Target string
	IsDup  bool
}

// PlanMoves 为选中照片生成整理计划。移动还是复制由 ExecuteMoves 决定，
// 规划阶段两者结果相同（都要避开已存在的目标），所以这里不接收 copy 参数。
func PlanMoves(items []PhotoItem, dest, dateFmt string, byType bool) []MoveResult {
	out := make([]MoveResult, 0, len(items))
	reserved := make(map[string]bool, len(items))
	for _, it := range items {
		target := uniqueTarget(BuildTarget(it, dest, dateFmt, byType), reserved)
		out = append(out, MoveResult{Item: it, Target: target})
	}
	return out
}

// ExecuteMoves 执行整理计划（copy=true 复制，否则移动），带进度回调。
func ExecuteMoves(plan []MoveResult, copy bool, progress func(done, total int)) []MoveResult {
	results, _ := ExecuteMovesWithFailures(plan, copy, progress)
	return results
}

// ExecuteMovesWithFailures 与 ExecuteMoves 相同，但额外返回失败项，
// 便于界面明确告知用户哪些文件没有整理成功（原实现静默跳过）。
func ExecuteMovesWithFailures(plan []MoveResult, copy bool, progress func(done, total int)) ([]MoveResult, []MoveResult) {
	results, failures, _ := executeMoves(plan, copy, progress, nil)
	return results, failures
}

// ExecuteMovesWithCancel 与 ExecuteMovesWithFailures 相同，但会在每个文件前
// 询问 canceled：批量移动几百张时，用户需要一个能停下来的入口。
// 已处理的文件不会回滚（它们已经在新位置），stopped 表示是否提前结束。
func ExecuteMovesWithCancel(plan []MoveResult, copy bool, progress func(done, total int), canceled func() bool) (results, failures []MoveResult, stopped bool) {
	return executeMoves(plan, copy, progress, canceled)
}

func executeMoves(plan []MoveResult, copy bool, progress func(done, total int), canceled func() bool) (results, failures []MoveResult, stopped bool) {
	results = make([]MoveResult, 0, len(plan))
	failures = make([]MoveResult, 0)
	for i, r := range plan {
		if canceled != nil && canceled() {
			stopped = true
			break
		}
		var err error
		if err = os.MkdirAll(filepath.Dir(r.Target), 0o755); err == nil {
			if copy {
				err = copyFile(r.Item.Path, r.Target)
			} else {
				err = moveFile(r.Item.Path, r.Target)
			}
		}
		if err == nil {
			results = append(results, r)
		} else {
			failures = append(failures, r)
		}
		if progress != nil {
			progress(i+1, len(plan))
		}
	}
	return results, failures, stopped
}

func moveFile(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	// 跨盘符等场景 Rename 失败：退化为复制 + 删除
	if err := copyFile(src, dst); err != nil {
		return err
	}
	return os.Remove(src)
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(dst) // 半截文件不能留：目标目录里出现损坏照片比失败更难查
		return err
	}
	if err := out.Close(); err != nil {
		os.Remove(dst)
		return err
	}
	// 复制模式下时间戳必须一起带过去：否则归档里的照片会变成“今天创建”，
	// 以后重新扫描这批归档时又被当成新照片，日期全乱。
	_ = copyFileTimes(src, dst)
	return nil
}
