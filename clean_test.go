package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRemoveEmptyDirsKeepsNonEmpty(t *testing.T) {
	root := t.TempDir()
	// 两个空壳 + 一个含文件的目录
	for _, d := range []string{"a/b/c", "a/e", "keep/sub"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "keep", "sub", "x.jpg"), []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	// 根目录下的散文件不能被误删，也不该阻止上级目录保留
	if err := os.WriteFile(filepath.Join(root, "top.jpg"), []byte("t"), 0644); err != nil {
		t.Fatal(err)
	}

	n := removeEmptyDirs(root)
	if n < 3 {
		t.Fatalf("应至少删除 a/b/c、a/b、a/e（实际 %d）", n)
	}
	if _, err := os.Stat(filepath.Join(root, "a")); err == nil {
		t.Fatal("a 变空后也应被删除")
	}
	if _, err := os.Stat(filepath.Join(root, "keep", "sub", "x.jpg")); err != nil {
		t.Fatal("含文件的目录被误删")
	}
	if _, err := os.Stat(filepath.Join(root, "top.jpg")); err != nil {
		t.Fatal("根目录文件被误删")
	}
	if _, err := os.Stat(root); err != nil {
		t.Fatal("根目录本身不能被删除")
	}
}

func TestRemoveEmptyDirsNoopOnMissingRoot(t *testing.T) {
	if n := removeEmptyDirs(filepath.Join(t.TempDir(), "nope")); n != 0 {
		t.Fatalf("不存在的根目录应返回 0，实际 %d", n)
	}
}
