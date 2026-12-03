package main

import (
	"bytes"
	"encoding/binary"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"golang.org/x/sys/windows"
)

// photoExts 常见照片格式（含 RAW），小写扩展名。
var photoExts = map[string]bool{
	".jpg": true, ".jpeg": true, ".jfif": true, ".png": true,
	".heic": true, ".heif": true, ".avif": true, ".tif": true, ".tiff": true,
	".webp": true, ".bmp": true, ".gif": true,
	".cr2": true, ".cr3": true, ".nef": true, ".arw": true, ".dng": true,
	".rw2": true, ".orf": true, ".raf": true, ".pef": true, ".srw": true,
	".x3f": true, ".3fr": true, ".kdc": true, ".mef": true, ".nrw": true,
	".rwl": true, ".mrw": true,
}

// ScanFolder 扫描文件夹，返回按拍摄时间排序的照片列表。
func ScanFolder(root string, recursive bool) ([]PhotoItem, error) {
	var items []PhotoItem
	walkFn := func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return nil
		}
		if !recursive && filepath.Dir(path) != root {
			return nil
		}
		if !photoExts[strings.ToLower(filepath.Ext(path))] {
			return nil
		}
		items = append(items, buildItem(path, info))
		return nil
	}
	if recursive {
		err := filepath.Walk(root, walkFn)
		return items, err
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if !photoExts[strings.ToLower(filepath.Ext(e.Name()))] {
			continue
		}
		path := filepath.Join(root, e.Name())
		info, err := e.Info()
		if err != nil {
			continue
		}
		items = append(items, buildItem(path, info))
	}

	// 按解析出的日期排序（无日期的排最后）
	sort.Slice(items, func(i, j int) bool {
		a, b := items[i].ResolvedDate, items[j].ResolvedDate
		if a.IsZero() && b.IsZero() {
			return items[i].Path < items[j].Path
		}
		if a.IsZero() {
			return false
		}
		if b.IsZero() {
			return true
		}
		if !a.Equal(b) {
			return a.Before(b)
		}
		return items[i].Path < items[j].Path
	})
	return items, nil
}

// buildItem 收集单张照片的全部日期候选并应用解析策略。
func buildItem(path string, info os.FileInfo) PhotoItem {
	p := PhotoItem{
		Path:         path,
		Size:         info.Size(),
		ModTime:      info.ModTime().Local(),
		CreationTime: creationTime(path),
	}
	if dt, ok := exifDateTime(path); ok {
		dt = dt.Local()
		p.ExifDate = &dt
	}
	if dt := parseFilenameDate(info.Name()); dt != nil {
		p.FileNameDate = dt
	}
	p.resolveDate()
	return p
}

// creationTime 取 Windows 文件创建时间（失败返回零值）。
func creationTime(path string) time.Time {
	h, err := windows.CreateFile(windows.StringToUTF16Ptr(path),
		windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE,
		nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return time.Time{}
	}
	defer windows.CloseHandle(h)
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		return time.Time{}
	}
	ns := info.CreationTime.Nanoseconds()
	if ns == 0 {
		return time.Time{}
	}
	return time.Unix(0, ns).Local()
}

// exifDateTime 解析 JPEG 的 EXIF 拍摄时间（DateTimeOriginal 优先，DateTime 兜底）。
// 仅处理 JPEG：HEIC/RAW 等复杂格式直接回退文件修改时间（与 Python 版行为一致）。
func exifDateTime(path string) (time.Time, bool) {
	ext := strings.ToLower(filepath.Ext(path))
	if ext != ".jpg" && ext != ".jpeg" {
		return time.Time{}, false
	}
	data, err := os.ReadFile(path)
	if err != nil || len(data) < 12 {
		return time.Time{}, false
	}
	if data[0] != 0xFF || data[1] != 0xD8 || // SOI
		data[2] != 0xFF || data[3] != 0xE1 { // APP1
		return time.Time{}, false
	}
	if !bytes.Equal(data[6:12], []byte("Exif\x00\x00")) { // APP1 负载
		return time.Time{}, false
	}
	tiff := 12 // FFD8(2) + FFE1(2) + 长度(2) + "Exif\0\0"(6)
	var bo binary.ByteOrder = binary.LittleEndian
	switch {
	case data[tiff] == 'I' && data[tiff+1] == 'I':
		bo = binary.LittleEndian
	case data[tiff] == 'M' && data[tiff+1] == 'M':
		bo = binary.BigEndian
	default:
		return time.Time{}, false
	}
	ifd0 := bo.Uint32(data[tiff+4 : tiff+8])
	if ifd0 == 0 || tiff+int(ifd0)+2 > len(data) {
		return time.Time{}, false
	}
	exifIFD, ok := ifdLong(data, tiff, bo, ifd0, 0x8769) // Exif 子 IFD 指针
	if !ok {
		return time.Time{}, false
	}
	for _, tag := range []uint16{0x9003, 0x0132} { // DateTimeOriginal / DateTime
		if s, ok := ifdString(data, tiff, bo, exifIFD, tag); ok {
			if dt, ok := parseExifDate(s); ok {
				return dt, true
			}
		}
	}
	return time.Time{}, false
}

// ifdLong 在指定 IFD 中查找 LONG 值标签（如 ExifIFD 指针）。
func ifdLong(data []byte, tiff int, bo binary.ByteOrder, ifd uint32, tag uint16) (uint32, bool) {
	off := tiff + int(ifd)
	if off+2 > len(data) {
		return 0, false
	}
	n := int(bo.Uint16(data[off : off+2]))
	for i := 0; i < n; i++ {
		e := off + 2 + i*12
		if e+12 > len(data) {
			return 0, false
		}
		if bo.Uint16(data[e:e+2]) != tag {
			continue
		}
		if bo.Uint16(data[e+2:e+4]) == 4 { // LONG 内联存储
			return bo.Uint32(data[e+8 : e+12]), true
		}
		return 0, false
	}
	return 0, false
}

// ifdString 在指定 IFD 中查找 ASCII 字符串标签。
func ifdString(data []byte, tiff int, bo binary.ByteOrder, ifd uint32, tag uint16) (string, bool) {
	off := tiff + int(ifd)
	if off+2 > len(data) {
		return "", false
	}
	n := int(bo.Uint16(data[off : off+2]))
	for i := 0; i < n; i++ {
		e := off + 2 + i*12
		if e+12 > len(data) {
			return "", false
		}
		if bo.Uint16(data[e:e+2]) != tag {
			continue
		}
		if bo.Uint16(data[e+2:e+4]) != 2 { // ASCII
			return "", false
		}
		cnt := int(bo.Uint32(data[e+4 : e+8]))
		vo := int(bo.Uint32(data[e+8 : e+12]))
		p := tiff + vo
		if cnt <= 1 || p < 0 || p+cnt > len(data) {
			return "", false
		}
		return string(data[p : p+cnt-1]), true // 去掉末尾 \0
	}
	return "", false
}

func parseExifDate(s string) (time.Time, bool) {
	for _, layout := range []string{"2006:01:02 15:04:05", "2006-01-02 15:04:05", "2006:01:02 15:04"} {
		if dt, err := time.Parse(layout, s); err == nil {
			return dt, true
		}
	}
	return time.Time{}, false
}

// decodeImageFile 用标准库解码图片（jpeg/png/gif）。
func decodeImageFile(path string) (image.Image, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	return img, err
}
