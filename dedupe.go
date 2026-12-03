package main

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"sort"
)

// ComputeHashes 给每张照片算 SHA-256 并标记重复项，返回重复组数。
// 同一哈希组内第一张（扫描顺序）为保留原件，其余标记为重复。
func ComputeHashes(items []PhotoItem, progress func(done, total int)) int {
	total := len(items)
	for i := range items {
		hash, err := sha256Of(items[i].Path)
		if err != nil {
			hash = ""
		}
		items[i].SHA256 = hash
		if progress != nil {
			progress(i+1, total)
		}
	}

	groups := map[string][]int{}
	for i, it := range items {
		if it.SHA256 != "" {
			groups[it.SHA256] = append(groups[it.SHA256], i)
		}
	}
	groupID := 0
	for _, idxs := range groups {
		if len(idxs) > 1 {
			groupID++
			// 保留项也要带组号：前端按 DupGroup 分组删除时才能知道
			// “每组第一张”是哪张，避免残留一张重复文件。
			for _, idx := range idxs {
				items[idx].DupGroup = groupID
			}
			for _, idx := range idxs[1:] {
				items[idx].IsDuplicate = true
			}
		}
	}
	return groupID
}

// GroupDuplicates 把重复照片按组聚合（整组返回，含保留原件），供界面展示。
func GroupDuplicates(items []PhotoItem) [][]PhotoItem {
	groups := map[string][]PhotoItem{}
	for _, it := range items {
		if it.SHA256 != "" {
			groups[it.SHA256] = append(groups[it.SHA256], it)
		}
	}
	out := [][]PhotoItem{}
	for _, members := range groups {
		if len(members) > 1 {
			sort.Slice(members, func(a, b int) bool { return members[a].Path < members[b].Path })
			out = append(out, members)
		}
	}
	return out
}

func sha256Of(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
