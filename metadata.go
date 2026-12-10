package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// copyMetadata 按 cfg 的元数据策略把源文件的人文属性带到输出文件：
//   - 拍摄信息：JPEG 输出的 EXIF（拍摄时间、相机、GPS、MakerNote）
//   - 文件系统时间（创建/修改/访问）
//
// 时间判定策略（“始终保留真实拍摄时间和创建时间”）：
//  1. 拍摄时间取 EXIF DateTimeOriginal，其次 DateTime；解析不出就是没有；
//  2. 默认把源文件的三类时间原样写到输出——压缩不会把创建时间刷成“现在”；
//  3. 勾选「用拍摄时间校准」时，若源文件修改时间比拍摄时间晚 24 小时以上
//     （典型：从手机/网盘拷来，文件时间＝拷贝/同步时间），三者改用拍摄时间；
//     相差在 24 小时内视为“本来就是拍摄时间”，保持原值，避免时区误伤；
//  4. 两项时间策略都关闭时不动输出时间，输出保持创建时刻。
func copyMetadata(src, dst string, kind mediaKind, cfg Config) error {
	var errs []error

	// 只有需要写 EXIF 或校准时间时才解析拍摄时间（RAW 会多读一次文件头）。
	shoot, hasShoot := time.Time{}, false
	if cfg.KeepShootInfo || cfg.UseShootTime {
		shoot, hasShoot = shootTimeOf(src, kind)
	}

	// EXIF 必须先写：injectJPEGExifFile 会重写整个目标文件，
	// 之后设置的文件时间才不会被这次重写冲掉。
	if cfg.KeepShootInfo && isJPEGPath(dst) {
		if seg := sourceEXIF(src, kind); len(seg) > 0 {
			seg = setEXIFOrientation(seg, 1)
			if err := injectJPEGExifFile(dst, seg); err != nil {
				errs = append(errs, fmt.Errorf("写入 EXIF 失败: %w", err))
			}
		}
	}

	if cfg.KeepFileTimes || cfg.UseShootTime {
		ft, err := readFileTimes(src)
		if err != nil {
			errs = append(errs, fmt.Errorf("读取文件时间失败: %w", err))
			return errors.Join(errs...)
		}
		if cfg.UseShootTime && hasShoot && shootCorrectsFileTime(ft.Modify, shoot) {
			ft = fileTimes{Create: shoot, Access: shoot, Modify: shoot}
		} else if !cfg.KeepFileTimes {
			// 不保留源时间、也不需要校准：让输出保持自己的创建时刻。
			return errors.Join(errs...)
		}
		if err := writeFileTimes(dst, ft); err != nil {
			errs = append(errs, fmt.Errorf("写入文件时间失败: %w", err))
		}
	}
	return errors.Join(errs...)
}

// shootTimeSkew 是「文件时间明显晚于拍摄时间」的判定阈值。
// 相机直出或已归档过的照片，两个时间通常相差几秒到几分钟；
// 跨天就说明文件时间来自拷贝/同步，而不是拍摄那一刻。
const shootTimeSkew = 24 * time.Hour

// shootCorrectsFileTime 判断是否该用拍摄时间覆盖文件时间。
// 只在“文件时间明显更晚”时覆盖；文件时间更早（多为时区/时钟偏差）
// 保持原样，避免把本来正确的时间改坏。
func shootCorrectsFileTime(fileTime, shoot time.Time) bool {
	if !validDate(shoot) || fileTime.IsZero() {
		return false
	}
	return fileTime.Sub(shoot) > shootTimeSkew
}

