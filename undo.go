package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// 整理是“位置变更”，比压缩更容易让人后悔：移动后源目录里就没了。
// 每次整理都写一份撤销日志，把“从哪来、到哪去、多大”记下来，
// 用户可以在同一份归档目录上撤销上一次整理。
//
// 日志放在归档目录的 .archiveprep/ 下，跟着这棵归档树走：
// 换一台机器、改一次 exe 位置都不影响回退；目录被整体删除时日志也一并消失，
// 不会留下指向不存在文件的悬空记录。

const undoDirName = ".archiveprep"

// undoKeep 每个归档目录最多保留多少份日志；更早的自动清理，避免越积越多。
const undoKeep = 20

type undoEntry struct {
	From string `json:"from"`
	To   string `json:"to"`
	Size int64  `json:"size,omitempty"`
}

type undoJournal struct {
	Version int         `json:"version"`
	Created string      `json:"created"`
	Dest    string      `json:"dest"`
	Copy    bool        `json:"copy"`
	Report  string      `json:"report,omitempty"`
	Entries []undoEntry `json:"entries"`
}

func undoDir(dest string) string { return filepath.Join(dest, undoDirName) }

// writeUndoJournal 在归档目录里写一份撤销日志（先写 .tmp 再改名，断电不会留半份）。
func writeUndoJournal(dest string, results []MoveResult, copyMode bool, reportPath string) (string, error) {
	if len(results) == 0 {
		return "", nil
	}
	dir := undoDir(dest)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", err
	}
	j := undoJournal{
		Version: 1,
		Created: time.Now().Format(time.RFC3339),
		Dest:    dest,
		Copy:    copyMode,
		Report:  reportPath,
		Entries: make([]undoEntry, 0, len(results)),
	}
	for _, r := range results {
		j.Entries = append(j.Entries, undoEntry{From: r.Item.Path, To: r.Target, Size: r.Item.Size})
	}
	b, err := json.MarshalIndent(j, "", "  ")
	if err != nil {
		return "", err
	}
	name := "undo-" + time.Now().Format("20060102-150405.000") + ".json"
	p := filepath.Join(dir, name)
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0644); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, p); err != nil {
		os.Remove(tmp)
		return "", err
	}
	pruneUndoJournals(dir)
	return p, nil
}

// pruneUndoJournals 只保留最近的 undoKeep 份日志（文件名带时间，直接按名排序）。
func pruneUndoJournals(dir string) {
	names := listUndoJournals(dir)
	for i := undoKeep; i < len(names); i++ {
		_ = os.Remove(filepath.Join(dir, names[i]))
	}
}

// listUndoJournals 返回尚未撤销的日志文件名，最新的在前。
func listUndoJournals(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		n := e.Name()
		if !e.IsDir() && strings.HasPrefix(n, "undo-") && strings.HasSuffix(n, ".json") {
			names = append(names, n)
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(names)))
	return names
}

// latestUndoJournal 返回最近一份尚未撤销的日志路径；没有则返回空串。
func latestUndoJournal(dest string) string {
	names := listUndoJournals(undoDir(dest))
	if len(names) == 0 {
		return ""
	}
	return filepath.Join(undoDir(dest), names[0])
}

// undoOutcome 是撤销结果，直接序列化给界面。
type undoOutcome struct {
	Restored int      `json:"restored"` // 移动模式：搬回原位的数量
	Removed  int      `json:"removed"`  // 复制模式：移入回收站的副本数量
	Skipped  int      `json:"skipped"`  // 目标已不在 / 原位置被占用等
	Failed   int      `json:"failed"`
	Details  []string `json:"details"`
	Journal  string   `json:"journal"`
}

// undoLastOrganize 撤销某个归档目录的上一次整理：
//   - 移动模式：把归档里的文件搬回原路径（原位置已有同名文件时跳过，绝不覆盖）；
//   - 复制模式：把上次生成的副本移入回收站（文件大小与日志不符时跳过，
//     避免把用户后来编辑过的文件删掉），源文件一直在原处，不受影响。
//
// 撤销后日志改名为 .undone，防止重复执行把文件又搬回去。
func undoLastOrganize(dest string, progress func(done, total int), canceled func() bool) (undoOutcome, error) {
	var out undoOutcome
	if strings.TrimSpace(dest) == "" {
		return out, fmt.Errorf("未指定归档目录")
	}
	absDest, err := filepath.Abs(dest)
	if err == nil {
		dest = absDest
	}
	jp := latestUndoJournal(dest)
	if jp == "" {
		return out, fmt.Errorf("「%s」下没有可撤销的整理记录", dest)
	}
	out.Journal = jp
	data, err := os.ReadFile(jp)
	if err != nil {
		return out, fmt.Errorf("读取撤销记录失败: %v", err)
	}
	var j undoJournal
	if err := json.Unmarshal(data, &j); err != nil {
		return out, fmt.Errorf("撤销记录已损坏: %v", err)
	}
	root := j.Dest
	if root == "" {
		root = dest
	}
	// 只允许操作归档目录内部的路径：即使日志被手工改过，也不能把别处的文件搬走。
	inside := func(p string) bool {
		return p != "" && pathsNested(root, p)
	}

	total := len(j.Entries)
	note := func(format string, args ...any) {
		if len(out.Details) < 20 {
			out.Details = append(out.Details, fmt.Sprintf(format, args...))
		}
	}

	if j.Copy {
		// 复制模式：收集要回收的副本，一次交给回收站。
		var victims []undoEntry
		for _, e := range j.Entries {
			if !inside(e.To) {
				out.Skipped++
				continue
			}
			fi, err := os.Stat(e.To)
			if err != nil || fi.IsDir() {
				out.Skipped++
				continue
			}
			if e.Size > 0 && fi.Size() != e.Size {
				out.Skipped++
				note("副本已改动，跳过：%s", filepath.Base(e.To))
				continue
			}
			victims = append(victims, e)
		}
		paths := make([]string, 0, len(victims))
		for _, e := range victims {
			paths = append(paths, e.To)
		}
		removed := map[string]bool{}
		for _, p := range recycleFiles(paths) {
			removed[strings.ToLower(p)] = true
		}
		for _, e := range victims {
			if removed[strings.ToLower(e.To)] {
				out.Removed++
			} else {
				out.Failed++
				note("未能移入回收站：%s", filepath.Base(e.To))
			}
		}
	} else {
		for i := len(j.Entries) - 1; i >= 0; i-- {
			if canceled != nil && canceled() {
				break
			}
			e := j.Entries[i]
			if progress != nil {
				progress(total-i, total)
			}
			if !inside(e.To) {
				out.Skipped++
				note("记录越界，跳过：%s", e.To)
				continue
			}
			if _, err := os.Stat(e.To); err != nil {
				out.Skipped++
				continue
			}
			// 原位置已经有文件（用户后来又拍/拷了同名照片）：不覆盖，留给人工处理。
			if _, err := os.Stat(e.From); err == nil {
				out.Skipped++
				note("原位置已有同名文件，未搬回：%s", filepath.Base(e.From))
				continue
			}
			if err := os.MkdirAll(filepath.Dir(e.From), 0755); err != nil {
				out.Failed++
				note("创建原目录失败：%s", e.From)
				continue
			}
			if err := moveFile(e.To, e.From); err != nil {
				out.Failed++
				note("搬回失败：%s（%v）", filepath.Base(e.From), err)
				continue
			}
			out.Restored++
		}
	}

	// 无论是否有少量失败，这份日志都已被消费：成功的部分不能再次回退。
	_ = os.Rename(jp, jp+".undone")
	return out, nil
}
