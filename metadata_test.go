package main

import (
	"bytes"
	"encoding/binary"
	"testing"
)

// buildSyntheticRaw 构造一个最小的小端 TIFF：
//
//	IFD0: Make / Model / Orientation / ExifIFD 指针
//	ExifIFD: FNumber(RATIONAL) / ISO(SHORT) / DateTimeOriginal(ASCII)
//
// 用于验证从 TIFF/RAW 提取 EXIF，尤其是嵌套 ExifIFD 的偏移重算。
func buildSyntheticRaw() []byte {
	le := binary.LittleEndian
	var b []byte
	u16 := func(v uint16) { var t [2]byte; le.PutUint16(t[:], v); b = append(b, t[:]...) }
	u32 := func(v uint32) { var t [4]byte; le.PutUint32(t[:], v); b = append(b, t[:]...) }

	b = append(b, 'I', 'I')
	u16(0x002A)
	u32(8) // IFD0 @8

	// IFD0：4 个条目
	u16(4)
	u16(0x010F)
	u16(2)
	u32(5)
	u32(62) // Make -> "SONY\0"
	u16(0x0110)
	u16(2)
	u32(9)
	u32(67) // Model -> "ILCE-7M3\0"
	u16(0x0112)
	u16(3)
	u32(1)
	u16(6)
	u16(0) // Orientation = 6
	u16(0x8769)
	u16(4)
	u32(1)
	u32(76) // ExifIFD 指针
	u32(0)

	b = append(b, []byte("SONY\x00")...)     // 62
	b = append(b, []byte("ILCE-7M3\x00")...) // 67 -> 76

	// ExifIFD @76：3 个条目
	u16(3)
	u16(0x829D)
	u16(5)
	u32(1)
	u32(118) // FNumber -> RATIONAL @118
	u16(0x8827)
	u16(3)
	u32(1)
	u16(100)
	u16(0) // ISO = 100（内联）
	u16(0x9003)
	u16(2)
	u32(20)
	u32(126) // DateTimeOriginal -> @126
	u32(0)

	u32(14)                                             // FNumber 分子 @118
	u32(10)                                             // FNumber 分母 @122
	b = append(b, []byte("2025:04:05 10:20:30\x00")...) // @126
	return b
}

// tiffInfo 解析 EXIF APP1 段，返回 TIFF 块与 IFD0 偏移。
func tiffInfo(seg []byte) ([]byte, binary.ByteOrder, int, bool) {
	if len(seg) < 12 || seg[0] != 0xFF || seg[1] != 0xE1 || !bytes.Equal(seg[4:10], []byte("Exif\x00\x00")) {
		return nil, nil, 0, false
	}
	tiff := seg[10:]
	var order binary.ByteOrder
	switch {
	case tiff[0] == 'I' && tiff[1] == 'I':
		order = binary.LittleEndian
	case tiff[0] == 'M' && tiff[1] == 'M':
		order = binary.BigEndian
	default:
		return nil, nil, 0, false
	}
	if len(tiff) < 8 || order.Uint16(tiff[2:4]) != 0x002A {
		return nil, nil, 0, false
	}
	return tiff, order, int(order.Uint32(tiff[4:8])), true
}

// entryValue 在 IFD 中查找 tag，返回类型/数量/值偏移/内联 4 字节。
func entryValue(tiff []byte, bo binary.ByteOrder, ifdOff int, tag uint16) (typ uint16, count uint32, valOff int, inline []byte, ok bool) {
	if ifdOff <= 0 || ifdOff+2 > len(tiff) {
		return 0, 0, 0, nil, false
	}
	n := int(bo.Uint16(tiff[ifdOff:]))
	for i := 0; i < n; i++ {
		e := ifdOff + 2 + i*12
		if e+12 > len(tiff) {
			break
		}
		if bo.Uint16(tiff[e:]) == tag {
			return bo.Uint16(tiff[e+2:]), bo.Uint32(tiff[e+4:]), int(bo.Uint32(tiff[e+8:])), tiff[e+8 : e+12], true
		}
	}
	return 0, 0, 0, nil, false
}

func exifOrientationOf(seg []byte) int {
	tiff, bo, ifd0, ok := tiffInfo(seg)
	if !ok {
		return -1
	}
	_, _, _, in, ok := entryValue(tiff, bo, ifd0, 0x0112)
	if !ok || len(in) < 2 {
		return -1
	}
	return int(bo.Uint16(in))
}

