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
//
// 内容相同的文件体积必然相同，所以先按体积分组：只有体积撞车的文件才需要真正
// 读盘算哈希。照片库里绝大多数文件体积唯一，这一步能省掉绝大部分 I/O ——
// 扫描上万张照片时，原来要把整个库读一遍（几分钟），现在通常只剩几十次读取。
// 体积未知（<=0）的文件无法参与这个预筛，仍按原样计算。
func ComputeHashes(items []PhotoItem, progress func(done, total int)) int {
	for i := range items {
		items[i].SHA256 = ""
		items[i].IsDuplicate = false
		items[i].DupGroup = 0
	}

	bySize := make(map[int64][]int, len(items))
	var candidates []int
	for i := range items {
		if items[i].Size <= 0 {
			candidates = append(candidates, i) // 体积未知：直接作为候选
			continue
		}
		bySize[items[i].Size] = append(bySize[items[i].Size], i)
	}
	for _, idxs := range bySize {
		if len(idxs) > 1 {
			candidates = append(candidates, idxs...)
		}
	}
	sort.Ints(candidates) // 保持扫描顺序，保证“第一张保留”稳定

	for n, i := range candidates {
		if h, err := sha256Of(items[i].Path); err == nil {
			items[i].SHA256 = h
		}
		if progress != nil {
			progress(n+1, len(candidates))
		}
	}

	groups := make(map[string][]int, len(candidates))
	for _, i := range candidates {
		if items[i].SHA256 != "" {
			groups[items[i].SHA256] = append(groups[items[i].SHA256], i)
		}
	}

	// 组号按扫描顺序分配，保证同一批照片每次扫描得到的组号一致。
	groupID := 0
	assigned := make(map[string]int, len(groups))
	for _, i := range candidates {
		h := items[i].SHA256
		if h == "" || len(groups[h]) < 2 {
			continue
		}
		if _, ok := assigned[h]; !ok {
			groupID++
			assigned[h] = groupID
		}
		items[i].DupGroup = assigned[h]
		if i != groups[h][0] {
			items[i].IsDuplicate = true
		}
	}
	return groupID
}

// GroupDuplicates 把重复照片按组聚合（整组返回，含保留原件），供界面展示。
// 组内按路径排序用于稳定展示；"保留第一张"由 ComputeHashes 已写入 IsDuplicate 标志，
// 调用方应依据该标志判断删除对象，而非依赖返回顺序。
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
