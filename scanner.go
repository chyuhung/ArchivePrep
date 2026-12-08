package main

import (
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
		if err := filepath.Walk(root, walkFn); err != nil {
			return items, err
		}
	} else {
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
	}

	// 两种扫描模式都按日期排序（无日期的排最后），避免递归时按路径乱序。
	sortPhotoItems(items)
	return items, nil
}

// sortPhotoItems 按解析出的日期排序（无日期的排最后），路径作为次级键。
func sortPhotoItems(items []PhotoItem) {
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
// 仅处理 JPEG：HEIC/RAW 等复杂格式直接回退文件修改时间。
func exifDateTime(path string) (time.Time, bool) {
	ext := strings.ToLower(filepath.Ext(path))
	if readOnlyImageExts[ext] {
		// HEIC/AVIF：EXIF 是容器里的一个独立 item，载荷是裸 TIFF（无 JPEG 的 Exif 头），
		// 只能在字节流里定位 TIFF 起点后复用同一套 IFD 解析。
		head, err := readFileHead(path, exifReadLimit)
		if err != nil {
			return time.Time{}, false
		}
		for _, blk := range tiffBlocksIn(head) {
			if dt, ok := exifTimeFromTIFF(blk); ok {
				return dt, true
			}
		}
		return time.Time{}, false
	}
	if ext != ".jpg" && ext != ".jpeg" {
		return time.Time{}, false
	}
	// EXIF APP1 一般位于文件头几十 KB 内；只读头部，避免每张照片整文件读取。
	head, err := readFileHead(path, exifReadLimit)
	if err != nil {
		return time.Time{}, false
	}
	// 用统一的 JPEG 段扫描：APP1 不一定紧跟 SOI（前面常有 APP0/JFIF）。
	seg := jpegExifSegment(head)
	if len(seg) < 10 {
		return time.Time{}, false
	}
	return exifTimeFromTIFF(seg[10:]) // 跳过 FFE1 + 长度(2) + "Exif\0\0"(6)
}

// exifTimeFromTIFF 从 TIFF 结构解析拍摄时间。JPEG 的 APP1 载荷、
// RAW/TIFF 的文件头都是同一套 IFD 布局，因此压缩链路可以直接复用。
// 取 DateTimeOriginal(0x9003) 优先，DateTime(0x0132) 兜底。
func exifTimeFromTIFF(tiff []byte) (time.Time, bool) {
	if len(tiff) < 8 {
		return time.Time{}, false
	}
	bo, ok := tiffByteOrder(tiff)
	if !ok || bo.Uint16(tiff[2:4]) != 0x002A {
		return time.Time{}, false
	}
	ifd0 := bo.Uint32(tiff[4:8])
	if ifd0 == 0 || int(ifd0)+2 > len(tiff) {
		return time.Time{}, false
	}

	check := func(off uint32, tag uint16) (time.Time, bool) {
		s, ok := ifdString(tiff, 0, bo, off, tag)
		if !ok {
			return time.Time{}, false
		}
		return parseExifDate(s)
	}
	// DateTimeOriginal 通常在 ExifIFD；DateTime 通常在 IFD0。
	// 两处都查一遍，兼容不同厂商的写入习惯。
	if exifIFD, ok := ifdLong(tiff, 0, bo, ifd0, 0x8769); ok {
		if dt, ok := check(exifIFD, 0x9003); ok {
			return dt, true
		}
		if dt, ok := check(exifIFD, 0x0132); ok {
			return dt, true
		}
	}
	if dt, ok := check(ifd0, 0x0132); ok {
		return dt, true
	}
	if dt, ok := check(ifd0, 0x9003); ok {
		return dt, true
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
	// EXIF 时间没有时区，按本地墙上时间解释；用 time.Parse 会当作 UTC，
	// 后续 .Local() 会把 10:00 错变成 18:00（UTC+8）。
	for _, layout := range []string{"2006:01:02 15:04:05", "2006-01-02 15:04:05", "2006:01:02 15:04"} {
		if dt, err := time.ParseInLocation(layout, s, time.Local); err == nil {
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
