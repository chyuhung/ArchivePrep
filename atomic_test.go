package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 输出先写 .ap-tmp 再改名：成功后不能留下临时文件。
func TestEncodeImageLeavesNoTempFile(t *testing.T) {
	src := filepath.Join(t.TempDir(), "a.jpg")
	writeTestImage(t, src)
	dst := filepath.Join(t.TempDir(), "out", "a.jpg")

	cfg := Config{Ratio: 1, Quality: 80, Workers: 1}
	if err := encodeImage(src, dst, cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dst); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(partialPath(dst)); !os.IsNotExist(err) {
		t.Fatal("临时文件没有清理")
	}
}

// 失败时旧输出必须原封不动：原子写在“覆盖”模式下才有意义。
func TestEncodeImageFailurePreservesExistingOutput(t *testing.T) {
	src := filepath.Join(t.TempDir(), "broken.jpg")
	if err := os.WriteFile(src, []byte("not-an-image"), 0644); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "out.jpg")
	if err := os.WriteFile(dst, []byte("old-good-file"), 0644); err != nil {
		t.Fatal(err)
	}
	cfg := Config{Ratio: 1, Quality: 80, Workers: 1}
	if err := encodeImage(src, dst, cfg); err == nil {
		t.Fatal("损坏的源文件应返回错误")
	}
	if b, _ := os.ReadFile(dst); string(b) != "old-good-file" {
		t.Fatal("失败时旧输出被改写")
	}
	if _, err := os.Stat(partialPath(dst)); !os.IsNotExist(err) {
		t.Fatal("失败后临时文件没有清理")
	}
}

// ffmpeg 靠扩展名选容器：临时文件必须保留原扩展名。
func TestPartialMediaPathKeepsExtension(t *testing.T) {
	for _, dst := range []string{
		`D:\out\clip.mp4`,
		`D:\out\broll.avi`,
		`D:\out\clip.final.mkv`,
	} {
		tmp := partialMediaPath(dst)
		if filepath.Ext(tmp) != filepath.Ext(dst) {
			t.Fatalf("%s 的临时文件扩展名 = %q", dst, filepath.Ext(tmp))
		}
		if filepath.Dir(tmp) != filepath.Dir(dst) {
			t.Fatalf("临时文件应与目标同目录：%q", tmp)
		}
		if !strings.HasPrefix(filepath.Base(tmp), ".") {
			t.Fatalf("临时文件应以点开头：%q", tmp)
		}
	}
}
