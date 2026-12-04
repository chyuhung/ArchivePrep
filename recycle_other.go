//go:build !windows

package main

import (
	"os"
	"path/filepath"
	"strings"
)

// recycleFiles 在非 Windows 上没有回收站可用，退回直接删除。
// 本项目只发布 Windows 版本，这里仅保证交叉编译与测试能通过。
func recycleFiles(paths []string) []string {
	out := make([]string, 0, len(paths))
	seen := make(map[string]bool, len(paths))
	for _, p := range paths {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		abs := p
		if a, err := filepath.Abs(p); err == nil {
			abs = a
		}
		// 大小写不敏感，和 Windows 侧保持一致的去重口径。
		key := strings.ToLower(abs)
		if seen[key] {
			continue
		}
		seen[key] = true
		if err := os.Remove(abs); err == nil || os.IsNotExist(err) {
			out = append(out, p)
		}
	}
	return out
}