// shootTimeOf 解析源文件的拍摄时间：JPEG 取 EXIF APP1，
// RAW/TIFF 取 IFD0 或 ExifIFD 的 DateTimeOriginal / DateTime。
// 没有 EXIF 或日期非法（如 1970）时返回 false，由调用方回落到文件时间。
func shootTimeOf(src string, kind mediaKind) (time.Time, bool) {
	seg := sourceEXIF(src, kind)
	if len(seg) < 10 {
		return time.Time{}, false
	}
	t, ok := exifTimeFromTIFF(seg[10:]) // 跳过 FFE1 + 长度(2) + "Exif\0\0"(6)
	if !ok || !validDate(t) {
		return time.Time{}, false
	}
	return t, true
}

func isJPEGPath(p string) bool {
	ext := strings.ToLower(filepath.Ext(p))
	return ext == ".jpg" || ext == ".jpeg"
}

// injectJPEGExifFile 把 seg 插入 JPEG 文件：流式重写，避免整文件读入内存。
// 规则与 injectJPEGExif 一致：先移除输出中已有的 EXIF APP1（保留 XMP 等其它
// APP1），再插入到首个 APP0 之后（没有 APP0 则紧跟 SOI）。
func injectJPEGExifFile(dst string, seg []byte) error {
	f, err := os.Open(dst)
	if err != nil {
		return err
	}
	defer f.Close()
	// 头部 64KB 足以覆盖 SOI、APP0 与 EXIF APP1（JPEG 段长度上限约 64KB）。
	head := make([]byte, 64*1024)
	n, rerr := io.ReadFull(f, head)
	if rerr != nil && rerr != io.EOF && rerr != io.ErrUnexpectedEOF {
		return rerr
	}
	head = head[:n]
	if len(head) < 2 || head[0] != 0xFF || head[1] != 0xD8 {
		return errors.New("输出不是 JPEG")
	}
	cleaned := stripExifAPP1(head)
	pos := 2
	if len(cleaned) >= 6 && cleaned[2] == 0xFF && cleaned[3] == 0xE0 {
		l := int(binary.BigEndian.Uint16(cleaned[4:6]))
		if 2+2+l <= len(cleaned) {
			pos = 2 + 2 + l
		}
	}

	tmp, err := os.CreateTemp(filepath.Dir(dst), ".exif-inject-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	if _, err := tmp.Write(cleaned[:pos]); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(seg); err != nil {
		tmp.Close()
		return err
	}
	// cleaned[pos:] 与文件剩余部分一次拷贝完成。
	if _, err := io.Copy(tmp, io.MultiReader(bytes.NewReader(cleaned[pos:]), f)); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	// 显式关闭源文件句柄：Windows 上未关闭的句柄会阻止删除/覆盖目标文件。
	if err := f.Close(); err != nil {
		return err
	}
	// Windows 上 os.Rename 覆盖已存在文件可能被拒，先删除再改名。
	if err := os.Remove(dst); err != nil && !os.IsNotExist(err) {
		return err
	}
	return os.Rename(tmpName, dst)
}

// exifReadLimit 是 sourceEXIF 首次读取的最大字节数。EXIF/TIFF 头通常在文件
// 头部 256KB 以内，足以覆盖绝大多数情况；仅在需要回退到全文件扫描时才全量读取。
const exifReadLimit = 256 * 1024

// fullReadLimit 是回退全文件扫描时的最大读取量。绝大多数 RAW 的内嵌预览
// 在前 10MB 以内；超过此限制仍未找到时放弃，避免大文件全量读入内存。
const fullReadLimit = 10 * 1024 * 1024

