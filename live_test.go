package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// 实况配对：只认同名视频，且必须真的存在、非空。
func TestFindLiveCompanion(t *testing.T) {
	dir := t.TempDir()
	photo := filepath.Join(dir, "IMG_0001.HEIC")
	if err := os.WriteFile(photo, []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	if got := findLiveCompanion(photo); got != "" {
		t.Fatalf("没有配对视频时应返回空串，实际 %q", got)
	}
	mv := filepath.Join(dir, "IMG_0001.MOV")
	if err := os.WriteFile(mv, []byte("video"), 0644); err != nil {
		t.Fatal(err)
	}
	if got := findLiveCompanion(photo); !strings.EqualFold(filepath.Base(got), "IMG_0001.MOV") {
		t.Fatalf("应配对到 IMG_0001.MOV，实际 %q", got)
	}
	// 空文件不算实况（截断的导出很常见），避免灯箱点了播不出东西。
	if err := os.WriteFile(mv, nil, 0644); err != nil {
		t.Fatal(err)
	}
	if got := findLiveCompanion(photo); got != "" {
		t.Fatalf("空视频不应配对，实际 %q", got)
	}
}

// 缓存键必须随源文件大小/修改时间变化，否则换了一段实况仍会播旧画面。
func TestLiveCacheNameInvalidates(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a.mov")
	if err := os.WriteFile(p, []byte("v1"), 0644); err != nil {
		t.Fatal(err)
	}
	fi1, _ := os.Stat(p)
	k1 := liveCacheName(p, fi1)

	if err := os.WriteFile(p, []byte("v2-longer"), 0644); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(p, later, later); err != nil {
		t.Fatal(err)
	}
	fi2, _ := os.Stat(p)
	if k2 := liveCacheName(p, fi2); k1 == k2 {
		t.Fatal("源文件变化后缓存键必须改变")
	}
	if !strings.HasSuffix(k1, ".mp4") {
		t.Fatalf("缓存文件应是 mp4，实际 %s", k1)
	}
}

// 已经是 mp4 的实况：不需要 ffmpeg，也不该碰转码，直接给出 data URL。
// 用 data URL 而不是 file://：界面 HTML 由 SetHtml 注入，Chromium 会拦掉 file:// 子资源。
func TestLiveVideoDataURLFromMP4(t *testing.T) {
	t.Setenv("ARCHIVEPREP_STATE_DIR", t.TempDir())
	dir := t.TempDir()
	photo := filepath.Join(dir, "p.jpg")
	if err := os.WriteFile(photo, []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	mp4 := []byte{0, 0, 0, 24, 'f', 't', 'y', 'p'}
	if err := os.WriteFile(filepath.Join(dir, "p.mp4"), mp4, 0644); err != nil {
		t.Fatal(err)
	}
	url, note, err := liveVideoFor(photo, Tools{})
	if err != nil {
		t.Fatalf("mp4 实况不该报错: %v", err)
	}
	if !strings.HasPrefix(url, "data:video/mp4;base64,") {
		t.Fatalf("应返回 data URL，实际前 32 字节: %s", url[:min(len(url), 32)])
	}
	if note != "" {
		t.Fatalf("无需转码时不该有说明，实际 %q", note)
	}
}

// 没有配对视频时要给出能看懂的提示，而不是让前端拿到空串。
func TestLiveVideoForNoCompanion(t *testing.T) {
	dir := t.TempDir()
	photo := filepath.Join(dir, "x.jpg")
	if err := os.WriteFile(photo, []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := liveVideoFor(photo, Tools{}); err == nil {
		t.Fatal("没有实况视频时应返回错误")
	}
	// 有 mov 但没有 ffmpeg：提示里必须点明需要 ffmpeg。
	if err := os.WriteFile(filepath.Join(dir, "x.mov"), []byte("v"), 0644); err != nil {
		t.Fatal(err)
	}
	_, _, err := liveVideoFor(photo, Tools{})
	if err == nil || !strings.Contains(err.Error(), "ffmpeg") {
		t.Fatalf("缺 ffmpeg 时应提示装 ffmpeg，实际 %v", err)
	}
}
