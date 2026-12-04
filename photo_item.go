package main

import (
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// PhotoItem 一张待整理照片的全部信息。
type PhotoItem struct {
	Path         string
	Size         int64
	ModTime      time.Time
	CreationTime time.Time
	ExifDate     *time.Time // EXIF 拍摄时间（可能缺失）
	FileNameDate *time.Time // 从文件名解析出的日期（可能缺失）

	DateSource   string    // 最终采用的日期来源：EXIF / 创建时间 / 修改时间 / 文件名 / 无
	ResolvedDate time.Time // 归档依据的日期（零值表示无有效日期）
	SHA256       string
	IsDuplicate  bool
	DupGroup     int
}

// minValidYear 早于该年份的日期视为无效（如相机时钟错误产生的 1970）。
const minValidYear = 1990

// valid 判断日期是否可用（排除 1970 这类无效日期）。
func validDate(t time.Time) bool {
	return !t.IsZero() && t.Year() >= minValidYear
}

// resolveDate 按策略取日期：拍摄(EXIF)/创建/修改/文件名 中最早的可用日期。
// 全部不可用时 ResolvedDate 为零值，DateSource 为 "无"。
func (p *PhotoItem) resolveDate() {
	candidates := []struct {
		t    time.Time
		name string
	}{
		{time.Time{}, ""}, // 占位：EXIF 单独处理（可能缺失）
		{p.CreationTime, "创建时间"},
		{p.ModTime, "修改时间"},
	}
	if p.ExifDate != nil && validDate(*p.ExifDate) {
		candidates[0] = struct {
			t    time.Time
			name string
		}{*p.ExifDate, "EXIF"}
	}
	if p.FileNameDate != nil && validDate(*p.FileNameDate) {
		candidates = append(candidates, struct {
			t    time.Time
			name string
		}{*p.FileNameDate, "文件名"})
	}

	best := time.Time{}
	source := "无"
	for _, c := range candidates {
		if !validDate(c.t) {
			continue
		}
		if best.IsZero() || c.t.Before(best) {
			best = c.t
			source = c.name
		}
	}
	p.ResolvedDate = best
	p.DateSource = source
}

// IsNoDate 是否没有任何可用日期（需人工修复）。
func (p PhotoItem) IsNoDate() bool {
	return p.DateSource == "无"
}

// ShortName 截断过长的文件名。
func (p PhotoItem) ShortName(width int) string {
	name := filepath.Base(p.Path)
	runes := []rune(name)
	if len(runes) <= width {
		return name
	}
	return string(runes[:width-1]) + "…"
}

// SizeText 人类可读的文件大小。
func (p PhotoItem) SizeText() string {
	size := float64(p.Size)
	units := []string{"B", "KB", "MB", "GB"}
	for _, u := range units {
		if size < 1024 || u == "GB" {
			if u == "B" {
				return fmt.Sprintf("%d B", int64(size))
			}
			return fmt.Sprintf("%.1f %s", size, u)
		}
		size /= 1024
	}
	return fmt.Sprintf("%.1f GB", size)
}

// Exists 判断文件是否仍在磁盘上。
func (p PhotoItem) Exists() bool {
	_, err := os.Stat(p.Path)
	return err == nil
}