// sourceEXIF 根据源类型提取一个完整的 EXIF APP1 段（含 FFE1 标记与长度），无则返回 nil。
func sourceEXIF(src string, kind mediaKind) []byte {
	// 先用限制读取量尝试提取，避免大文件全量读入内存。
	head, err := readFileHead(src, exifReadLimit)
	if err != nil {
		return nil
	}
	switch kind {
	case kindImage:
		if seg := jpegExifSegment(head); len(seg) > 0 {
			return seg
		}
		// TIFF/BMP 之外的 TIFF 家族（.tif/.tiff）：文件头本身就是 IFD 结构，
		// 转成 APP1 后可以注入 JPEG 输出，否则 TIFF 源的拍摄时间会丢。
		if seg := extractTIFFExif(head); len(seg) > 0 {
			return seg
		}
		// HEIC/HEIF/AVIF 把 EXIF 存成容器里的独立 item（裸 TIFF），
		// 没有 JPEG 的 "Exif\0\0" 前缀，需要先定位 TIFF 起点。
		if isExtStillPath(src) {
			for _, blk := range tiffBlocksIn(head) {
				if seg := extractTIFFExif(blk); len(seg) > 0 {
					return seg
				}
			}
		}
		return nil
	case kindRaw:
		// 优先从 RAW 自身的 TIFF IFD 结构读取 EXIF（如 Sony ARW 的内嵌预览
		// 往往不含 EXIF APP1，只能从主 IFD0/ExifIFD 提取）。
		if e := extractTIFFExif(head); len(e) > 0 {
			return e
		}
	}
	// 回退：只有 RAW 需要全文件扫描内嵌 JPEG；普通图片没有 EXIF 时
	// 直接返回，避免为大图做无意义的整文件读取。
	if kind != kindRaw {
		return nil
	}
	// 限制读取量：绝大多数 RAW 的内嵌预览在前 10MB 以内，避免大文件全量读入内存。
	data, err := readLimitedFile(src, fullReadLimit)
	if err != nil {
		return nil
	}
	if kind == kindRaw {
		if j := tiffEmbeddedJPEG(data); len(j) > 0 {
			if e := jpegExifSegment(j); len(e) > 0 {
				return e
			}
		}
		if j := scanLargestJPEG(data); len(j) > 0 {
			if e := jpegExifSegment(j); len(e) > 0 {
				return e
			}
		}
	}
	return nil
}

// readLimitedFile 读取文件前 limit 字节（比 os.ReadFile 更安全，避免大文件全量读入）。
func readLimitedFile(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	buf := make([]byte, limit)
	n, err := io.ReadFull(f, buf)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return nil, err
	}
	return buf[:n], nil
}

// readFileHead 读取文件前 limit 字节；文件不足 limit 时返回全部内容。
func readFileHead(path string, limit int) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	buf := make([]byte, limit)
	n, err := io.ReadFull(f, buf)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return nil, err
	}
	return buf[:n], nil
}

// jpegExifSegment 扫描 JPEG 段，返回第一个 EXIF APP1 段（FFE1 + 长度 + "Exif\0\0" + TIFF）。
func jpegExifSegment(data []byte) []byte {
	if len(data) < 4 || data[0] != 0xFF || data[1] != 0xD8 {
		return nil
	}
	i := 2
	for i+3 < len(data) {
		if data[i] != 0xFF {
			break
		}
		marker := data[i+1]
		if marker == 0xD8 || marker == 0x01 || (marker >= 0xD0 && marker <= 0xD7) {
			i += 2
			continue
		}
		if marker == 0xDA { // SOS：之后为压缩数据
			break
		}
		segLen := int(binary.BigEndian.Uint16(data[i+2 : i+4]))
		if segLen < 2 {
			break
		}
		end := i + 2 + segLen
		if end > len(data) {
			break
		}
		if marker == 0xE1 && end-i >= 10 && bytes.Equal(data[i+4:i+10], []byte("Exif\x00\x00")) {
			return append([]byte(nil), data[i:end]...)
		}
		i = end
	}
	return nil
}

