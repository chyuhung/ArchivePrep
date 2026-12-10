package main

import (
	"image"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/disintegration/imaging"
)

// 磁盘缓存是“第二次看同一张图秒开”的前提，键必须同时区分尺寸与源文件版本。
func TestThumbDiskCacheRoundTrip(t *testing.T) {
	t.Setenv("ARCHIVEPREP_STATE_DIR", t.TempDir())
	src := makeBenchJPEG(t, 400, 300)

	saveThumbDisk(src, 120, []byte("fake-jpeg-bytes"))
	url, ok := loadThumbDisk(src, 120)
	if !ok || !strings.HasPrefix(url, "data:image/jpeg;base64,") {
		t.Fatalf("磁盘缓存未命中: ok=%v url=%q", ok, url)
	}
	// 不同目标尺寸必须分开存：120px 的图拿去当 1600px 大图会糊成一片。
	if _, ok := loadThumbDisk(src, 1600); ok {
		t.Fatal("不同尺寸不应共用同一份缓存")
	}
	// 源文件被改写（mtime 变了）后旧缓存必须失效，否则界面会显示旧照片。
	future := time.Now().Add(time.Hour)
	if err := os.Chtimes(src, future, future); err != nil {
		t.Fatal(err)
	}
	if _, ok := loadThumbDisk(src, 120); ok {
		t.Fatal("源文件变化后缓存应失效")
	}
}

// 解不开的文件只该试一次：之前每次前端轮询都会重新解码，失败文件反而最耗 CPU。
func TestThumbUndecodableNotRetried(t *testing.T) {
	t.Setenv("ARCHIVEPREP_STATE_DIR", t.TempDir())
	bad := filepath.Join(t.TempDir(), "bad.jpg")
	if err := os.WriteFile(bad, []byte("not a jpeg at all"), 0644); err != nil {
		t.Fatal(err)
	}
	tc := NewThumbCache(120, 10)
	tc.Request(bad)

	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		tc.mu.Lock()
		_, cached := tc.cache[bad]
		pending := tc.pending[bad]
		tc.mu.Unlock()
		if cached && !pending {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if got := tc.Get(bad); got != "" {
		t.Fatalf("坏文件不应产出缩略图，got %d bytes", len(got))
	}
	tc.Request(bad)
	tc.mu.Lock()
	pending := tc.pending[bad]
	tc.mu.Unlock()
	if pending {
		t.Fatal("无法解码的结果必须记住，不能每次轮询都重新解码")
	}
}

// 大图预览改为“先缩后转”，结果尺寸必须与“先转后缩”一致：
// 90°/180° 旋转与镜像都能和等比缩放交换，顺序换了不该丢信息。
func TestHQScaleOrientSize(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 3000, 2000))
	for _, orient := range []int{1, 3, 6, 8} {
		got := hqScaleThumb(img, 1600, orient)
		want := orientRGBA(imaging.Fit(img, 1600, 1600, imaging.Lanczos), orient)
		if got.Bounds() != want.Bounds() {
			t.Errorf("orient=%d 尺寸 = %v, want %v", orient, got.Bounds(), want.Bounds())
		}
		if maxDim(got) > 1600 {
			t.Errorf("orient=%d 边长 %d 超过上限 1600", orient, maxDim(got))
		}
	}
	// 竖拍照片（orient=6）必须转成竖图。
	got := hqScaleThumb(img, 1600, 6)
	if got.Bounds().Dy() <= got.Bounds().Dx() {
		t.Fatalf("orient=6 应输出竖图，got %v", got.Bounds())
	}
}
