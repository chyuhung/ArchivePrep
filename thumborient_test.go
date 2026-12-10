package main

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"testing"
)

// 内嵌缩略图的方向必须和大图（完整解码按主文件 EXIF 摆正）一致，
// 否则同一张竖拍照片在网格里躺着、在灯箱里立着。

// jpegHead 生成一张 w×h 的 JPEG 文件头（带 EXIF Orientation）。
func jpegHead(t *testing.T, w, h int, orient uint16) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{uint8(x), uint8(y), 128, 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 80}); err != nil {
		t.Fatal(err)
	}
	return injectJPEGExif(buf.Bytes(), buildExifAPP1(orient))
}

// plainJPEG 生成一张不带 EXIF 的 JPEG（内嵌缩略图通常就是这样）。
func plainJPEG(t *testing.T, w, h int) ([]byte, image.Image) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 80}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes(), img
}

func TestJpegStoredSize(t *testing.T) {
	head := jpegHead(t, 400, 300, 6)
	w, h, ok := jpegStoredSize(head)
	if !ok || w != 400 || h != 300 {
		t.Fatalf("stored size = %dx%d ok=%v, want 400x300", w, h, ok)
	}
	if _, _, ok := jpegStoredSize([]byte("not a jpeg")); ok {
		t.Fatal("非 JPEG 不应解析出尺寸")
	}
}

// 主图 orient=6（顺时针 90°）：存储 400×300，摆正后是 300×400。
// 内嵌图若还是传感器方向（4:3），就得跟着转；已经摆正（3:4）就不能再转。
func TestEmbeddedThumbOrientationByAspect(t *testing.T) {
	head := jpegHead(t, 400, 300, 6)

	embed, _ := plainJPEG(t, 160, 120) // 4:3，与存储方向一致
	img := image.NewRGBA(image.Rect(0, 0, 160, 120))
	got, ok := embeddedThumbOrientation(embed, img, head, 6)
	if !ok || got != 6 {
		t.Fatalf("传感器方向的内嵌图 = %d ok=%v, want 6", got, ok)
	}

	embed, _ = plainJPEG(t, 120, 160) // 3:4，已经摆正
	img = image.NewRGBA(image.Rect(0, 0, 120, 160))
	got, ok = embeddedThumbOrientation(embed, img, head, 6)
	if !ok || got != 1 {
		t.Fatalf("已摆正的内嵌图 = %d ok=%v, want 1", got, ok)
	}

	// 被裁过的内嵌图：比例两头都对不上，又没有标签 → 判不出来，调用方应放弃内嵌图。
	img = image.NewRGBA(image.Rect(0, 0, 160, 160))
	got, ok = embeddedThumbOrientation(embed, img, head, 6)
	if ok {
		t.Fatalf("裁剪过的内嵌图不应被判为确定，got=%d", got)
	}
}

// 主图不是 90° 系时宽高比量不出差别，只能信标签。
func TestEmbeddedThumbOrientationNoTranspose(t *testing.T) {
	head := jpegHead(t, 400, 300, 3)
	embed, _ := plainJPEG(t, 160, 120)
	img := image.NewRGBA(image.Rect(0, 0, 160, 120))
	got, ok := embeddedThumbOrientation(embed, img, head, 3)
	if !ok || got != 1 {
		t.Fatalf("orient=3 且无标签 = %d ok=%v, want 1（保持现状）", got, ok)
	}
}

// 内嵌图自带 EXIF 标签时最权威：即使比例对不上也按它来。
func TestEmbeddedThumbOrientationOwnTag(t *testing.T) {
	head := jpegHead(t, 400, 300, 6)
	raw, _ := plainJPEG(t, 160, 160)
	embed := injectJPEGExif(raw, buildExifAPP1(8))
	img := image.NewRGBA(image.Rect(0, 0, 160, 160))
	got, ok := embeddedThumbOrientation(embed, img, head, 6)
	if !ok || got != 8 {
		t.Fatalf("自带标签 = %d ok=%v, want 8", got, ok)
	}
}

