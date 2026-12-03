package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const duplicateDir = "重复照片"

// 无任何可用日期的照片单独存放，便于人工修复日期属性后重新整理。
const noDateDir = "待修复日期"

// dateFmtBuilders 界面显示的目录格式 -> 生成目录的函数。
var dateFmtBuilders = map[string]func(time.Time) string{
	"2026-01":    func(t time.Time) string { return fmt.Sprintf("%04d-%02d", t.Year(), int(t.Month())) },
	"2026/01":    func(t time.Time) string { return fmt.Sprintf("%04d/%02d", t.Year(), int(t.Month())) },
	"2026-01-15": func(t time.Time) string { return fmt.Sprintf("%04d-%02d-%02d", t.Year(), int(t.Month()), t.Day()) },
	"2026/01/15": func(t time.Time) string { return fmt.Sprintf("%04d/%02d/%02d", t.Year(), int(t.Month()), t.Day()) },
}

// BuildTarget 计算单张照片的目标路径：目标/年/月/文件名。
// 重复照片进“重复照片”，无有效日期的进“待修复日期”。
func BuildTarget(item PhotoItem, dest, dateFmt string, byType bool) string {
	if item.IsDuplicate {
		return filepath.Join(dest, duplicateDir, filepath.Base(item.Path))
	}
	if item.IsNoDate() {
		return filepath.Join(dest, noDateDir, filepath.Base(item.Path))
	}
	builder, ok := dateFmtBuilders[dateFmt]
	if !ok {
		builder = dateFmtBuilders["2026-01"]
	}
	parts := []string{dest}
	parts = append(parts, strings.Split(builder(item.ResolvedDate), "/")...)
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
	panic(fmt.Sprintf("无法为 %s 生成不冲突的文件名", target))
}

// MoveResult 一条整理结果。
type MoveResult struct {
	Item   PhotoItem
	Target string
	IsDup  bool
}

// PlanMoves 为选中照片生成整理计划。
func PlanMoves(items []PhotoItem, dest, dateFmt string, byType, copy bool) []MoveResult {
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
	defer out.Close()
	_, err = io.Copy(out, in)
	return err
}
