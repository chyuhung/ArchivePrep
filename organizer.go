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

// defaultDatePattern 默认按“年-月”归档，例如 2026-10。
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

// datePlaceholderRe 匹配 {yyyy} {yy} {mm} {m} {dd} {d}，大小写不敏感。
// 用花括号是刻意的：格式里其它文字（如“照片”“2026”）不会被误当成占位符。
var datePlaceholderRe = regexp.MustCompile(`\{(?i:yyyy|yy|mm|m|dd|d)\}`)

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

// formatDateDir 按占位符渲染日期目录："{yyyy}/{mm}" -> 2026/10。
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
		case "dd":
			return fmt.Sprintf("%02d", t.Day())
		case "d":
			return strconv.Itoa(t.Day())
		}
		return tok
	})
}

// windowsReservedNames 是 Windows 不允许的文件/目录名（不区分大小写）。
var windowsReservedNames = map[string]bool{
	"con": true, "prn": true, "aux": true, "nul": true,
	"com1": true, "com2": true, "com3": true, "com4": true,
	"com5": true, "com6": true, "com7": true, "com8": true, "com9": true,
	"lpt1": true, "lpt2": true, "lpt3": true, "lpt4": true,
	"lpt5": true, "lpt6": true, "lpt7": true, "lpt8": true, "lpt9": true,
}

// dateDirSegments 把渲染结果按 / 与 \ 切成目录层级，并剔除空段、"."、".."
// 和 Windows 非法字符：自定义格式不能把照片写到目标目录之外。
func dateDirSegments(s string) []string {
	raw := strings.FieldsFunc(s, func(r rune) bool { return r == '/' || r == '\\' })
	out := make([]string, 0, len(raw))
	for _, seg := range raw {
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
		if seg == "" {
			continue
		}
		// Windows 保留设备名（CON/PRN/AUX/NUL/COM1..9/LPT1..9）不能用作目录名。
		if windowsReservedNames[strings.ToLower(seg)] {
			seg = seg + "_"
		}
		out = append(out, seg)
	}
	return out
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
	results := make([]MoveResult, 0, len(plan))
	failures := make([]MoveResult, 0)
	for i, r := range plan {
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
	return results, failures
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