func TestExtractTIFFExifFromRaw(t *testing.T) {
	seg := extractTIFFExif(buildSyntheticRaw())
	if len(seg) < 12 || seg[0] != 0xFF || seg[1] != 0xE1 {
		t.Fatalf("expected APP1 EXIF segment, got % x", seg)
	}
	if !bytes.Equal(seg[4:10], []byte("Exif\x00\x00")) {
		t.Fatalf("missing Exif identifier")
	}
	for _, want := range []string{"SONY", "ILCE-7M3", "2025:04:05 10:20:30"} {
		if !bytes.Contains(seg, []byte(want)) {
			t.Fatalf("missing %q in extracted EXIF", want)
		}
	}

	tiff, bo, ifd0, ok := tiffInfo(seg)
	if !ok {
		t.Fatalf("invalid TIFF block")
	}
	if o := exifOrientationOf(seg); o != 6 {
		t.Fatalf("orientation=%d, want 6", o)
	}
	if o := exifOrientationOf(setEXIFOrientation(seg, 1)); o != 1 {
		t.Fatalf("orientation after reset=%d, want 1", o)
	}

	// ExifIFD 指针必须指向段内有效位置（回归：曾因 slice 重分配导致偏移失效）。
	_, _, exifOff, _, ok := entryValue(tiff, bo, ifd0, 0x8769)
	if !ok || exifOff <= 0 || exifOff+2 > len(tiff) {
		t.Fatalf("ExifIFD pointer invalid: off=%d tiffLen=%d", exifOff, len(tiff))
	}
	// FNumber = 14/10
	typ, _, vo, _, ok := entryValue(tiff, bo, exifOff, 0x829D)
	if !ok || typ != 5 || vo+8 > len(tiff) {
		t.Fatalf("FNumber missing/invalid (ok=%v typ=%d off=%d)", ok, typ, vo)
	}
	if num, den := bo.Uint32(tiff[vo:]), bo.Uint32(tiff[vo+4:]); num != 14 || den != 10 {
		t.Fatalf("FNumber=%d/%d, want 14/10", num, den)
	}
	// ISO = 100
	if _, _, _, in, ok := entryValue(tiff, bo, exifOff, 0x8827); !ok || bo.Uint16(in) != 100 {
		t.Fatalf("ISO missing or != 100")
	}
}

// buildSyntheticWithMakerNote 构造带厂商私有 MakerNote 的小 TIFF，用于验证
// “原样前缀拷贝”会完整保留 MakerNote 数据。
func buildSyntheticWithMakerNote() []byte {
	le := binary.LittleEndian
	var b []byte
	u16 := func(v uint16) { var t [2]byte; le.PutUint16(t[:], v); b = append(b, t[:]...) }
	u32 := func(v uint32) { var t [4]byte; le.PutUint32(t[:], v); b = append(b, t[:]...) }

	b = append(b, 'I', 'I')
	u16(0x002A)
	u32(8)
	// IFD0 @8：ExifIFD 指针
	u16(1)
	u16(0x8769)
	u16(4)
	u32(1)
	u32(26)
	u32(0)
	// ExifIFD @26：MakerNote(UNDEFINED, 8)
	u16(1)
	u16(0x927C)
	u16(7)
	u32(8)
	u32(44)
	u32(0)
	// MakerNote 数据 @44
	b = append(b, []byte("MAKER123")...)
	return b
}

func TestExtractTIFFExifVerbatimKeepsMakerNote(t *testing.T) {
	seg := extractTIFFExif(buildSyntheticWithMakerNote())
	if seg == nil {
		t.Fatal("extractTIFFExif returned nil")
	}
	if !bytes.Contains(seg, []byte("MAKER123")) {
		t.Fatalf("MakerNote blob was not preserved verbatim")
	}
	tiff, bo, ifd0, ok := tiffInfo(seg)
	if !ok {
		t.Fatal("invalid TIFF block")
	}
	_, _, exifOff, _, ok := entryValue(tiff, bo, ifd0, 0x8769)
	if !ok {
		t.Fatal("ExifIFD pointer missing")
	}
	_, _, mnOff, _, ok := entryValue(tiff, bo, exifOff, 0x927C)
	if !ok || mnOff+8 > len(tiff) {
		t.Fatalf("MakerNote tag missing/invalid (ok=%v off=%d)", ok, mnOff)
	}
	if got := string(tiff[mnOff : mnOff+8]); got != "MAKER123" {
		t.Fatalf("MakerNote content=%q, want MAKER123", got)
	}
}

func TestExtractTIFFExifNonTIFF(t *testing.T) {
	if seg := extractTIFFExif([]byte("\x89PNG\r\n\x1a\n....")); seg != nil {
		t.Fatalf("PNG should not yield EXIF, got %d bytes", len(seg))
	}
	if seg := extractTIFFExif(nil); seg != nil {
		t.Fatalf("nil should yield nil")
	}
}

// TestVerbatimTIFFExifTruncated 覆盖“元数据偏移超出实际长度”的截断文件：
// 旧实现会按推算出的 n 直接 data[:n]，越界 panic；现在应安全返回并退回结构化路径。
func TestVerbatimTIFFExifTruncated(t *testing.T) {
	le := binary.LittleEndian
	buf := make([]byte, 40)
	copy(buf, "II")
	le.PutUint16(buf[2:], 42)
	le.PutUint32(buf[4:], 8)       // IFD0
	le.PutUint16(buf[8:], 1)       // 条目数
	le.PutUint16(buf[10:], 0x0100) // 宽度
	le.PutUint16(buf[12:], 3)      // SHORT
	le.PutUint32(buf[14:], 60000)  // 计数被夸大 → n 远超真实长度
	le.PutUint16(buf[18:], 0)
	le.PutUint32(buf[22:], 0) // 无下一个 IFD

	if seg := verbatimTIFFExif(buf); seg != nil {
		t.Fatalf("越界数据不应产出 EXIF，得到 %d 字节", len(seg))
	}
	// 整条链路也不能崩。
	_ = extractTIFFExif(buf)
}
