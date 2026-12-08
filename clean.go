package main

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// removeEmptyDirs 自底向上删除 root 下的空文件夹（root 本身保留）。
// 整理是“把照片搬到归档目录”，搬完后源目录里常剩一层层空壳；
// 默认不开启，用户勾选后才动手，且只删真正的空目录（有任何一个文件/子目录就跳过）。
func removeEmptyDirs(root string) int {
	root = filepath.Clean(root)
	var dirs []string
	_ = filepath.Walk(root, func(p string, fi os.FileInfo, err error) error {
		if err != nil || fi == nil {
			return nil
		}
		if !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 {
			return nil
		}
		if strings.EqualFold(filepath.Clean(p), root) {
			return nil
		}
		dirs = append(dirs, p)
		return nil
	})
	// 深的先删：父目录只有在子目录被删后才可能变空。
	sort.Slice(dirs, func(i, j int) bool {
		return strings.Count(dirs[i], string(filepath.Separator)) >
			strings.Count(dirs[j], string(filepath.Separator))
	})
	removed := 0
	for _, d := range dirs {
		entries, err := os.ReadDir(d)
		if err != nil || len(entries) > 0 {
			continue
		}
		if err := os.Remove(d); err == nil {
			removed++
		}
	}
	return removed
}
