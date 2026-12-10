package main

import (
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// 磁盘缩略图缓存。
//
// 为什么要落盘：一张 2400 万像素 JPEG 完整解码约 0.6 秒，一页 24 张就要十几秒；
// 而读一张 8KB 的缩略图并 base64 只要 1 毫秒。翻页回看、重开程序都应该走后者。
// 缓存键含源文件大小与 mtime，所以照片被替换或重新导出后会自动失效，不会显示旧图。

const (
	thumbDiskVersion  = "t5"      // 换算法（尺寸/质量/方向判定）时递增，让旧缓存整体失效
	thumbDiskMaxFiles = 6000      // 上限按条数控制
	thumbDiskMaxBytes = 512 << 20 // 同时限制体积，避免小缩略图堆成几万个文件
	thumbDiskTmpAge   = time.Hour // 半途失败留下的 .tmp 一小时后清理
)

// thumbCacheDir 返回磁盘缩略图目录。
func thumbCacheDir() string {
	dir := filepath.Join(appDataDir(), "thumbs")
	_ = os.MkdirAll(dir, 0755)
	return dir
}

// thumbDiskKey 由「源路径 + 大小 + mtime + 目标边长 + 版本」派生缓存文件名。
// 路径统一小写：Windows 上大小写不敏感，否则同一文件会有两份缓存。
func thumbDiskKey(path string, size int, st os.FileInfo) string {
	raw := fmt.Sprintf("%s|%d|%d|%d|%s",
		strings.ToLower(filepath.ToSlash(path)), st.Size(), st.ModTime().UnixNano(),
		size, thumbDiskVersion)
	sum := sha1.Sum([]byte(raw))
	return hex.EncodeToString(sum[:8])
}

// loadThumbDisk 命中时返回 data URL。
func loadThumbDisk(path string, size int) (string, bool) {
	st, err := os.Stat(path)
	if err != nil || st.Size() == 0 {
		return "", false
	}
	b, err := os.ReadFile(filepath.Join(thumbCacheDir(), thumbDiskKey(path, size, st)+".jpg"))
	if err != nil || len(b) == 0 {
		return "", false
	}
	return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(b), true
}

// saveThumbDisk 写缓存；先写临时文件再改名，避免半截文件被下次当成有效缓存。
func saveThumbDisk(path string, size int, jpegBytes []byte) {
	if len(jpegBytes) == 0 {
		return
	}
	st, err := os.Stat(path)
	if err != nil {
		return
	}
	dst := filepath.Join(thumbCacheDir(), thumbDiskKey(path, size, st)+".jpg")
	tmp := dst + ".tmp"
	if err := os.WriteFile(tmp, jpegBytes, 0644); err != nil {
		return
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
	}
}

// pruneThumbDisk 把缓存压到配额内：按 mtime 从旧到新删。
// 每次进程启动跑一次即可，代价是遍历几千个文件名（毫秒级）。
func pruneThumbDisk() {
	dir := thumbCacheDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	type item struct {
		path string
		size int64
		mod  time.Time
	}
	items := make([]item, 0, len(entries))
	var total int64
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		info, err := e.Info()
		if err != nil {
			continue
		}
		p := filepath.Join(dir, name)
		if strings.HasSuffix(name, ".tmp") {
			if time.Since(info.ModTime()) > thumbDiskTmpAge {
				_ = os.Remove(p)
			}
			continue
		}
		items = append(items, item{path: p, size: info.Size(), mod: info.ModTime()})
		total += info.Size()
	}
	if len(items) <= thumbDiskMaxFiles && total <= thumbDiskMaxBytes {
		return
	}
	sort.Slice(items, func(i, j int) bool { return items[i].mod.Before(items[j].mod) })
	remaining := len(items)
	for _, it := range items {
		if remaining <= thumbDiskMaxFiles && total <= thumbDiskMaxBytes {
			break
		}
		if err := os.Remove(it.path); err == nil {
			total -= it.size
			remaining--
		}
	}
}