// injectJPEGExif 将 seg 插入 JPEG，先移除输出中已有的 EXIF APP1（保留 XMP 等其它 APP1）。
func injectJPEGExif(jpeg, seg []byte) []byte {
	if len(seg) == 0 || len(jpeg) < 2 || jpeg[0] != 0xFF || jpeg[1] != 0xD8 {
		return jpeg
	}
	cleaned := stripExifAPP1(jpeg)
	pos := 2
	if len(cleaned) >= 6 && cleaned[2] == 0xFF && cleaned[3] == 0xE0 {
		l := int(binary.BigEndian.Uint16(cleaned[4:6]))
		if 2+2+l <= len(cleaned) {
			pos = 2 + 2 + l
		}
	}
	out := make([]byte, 0, len(cleaned)+len(seg))
	out = append(out, cleaned[:pos]...)
	out = append(out, seg...)
	out = append(out, cleaned[pos:]...)
	return out
}

func stripExifAPP1(data []byte) []byte {
	if len(data) < 4 || data[0] != 0xFF || data[1] != 0xD8 {
		return data
	}
	out := make([]byte, 0, len(data))
	out = append(out, data[0], data[1])
	i := 2
	for i+1 < len(data) {
		if data[i] != 0xFF {
			out = append(out, data[i:]...)
			return out
		}
		marker := data[i+1]
		if marker == 0xDA {
			out = append(out, data[i:]...)
			return out
		}
		if marker == 0xD8 || marker == 0x01 || (marker >= 0xD0 && marker <= 0xD7) {
			out = append(out, data[i:i+2]...)
			i += 2
			continue
		}
		if i+4 > len(data) {
			out = append(out, data[i:]...)
			return out
		}
		segLen := int(binary.BigEndian.Uint16(data[i+2 : i+4]))
		end := i + 2 + segLen
		if segLen < 2 || end > len(data) {
			out = append(out, data[i:]...)
			return out
		}
		isExif := marker == 0xE1 && end-i >= 10 && bytes.Equal(data[i+4:i+10], []byte("Exif\x00\x00"))
		if !isExif {
			out = append(out, data[i:end]...)
		}
		i = end
	}
	if i < len(data) {
		out = append(out, data[i:]...)
	}
	return out
}

// setEXIFOrientation 在 APP1 段的 IFD0 中把 Orientation(0x0112) 设为 v。
// 用于像素已被自动旋转后，避免查看器再次旋转。找不到该标签时原样返回。
func setEXIFOrientation(seg []byte, v uint16) []byte {
	if len(seg) < 12 || seg[0] != 0xFF || seg[1] != 0xE1 {
		return seg
	}
	tiff := seg[10:] // 跳过 FF E1 len(2) + "Exif\0\0"(6)
	if len(tiff) < 8 {
		return seg
	}
	var order binary.ByteOrder
	switch {
	case tiff[0] == 'I' && tiff[1] == 'I':
		order = binary.LittleEndian
	case tiff[0] == 'M' && tiff[1] == 'M':
		order = binary.BigEndian
	default:
		return seg
	}
	if order.Uint16(tiff[2:4]) != 0x002A {
		return seg
	}
	ifd0 := int(order.Uint32(tiff[4:8]))
	if ifd0 <= 0 || ifd0+2 > len(tiff) {
		return seg
	}
	n := int(order.Uint16(tiff[ifd0:]))
	for i := 0; i < n; i++ {
		e := ifd0 + 2 + i*12
		if e+12 > len(tiff) {
			break
		}
		if order.Uint16(tiff[e:]) == 0x0112 {
			out := append([]byte(nil), seg...)
			order.PutUint16(out[10+e+8:10+e+10], v)
			return out
		}
	}
	return seg
}

// exifOrientationFromTIFF 读取 TIFF 头中 IFD0 的 Orientation(0x0112)。
// 缺失、越界或取值非法时一律返回 1（正常方向）。
func exifOrientationFromTIFF(tiff []byte) int {
	bo, ok := tiffByteOrder(tiff)
	if !ok || bo.Uint16(tiff[2:4]) != 0x002A {
		return 1
	}
	ifd0 := int(bo.Uint32(tiff[4:8]))
	if ifd0 <= 0 || ifd0+2 > len(tiff) {
		return 1
	}
	n := int(bo.Uint16(tiff[ifd0:]))
	for i := 0; i < n; i++ {
		e := ifd0 + 2 + i*12
		if e+12 > len(tiff) {
			break
		}
		if bo.Uint16(tiff[e:]) != 0x0112 {
			continue
		}
		if v := int(bo.Uint16(tiff[e+8:])); v >= 1 && v <= 8 {
			return v
		}
		return 1
	}
	return 1
}

