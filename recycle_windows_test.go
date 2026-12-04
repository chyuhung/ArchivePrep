//go:build windows

package main

import (
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// recycleBinPaths 读出回收站里记录的原始路径（只解析 Win10/11 的 $I 版本 2 格式）。
// 用它来确认文件是真的进了回收站，而不是被悄悄永久删除。
func recycleBinPaths(t *testing.T) map[string]bool {
	t.Helper()
	out := map[string]bool{}
	collect := func(root string) {
		bin := filepath.Join(root, "$Recycle.Bin")
		sids, err := os.ReadDir(bin)
		if err != nil {
			return
		}
		for _, sid := range sids {
			if !sid.IsDir() {
				continue
			}
			dir := filepath.Join(bin, sid.Name())
			entries, err := os.ReadDir(dir)
			if err != nil {
				continue
			}
			for _, e := range entries {
				if !strings.HasPrefix(e.Name(), "$I") {
					continue
				}
				data, err := os.ReadFile(filepath.Join(dir, e.Name()))
				if err != nil || len(data) < 28 {
					continue
				}
				if binary.LittleEndian.Uint64(data[0:8]) != 2 {
					continue
				}
				n := int(binary.LittleEndian.Uint32(data[24:28]))
				if n <= 0 || 28+2*n > len(data) {
					continue
				}
				raw := make([]uint16, n)
				for i := 0; i < n; i++ {
					raw[i] = binary.LittleEndian.Uint16(data[28+2*i:])
				}
				p := syscall.UTF16ToString(raw)
				out[strings.ToLower(p)] = true
			}
		}
	}
	collect("C:\\")
	if sys := os.Getenv("SystemDrive"); sys != "" && !strings.EqualFold(filepath.Clean(sys)+"\\", "C:\\") {
		collect(filepath.Clean(sys) + "\\")
	}
	return out
}

func TestRecycleFilesGoesToRecycleBin(t *testing.T) {
	dir := t.TempDir()
	tag := fmt.Sprintf("%d", time.Now().UnixNano())
	var paths []string
	for i := 0; i < 3; i++ {
		p := filepath.Join(dir, fmt.Sprintf("archiveprep-recycle-%d-%s.jpg", i, tag))
		if err := os.WriteFile(p, []byte("duplicate-bytes"), 0644); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, p)
	}
	// 重复传入（大小写不同）只能处理一次。
	done := recycleFiles(append(paths, strings.ToUpper(paths[0])))
	if len(done) != len(paths) {
		t.Fatalf("应移走 %d 个，实际 %d 个：%v", len(paths), len(done), done)
	}
	for _, p := range paths {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("文件仍在磁盘上：%s", p)
		}
	}

	recycled := recycleBinPaths(t)
	for _, p := range paths {
		if !recycled[strings.ToLower(p)] {
			t.Fatalf("回收站里找不到 %s（可能被永久删除）", p)
		}
	}
}

func TestRecycleViaFileOperationPreferred(t *testing.T) {
	// 主路径必须真能走通：否则全靠 SHFileOperation 兜底，配额不足时会被永久删除。
	dir := t.TempDir()
	p := filepath.Join(dir, fmt.Sprintf("archiveprep-ifileop-%d.jpg", time.Now().UnixNano()))
	if err := os.WriteFile(p, []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	moved := map[string]bool{}
	if !recycleViaFileOperation([]string{p}, moved) {
		t.Fatal("IFileOperation 不可用，删除会退化成 SHFileOperation")
	}
	if !moved[p] {
		t.Fatalf("IFileOperation 执行后文件仍在：%s", p)
	}
}

func TestRecycleFilesSkipsMissing(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "not-there.jpg")
	done := recycleFiles([]string{missing, ""})
	if len(done) != 1 || done[0] != missing {
		t.Fatalf("不存在的文件应视为已处理，实际 %v", done)
	}
}
