package main

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"math/rand"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// makeBenchJPEG 生成一张 width×height 的噪声 JPEG，用来量化缩略图/预览管线耗时。
// 噪声是有意的：纯色图会被 JPEG 压到极小，解码快得不像真实照片。
func makeBenchJPEG(tb testing.TB, width, height int) string {
	tb.Helper()
	dir := tb.TempDir()
	p := filepath.Join(dir, "bench.jpg")
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, noiseImage(width, height), &jpeg.Options{Quality: 85}); err != nil {
		tb.Fatal(err)
	}
	if err := os.WriteFile(p, buf.Bytes(), 0644); err != nil {
		tb.Fatal(err)
	}
	return p
}

func noiseImage(width, height int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	r := rand.New(rand.NewSource(1))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			img.SetRGBA(x, y, color.RGBA{uint8(r.Intn(256)), uint8(x % 256), uint8(y % 256), 255})
		}
	}
	return img
}

// jpegWithEmbeddedThumb 把一张 160×120 缩略图按 EXIF IFD1 的方式塞进 APP1 段，
// 复刻相机/手机直出 JPEG 的结构（真实照片里都有这张小图）。
func jpegWithEmbeddedThumb(tb testing.TB, main image.Image) []byte {
	tb.Helper()
	var body bytes.Buffer
	if err := jpeg.Encode(&body, main, &jpeg.Options{Quality: 85}); err != nil {
		tb.Fatal(err)
	}
	var thumb bytes.Buffer
	thumbImg := image.NewRGBA(image.Rect(0, 0, 160, 120))
	for y := 0; y < 120; y++ {
		for x := 0; x < 160; x++ {
			thumbImg.SetRGBA(x, y, color.RGBA{uint8(x * 2 % 256), uint8(y * 2 % 256), 128, 255})
		}
	}
	if err := jpeg.Encode(&thumb, thumbImg, &jpeg.Options{Quality: 80}); err != nil {
		tb.Fatal(err)
	}
	tiff := buildTIFFWithPreview(thumb.Bytes())
	payload := append([]byte("Exif\x00\x00"), tiff...)
	segLen := len(payload) + 2
	app1 := []byte{0xFF, 0xE1, byte(segLen >> 8), byte(segLen)}
	app1 = append(app1, payload...)

	out := []byte{0xFF, 0xD8}
	out = append(out, app1...)
	out = append(out, body.Bytes()[2:]...) // 去掉原图自己的 SOI
	return out
}

// freshFile 用硬链接给每次迭代造一个“新文件”：路径变了缓存键就变，
// 等价于用户第一次滚到这张照片，但不必复制十几 MB 数据。
func freshFile(tb testing.TB, src string, n int) string {
	tb.Helper()
	dst := filepath.Join(tb.TempDir(), fmt.Sprintf("c%d.jpg", n))
	_ = os.Remove(dst)
	if err := os.Link(src, dst); err != nil {
		b, err := os.ReadFile(src)
		if err != nil {
			tb.Fatal(err)
		}
		if err := os.WriteFile(dst, b, 0644); err != nil {
			tb.Fatal(err)
		}
	}
	return dst
}

// thumbAll 走一遍完整链路（Request → 等 worker 出图），返回结果。
// 必须真的等：忙等 10 万次只要几毫秒，会在解码完成前就返回，测出来的数字全是假的。
func thumbAll(tc *ThumbCache, path string) string {
	tc.Request(path)
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if url := tc.Get(path); url != "" {
			return url
		}
		time.Sleep(time.Millisecond)
	}
	return ""
}

func BenchmarkGridThumbEmbedded(b *testing.B) {
	// 有 EXIF 缩略图的照片（相机/手机直出）：网格图应当只解那张小图。
	src := filepath.Join(b.TempDir(), "src.jpg")
	if err := os.WriteFile(src, jpegWithEmbeddedThumb(b, noiseImage(6000, 4000)), 0644); err != nil {
		b.Fatal(err)
	}
	b.Setenv("ARCHIVEPREP_STATE_DIR", b.TempDir())
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tc := NewThumbCache(120, thumbCacheEntries)
		thumbAll(tc, freshFile(b, src, i))
	}
}

func BenchmarkGridThumbFullDecode(b *testing.B) {
	// 没有内嵌缩略图的照片（截图导出等）：只能整图解码，作为对照。
	src := makeBenchJPEG(b, 6000, 4000)
	b.Setenv("ARCHIVEPREP_STATE_DIR", b.TempDir())
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tc := NewThumbCache(120, thumbCacheEntries)
		thumbAll(tc, freshFile(b, src, i))
	}
}

func BenchmarkPreviewCold1600(b *testing.B) {
	src := makeBenchJPEG(b, 6000, 4000)
	b.Setenv("ARCHIVEPREP_STATE_DIR", b.TempDir())
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tc := NewThumbCache(1600, previewCacheEntries)
		thumbAll(tc, freshFile(b, src, i))
	}
}

func BenchmarkPreviewDiskHit(b *testing.B) {
	src := makeBenchJPEG(b, 6000, 4000)
	b.Setenv("ARCHIVEPREP_STATE_DIR", b.TempDir())
	// 先跑一次把图写进磁盘缓存，再测“第二次打开”的耗时。
	// 必须等文件真的落盘：缓存写入发生在出图之后，抢跑会量到“没命中”的冷启动。
	thumbAll(NewThumbCache(1600, previewCacheEntries), src)
	for i := 0; i < 500; i++ {
		if _, ok := loadThumbDisk(src, 1600); ok {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tc := NewThumbCache(1600, previewCacheEntries)
		thumbAll(tc, src)
	}
}

// 内嵌缩略图必须能真的被解析出来：这是网格图“秒出”的前提。
func TestEmbeddedThumbJPEG(t *testing.T) {
	src := filepath.Join(t.TempDir(), "with-thumb.jpg")
	if err := os.WriteFile(src, jpegWithEmbeddedThumb(t, noiseImage(800, 600)), 0644); err != nil {
		t.Fatal(err)
	}
	b, ok := embeddedThumbJPEG(src)
	if !ok || len(b) == 0 {
		t.Fatal("未找到 EXIF 内嵌缩略图")
	}
	img, err := decodeJPEGBytes(b)
	if err != nil {
		t.Fatalf("内嵌缩略图无法解码: %v", err)
	}
	if got := maxDim(img); got > 640 {
		t.Fatalf("内嵌缩略图边长 %d，明显取错了图", got)
	}
}

// 无内嵌缩略图的文件要老实返回 false，不能把整张图当缩略图。
func TestEmbeddedThumbJPEGAbsent(t *testing.T) {
	src := makeBenchJPEG(t, 800, 600)
	if _, ok := embeddedThumbJPEG(src); ok {
		t.Fatal("没有 EXIF 的文件不应报告内嵌缩略图")
	}
}