// buildTIFFWithIFD1 造一个带 IFD0 + IFD1 的 TIFF，IFD1 里写缩略图自己的 Orientation。
func buildTIFFWithIFD1(ifd0Orient, ifd1Orient uint16) []byte {
	order := binary.LittleEndian
	const ifd0 = 8
	const ifd1 = ifd0 + 2 + 12 + 4
	tiff := make([]byte, ifd1+2+12+4)
	copy(tiff[0:2], []byte{'I', 'I'})
	order.PutUint16(tiff[2:4], 0x002A)
	order.PutUint32(tiff[4:8], ifd0)

	order.PutUint16(tiff[ifd0:], 1)
	e := ifd0 + 2
	order.PutUint16(tiff[e:], 0x0112)
	order.PutUint16(tiff[e+2:], 3)
	order.PutUint32(tiff[e+4:], 1)
	order.PutUint16(tiff[e+8:], ifd0Orient)
	order.PutUint32(tiff[ifd0+2+12:], ifd1)

	order.PutUint16(tiff[ifd1:], 1)
	e = ifd1 + 2
	order.PutUint16(tiff[e:], 0x0112)
	order.PutUint16(tiff[e+2:], 3)
	order.PutUint32(tiff[e+4:], 1)
	order.PutUint16(tiff[e+8:], ifd1Orient)
	order.PutUint32(tiff[ifd1+2+12:], 0)
	return tiff
}

func TestIFD1Orientation(t *testing.T) {
	if got := ifd1Orientation(buildTIFFWithIFD1(6, 8)); got != 8 {
		t.Fatalf("IFD1 orientation = %d, want 8", got)
	}
	if got := ifd1Orientation(buildTIFFWithIFD1(6, 1)); got != 1 {
		t.Fatalf("IFD1 无标签 = %d, want 1", got)
	}
	if got := ifd1Orientation(nil); got != 1 {
		t.Fatalf("空数据 = %d, want 1", got)
	}
}

func TestTiffStoredSize(t *testing.T) {
	order := binary.LittleEndian
	tiff := make([]byte, 8+2+24+4)
	copy(tiff[0:2], []byte{'I', 'I'})
	order.PutUint16(tiff[2:4], 0x002A)
	order.PutUint32(tiff[4:8], 8)
	order.PutUint16(tiff[8:], 2)
	e := 10
	order.PutUint16(tiff[e:], 0x0100) // ImageWidth
	order.PutUint16(tiff[e+2:], 4)
	order.PutUint32(tiff[e+4:], 1)
	order.PutUint32(tiff[e+8:], 6000)
	e += 12
	order.PutUint16(tiff[e:], 0x0101) // ImageLength
	order.PutUint16(tiff[e+2:], 4)
	order.PutUint32(tiff[e+4:], 1)
	order.PutUint32(tiff[e+8:], 4000)

	w, h, ok := tiffStoredSize(tiff)
	if !ok || w != 6000 || h != 4000 {
		t.Fatalf("tiff size = %dx%d ok=%v, want 6000x4000", w, h, ok)
	}
	if _, _, ok := tiffStoredSize([]byte("nope")); ok {
		t.Fatal("非 TIFF 不应解析出尺寸")
	}
}

// 完整链路：主图 orient=6（摆正后是竖图）+ 传感器方向的内嵌图，
// 判定必须给出 6，缩略图才和大图一样是竖的。
func TestThumbGridMatchesMainOrientation(t *testing.T) {
	main := jpegHead(t, 400, 300, 6)
	embed, img := plainJPEG(t, 160, 120) // 传感器方向：4:3

	orient, ok := embeddedThumbOrientation(embed, img, main, 6)
	if !ok || orient != 6 {
		t.Fatalf("判定 = %d ok=%v, want 6", orient, ok)
	}
	out := scaleThumb(img, 120, orient)
	if out.Bounds().Dx() >= out.Bounds().Dy() {
		t.Fatalf("网格缩略图应是竖图，got %v", out.Bounds())
	}
}