// fileOrientation 返回解码后像素还需要额外旋转多少才能与原始照片一致，
// 即 EXIF Orientation（1..8）。JPEG 取 EXIF APP1，TIFF 家族直接读 IFD0，
// 其它格式（PNG/GIF/WebP）没有该标签时返回 1。
//
// 图像解码器和 <img> 都不会按 EXIF 旋转像素，所以缩略图必须自己转，
// 否则竖拍照片在预览里是躺着的，与资源管理器里的原始照片方向不一致。
func fileOrientation(path string) int {
	head, err := readFileHead(path, exifReadLimit)
	if err != nil {
		return 1
	}
	return orientationFromHead(head)
}

// orientationFromHead 与 fileOrientation 相同，但吃已经读好的文件头。
func orientationFromHead(head []byte) int {
	if len(head) >= 2 && head[0] == 0xFF && head[1] == 0xD8 {
		// APP1 段结构：FF E1 len(2) + "Exif\0\0"(6) + TIFF
		if seg := jpegExifSegment(head); len(seg) > 10 {
			return exifOrientationFromTIFF(seg[10:])
		}
		return 1
	}
	return exifOrientationFromTIFF(head)
}

// exifSkipTag 返回该 TIFF 标签是否应跳过：这些标签数据量大、且多为厂商私有或
// 与文件绝对偏移绑定，搬移到新位置后会失效甚至撑爆 APP1 段大小上限（64KB）。
func exifSkipTag(tag uint16) bool {
	switch tag {
	case 0x927C, // MakerNote（厂商私有，体积大）
		0x02BC, // XMP（ApplicationNotes）
		0x8649, // Photoshop ImageResources
		0x83BB, // IPTC-NAA
		0xC4A5, // PrintIM
		0x014A, // SubIFDs（指向原文件内的子图，搬移后失效）
		0x0201, // JPEGInterchangeFormat（缩略图偏移）
		0x0202: // JPEGInterchangeFormatLength
		return true
	}
	return false
}

func exifTypeSize(t uint16) int {
	switch t {
	case 1, 2, 6, 7: // BYTE, ASCII, SBYTE, UNDEFINED
		return 1
	case 3, 8: // SHORT, SSHORT
		return 2
	case 4, 9, 11, 13: // LONG, SLONG, FLOAT, IFD
		return 4
	case 5, 10, 12: // RATIONAL, SRATIONAL, DOUBLE
		return 8
	}
	return 0
}

// tiffWriter 把源 TIFF 的 IFD 结构重新写入一个自包含的缓冲区，并重算所有偏移。
type tiffWriter struct {
	bo  binary.ByteOrder
	buf []byte
}

