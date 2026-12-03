package main

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func TestExifOrientationFromTIFF(t *testing.T) {
	cases := []struct {
		name   string
		orient uint16
		want   int
	}{
		{"rotate90", 6, 6},
		{"normal", 1, 1},
		{"illegal-zero", 0, 1},
		{"illegal-nine", 9, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			seg := buildExifAPP1(c.orient)
			if got := exifOrientationFromTIFF(seg[10:]); got != c.want {
				t.Fatalf("orientation = %d, want %d", got, c.want)
			}
		})
	}
	if got := exifOrientationFromTIFF(nil); got != 1 {
		t.Fatalf("nil tiff orientation = %d, want 1", got)
	}
	if got := exifOrientationFromTIFF([]byte("not a tiff")); got != 1 {
		t.Fatalf("garbage orientation = %d, want 1", got)
	}
}

// markerImage 生成 4x2 的图，只在源像素 (0,0) 放红点，其余为白。
func markerImage() *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, 4, 2))
	for y := 0; y < 2; y++ {
		for x := 0; x < 4; x++ {
			img.Set(x, y, color.RGBA{255, 255, 255, 255})
		}
	}
	img.Set(0, 0, color.RGBA{255, 0, 0, 255})
	return img
}

func findRed(img *image.RGBA) (int, int, bool) {
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if r, g, bl, _ := img.At(x, y).RGBA(); r > 0xF000 && g < 0x0F00 && bl < 0x0F00 {
				return x, y, true
			}
		}
	}
	return 0, 0, false
}

// TestScaleThumbOrientation 校验 8 种 EXIF 方向都有正确的落点与宽高。
// 源图 4x2，红点在 (0,0)；以下是“摆正后”红点应出现的位置。
func TestScaleThumbOrientation(t *testing.T) {
	cases := []struct {
		orient int
		w, h   int // 摆正后的尺寸
		x, y   int // 红点位置
	}{
		{1, 4, 2, 0, 0},
		{2, 4, 2, 3, 0},
		{3, 4, 2, 3, 1},
		{4, 4, 2, 0, 1},
		{5, 2, 4, 0, 0},
		{6, 2, 4, 1, 0}, // 顺时针 90°：原左上角跑到右上角
		{7, 2, 4, 1, 3},
		{8, 2, 4, 0, 3},
	}
	for _, c := range cases {
		out := scaleThumb(markerImage(), 100, c.orient)
		if b := out.Bounds(); b.Dx() != c.w || b.Dy() != c.h {
			t.Fatalf("orient %d: size = %dx%d, want %dx%d", c.orient, b.Dx(), b.Dy(), c.w, c.h)
		}
		x, y, ok := findRed(out)
		if !ok {
			t.Fatalf("orient %d: 红点丢失", c.orient)
		}
		if x != c.x || y != c.y {
			t.Fatalf("orient %d: 红点在 (%d,%d), want (%d,%d)", c.orient, x, y, c.x, c.y)
		}
	}
}

// TestScaleThumbOrientationSize 旋转 90° 且在缩放分支时，宽高同样要交换。
func TestScaleThumbOrientationSize(t *testing.T) {
	out := scaleThumb(markerImage(), 2, 6)
	if b := out.Bounds(); b.Dx() != 1 || b.Dy() != 2 {
		t.Fatalf("size = %dx%d, want 1x2", b.Dx(), b.Dy())
	}
	out = scaleThumb(markerImage(), 2, 1)
	if b := out.Bounds(); b.Dx() != 2 || b.Dy() != 1 {
		t.Fatalf("size = %dx%d, want 2x1", b.Dx(), b.Dy())
	}
}

// TestFileOrientation 用真实文件验证方向读取：带 EXIF 的 JPEG 取标签值，
// 无 EXIF 的 PNG 恒为 1，且不能因为图注/其它 APP1 段误判。
func TestFileOrientation(t *testing.T) {
	dir := t.TempDir()

	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, markerImage(), &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	plain := filepath.Join(dir, "plain.jpg")
	if err := os.WriteFile(plain, buf.Bytes(), 0644); err != nil {
		t.Fatal(err)
	}
	if got := fileOrientation(plain); got != 1 {
		t.Fatalf("无 EXIF 的 JPEG orientation = %d, want 1", got)
	}

	for _, want := range []uint16{3, 6, 8} {
		p := filepath.Join(dir, "exif.jpg")
		if err := os.WriteFile(p, injectJPEGExif(buf.Bytes(), buildExifAPP1(want)), 0644); err != nil {
			t.Fatal(err)
		}
		if got := fileOrientation(p); got != int(want) {
			t.Fatalf("EXIF orientation = %d, want %d", got, want)
		}
	}

	// XMP 之类的非 EXIF APP1 段不应被当成 EXIF 解析。
	xmp := []byte{0xFF, 0xE1, 0, 0}
	payload := append([]byte("http://ns.adobe.com/xap/1.0/\x00"), "<x/>"...)
	binary.BigEndian.PutUint16(xmp[2:4], uint16(len(payload)+2))
	xmpJpeg := append(append([]byte{0xFF, 0xD8}, xmp...), buf.Bytes()[2:]...)
	px := filepath.Join(dir, "xmp.jpg")
	if err := os.WriteFile(px, xmpJpeg, 0644); err != nil {
		t.Fatal(err)
	}
	if got := fileOrientation(px); got != 1 {
		t.Fatalf("仅 XMP 的 JPEG orientation = %d, want 1", got)
	}

	pngPath := filepath.Join(dir, "plain.png")
	f, err := os.Create(pngPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, markerImage()); err != nil {
		t.Fatal(err)
	}
	f.Close()
	if got := fileOrientation(pngPath); got != 1 {
		t.Fatalf("PNG orientation = %d, want 1", got)
	}
	if got := fileOrientation(filepath.Join(dir, "missing.jpg")); got != 1 {
		t.Fatalf("缺失文件 orientation = %d, want 1", got)
	}
}

// findRedImg 与 findRed 相同，但接受任意 image.Image（高质量路径返回 NRGBA）。
func findRedImg(img image.Image) (int, int, bool) {
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, _ := img.At(x, y).RGBA()
			if r > 0xF000 && g < 0x0F00 && bl < 0x0F00 {
				return x, y, true
			}
		}
	}
	return 0, 0, false
}

// 大图预览同样要按 EXIF 摆正，并且不能把小图放大（放大只会更糊）。
func TestHQScaleThumb(t *testing.T) {
	out := hqScaleThumb(markerImage(), 100, 6)
	if b := out.Bounds(); b.Dx() != 2 || b.Dy() != 4 {
		t.Fatalf("orient 6 尺寸 = %dx%d, want 2x4", b.Dx(), b.Dy())
	}
	if x, y, ok := findRedImg(out); !ok || x != 1 || y != 0 {
		t.Fatalf("orient 6 红点 = (%d,%d,%v), want (1,0)", x, y, ok)
	}

	// 小于上限：原样返回，不放大
	out = hqScaleThumb(markerImage(), 100, 1)
	if b := out.Bounds(); b.Dx() != 4 || b.Dy() != 2 {
		t.Fatalf("小图尺寸 = %dx%d, want 4x2", b.Dx(), b.Dy())
	}

	// 等比缩到上限内
	big := image.NewRGBA(image.Rect(0, 0, 400, 200))
	out = hqScaleThumb(big, 100, 1)
	if b := out.Bounds(); b.Dx() != 100 || b.Dy() != 50 {
		t.Fatalf("缩放尺寸 = %dx%d, want 100x50", b.Dx(), b.Dy())
	}
}