// copyIFD 拷贝从 off 开始的 IFD（递归处理 ExifIFD/GPS/Interop 指针），返回新 IFD 偏移。
func (w *tiffWriter) copyIFD(data []byte, off uint32) uint32 {
	bo := w.bo
	if off == 0 || int64(off)+2 > int64(len(data)) {
		return 0
	}
	n := int(bo.Uint16(data[off:]))
	entryBase := int(off) + 2
	if entryBase+n*12+4 > len(data) {
		return 0
	}
	// 先筛选出需要保留的条目（跳过厂商私有/体积过大/绑定原文件偏移的标签）。
	kept := make([]int, 0, n)
	for i := 0; i < n; i++ {
		e := entryBase + i*12
		if exifSkipTag(bo.Uint16(data[e:])) {
			continue
		}
		kept = append(kept, e)
	}
	ifdStart := uint32(len(w.buf))
	w.buf = append(w.buf, make([]byte, 2+len(kept)*12+4)...)
	bo.PutUint16(w.buf[ifdStart:], uint16(len(kept)))
	bo.PutUint32(w.buf[ifdStart+2+uint32(len(kept))*12:], 0) // 不复制下一 IFD（缩略图）
	for i, e := range kept {
		ep := int(ifdStart) + 2 + i*12
		tag := bo.Uint16(data[e:])
		copy(w.buf[ep:ep+12], data[e:e+12])
		switch tag {
		case 0x8769, 0x8825, 0xA005: // ExifIFD / GPS / Interop：递归拷贝子 IFD
			// 注意：先递归（可能使 w.buf 重新分配），之后再把新偏移写回，
			// 否则 w.buf[ep+8:] 会指向被丢弃的旧底层数组。
			child := w.copyIFD(data, bo.Uint32(data[e+8:]))
			bo.PutUint32(w.buf[ep+8:], child)
		default:
			typ := bo.Uint16(data[e+2:])
			count := bo.Uint32(data[e+4:])
			sz := exifTypeSize(typ)
			total := int64(sz) * int64(count)
			if sz > 0 && total > 4 {
				vOff := bo.Uint32(data[e+8:])
				if int64(vOff)+total <= int64(len(data)) {
					newOff := uint32(len(w.buf))
					w.buf = append(w.buf, data[vOff:vOff+uint32(total)]...)
					bo.PutUint32(w.buf[ep+8:], newOff)
				} else {
					bo.PutUint32(w.buf[ep+8:], 0)
				}
			}
		}
	}
	return ifdStart
}

// wrapExifAPP1 把一段 TIFF 数据包装成 EXIF APP1 段（FF E1 + 长度 + "Exif\0\0" + TIFF）。
func wrapExifAPP1(tiff []byte) []byte {
	segLen := len(tiff) + 6 + 2
	if segLen > 0xFFFF {
		return nil
	}
	seg := make([]byte, 0, segLen)
	seg = append(seg, 0xFF, 0xE1, byte(segLen>>8), byte(segLen))
	seg = append(seg, "Exif\x00\x00"...)
	seg = append(seg, tiff...)
	return seg
}

func tiffByteOrder(data []byte) (binary.ByteOrder, bool) {
	if len(data) < 8 {
		return nil, false
	}
	switch {
	case data[0] == 'I' && data[1] == 'I':
		return binary.LittleEndian, true
	case data[0] == 'M' && data[1] == 'M':
		return binary.BigEndian, true
	}
	return nil, false
}

// extractTIFFExif 从 TIFF/RAW 文件本身提取 EXIF，构建一个自包含的 EXIF APP1 段。
// 优先使用“原样前缀”策略（完整保留 MakerNote 等厂商私有数据），失败时退回结构化重排。
func extractTIFFExif(data []byte) []byte {
	if seg := verbatimTIFFExif(data); seg != nil {
		return seg
	}
	return structuredTIFFExif(data)
}

// tiffBlocksIn 在任意容器字节流里找出 TIFF 结构的起点（最多返回 4 处）。
// 用途：HEIC/HEIF/AVIF 把 EXIF 作为独立 item 存成裸 TIFF，前面没有
// JPEG 的 "Exif\0\0" 签名，只能按字节序标记 II*\0 / MM\0* 定位。
// 会校验 IFD0 偏移是否落在块内，避免把普通二进制里的巧合字节当成 TIFF。
func tiffBlocksIn(data []byte) [][]byte {
	var out [][]byte
	for i := 0; i+8 <= len(data); i++ {
		be := data[i] == 'M' && data[i+1] == 'M' && data[i+2] == 0x00 && data[i+3] == 0x2A
		le := data[i] == 'I' && data[i+1] == 'I' && data[i+2] == 0x2A && data[i+3] == 0x00
		if !be && !le {
			continue
		}
		blk := data[i:]
		if bo, ok := tiffByteOrder(blk); ok {
			ifd0 := bo.Uint32(blk[4:8])
			if ifd0 >= 8 && int(ifd0) < len(blk) {
				out = append(out, blk)
			}
		}
		i += 3
		if len(out) >= 4 {
			break
		}
	}
	return out
}

// verbatimTIFFExif 复制源文件从偏移 0 开始、覆盖全部元数据的一段前缀。
// TIFF 内部偏移都是相对文件头（偏移 0）的绝对值，因此原样复制后所有偏移依然有效，
// 包括 MakerNote、XMP 等无法安全重排的厂商私有数据。缩略图/子图指针会被清零。
func verbatimTIFFExif(data []byte) []byte {
	bo, ok := tiffByteOrder(data)
	if !ok || bo.Uint16(data[2:4]) != 0x002A {
		return nil
	}
	ifd0 := int(bo.Uint32(data[4:8]))
	if ifd0 <= 0 || ifd0+2 > len(data) {
		return nil
	}
	n := 8
	var patches []int
	var visit func(off, depth int)
	visit = func(off, depth int) {
		if depth > 4 || off <= 0 || off+2 > len(data) {
			return
		}
		cnt := int(bo.Uint16(data[off:]))
		if off+2+cnt*12+4 > len(data) {
			return
		}
		for i := 0; i < cnt; i++ {
			e := off + 2 + i*12
			tag := bo.Uint16(data[e:])
			switch tag {
			case 0x8769, 0x8825, 0xA005: // ExifIFD / GPS / Interop 子 IFD
				child := int(bo.Uint32(data[e+8:]))
				if child > n {
					n = child
				}
				visit(child, depth+1)
				continue
			case 0x0201, 0x0202, 0x014A: // 缩略图 / 子图指针：清除
				patches = append(patches, e+8)
				continue
			}
			sz := exifTypeSize(bo.Uint16(data[e+2:]))
			total := sz * int(bo.Uint32(data[e+4:]))
			if sz > 0 && total > 4 {
				if vo := int(bo.Uint32(data[e+8:])); vo+total > n {
					n = vo + total
				}
			}
		}
		if np := off + 2 + cnt*12 + 4; np > n {
			n = np
		}
	}
	visit(ifd0, 0)
	// n 由文件里的偏移量推算而来。截断或损坏的文件（尤其是头 256KB 之外还有
	// 元数据的 RAW）可能算出超过实际长度的 n，直接切片会越界 panic，这里一并挡掉。
	if n <= 8 || n > len(data) || n+6+2 > 0xFFFF {
		return nil
	}
	buf := make([]byte, n)
	copy(buf, data[:n])
	for _, p := range patches {
		if p+4 <= len(buf) {
			bo.PutUint32(buf[p:], 0)
		}
	}
	// 清空 IFD0 的“下一 IFD”指针：避免指向被截断的块外数据。
	if cnt := int(bo.Uint16(buf[ifd0:])); ifd0+2+cnt*12+4 <= len(buf) {
		bo.PutUint32(buf[ifd0+2+cnt*12:], 0)
	}
	return wrapExifAPP1(buf)
}

// structuredTIFFExif 逐 IFD 重排元数据（跳过 MakerNote 等），当原样前缀过大时使用。
func structuredTIFFExif(data []byte) []byte {
	bo, ok := tiffByteOrder(data)
	if !ok || bo.Uint16(data[2:4]) != 0x002A {
		return nil
	}
	w := &tiffWriter{bo: bo, buf: make([]byte, 8)}
	copy(w.buf, data[0:8])
	ifd0 := w.copyIFD(data, bo.Uint32(data[4:8]))
	if ifd0 == 0 {
		return nil
	}
	bo.PutUint32(w.buf[4:8], ifd0)
	return wrapExifAPP1(w.buf)
}
