package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func organizeOne(t *testing.T, src, dest string, copyMode bool) (PhotoItem, MoveResult, string) {
	t.Helper()
	p := filepath.Join(src, "IMG_20240315_1000.jpg")
	if err := os.MkdirAll(src, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("photo-bytes"), 0644); err != nil {
		t.Fatal(err)
	}
	it := PhotoItem{
		Path: p, Size: int64(len("photo-bytes")),
		ResolvedDate: time.Date(2024, 3, 15, 10, 0, 0, 0, time.Local),
		DateSource:   "文件名",
	}
	plan := PlanMoves([]PhotoItem{it}, dest, "{yyyy}-{mm}", false)
	results, failures := ExecuteMovesWithFailures(plan, copyMode, nil)
	if len(failures) != 0 || len(results) != 1 {
		t.Fatalf("整理失败：results=%d failures=%d", len(results), len(failures))
	}
	jp, err := writeUndoJournal(dest, results, copyMode, "")
	if err != nil {
		t.Fatal(err)
	}
	return it, results[0], jp
}

// 移动模式：撤销后文件回到原位，日志被标记为已用。
func TestUndoMoveRestoresOriginalPath(t *testing.T) {
	src := t.TempDir()
	dest := t.TempDir()
	it, res, jp := organizeOne(t, src, dest, false)

	if _, err := os.Stat(it.Path); !os.IsNotExist(err) {
		t.Fatal("移动后源文件应已不在原位")
	}
	out, err := undoLastOrganize(dest, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if out.Restored != 1 || out.Failed != 0 {
		t.Fatalf("撤销结果 = %+v，期望 restored=1", out)
	}
	data, err := os.ReadFile(it.Path)
	if err != nil || string(data) != "photo-bytes" {
		t.Fatalf("文件未正确还原：%v %q", err, data)
	}
	if _, err := os.Stat(res.Target); !os.IsNotExist(err) {
		t.Fatal("归档位置的文件应已被搬走")
	}
	if _, err := os.Stat(jp + ".undone"); err != nil {
		t.Fatal("日志应改名为 .undone，避免重复撤销")
	}
	// 再撤一次：没有可用日志，应明确报错而不是静默成功。
	if _, err := undoLastOrganize(dest, nil, nil); err == nil {
		t.Fatal("没有日志时应返回错误")
	}
}

// 原位置已经被占用时，撤销只能跳过：绝不能覆盖用户后来放进来的文件。
func TestUndoMoveSkipsWhenOriginalPathOccupied(t *testing.T) {
	src := t.TempDir()
	dest := t.TempDir()
	it, res, _ := organizeOne(t, src, dest, false)

	if err := os.WriteFile(it.Path, []byte("new-file"), 0644); err != nil {
		t.Fatal(err)
	}
	out, err := undoLastOrganize(dest, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if out.Restored != 0 || out.Skipped != 1 {
		t.Fatalf("撤销结果 = %+v，期望 skipped=1", out)
	}
	if data, _ := os.ReadFile(it.Path); string(data) != "new-file" {
		t.Fatal("原位置的新文件被覆盖了")
	}
	if _, err := os.Stat(res.Target); err != nil {
		t.Fatal("归档文件应保留在原处")
	}
}

// 复制模式：撤销是把副本移入回收站，源文件始终不受影响。
func TestUndoCopyRecyclesCopies(t *testing.T) {
	src := t.TempDir()
	dest := t.TempDir()
	it, res, _ := organizeOne(t, src, dest, true)

	out, err := undoLastOrganize(dest, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if out.Removed != 1 {
		t.Fatalf("撤销结果 = %+v，期望 removed=1", out)
	}
	if _, err := os.Stat(res.Target); !os.IsNotExist(err) {
		t.Fatal("副本应已移入回收站（原位置不再存在）")
	}
	if data, _ := os.ReadFile(it.Path); string(data) != "photo-bytes" {
		t.Fatal("复制模式下源文件不应被动过")
	}
}

// 副本被用户改过（大小变化）时不回收：那是用户的新文件，不是本次整理的产物。
func TestUndoCopySkipsModifiedCopy(t *testing.T) {
	src := t.TempDir()
	dest := t.TempDir()
	_, res, _ := organizeOne(t, src, dest, true)

	if err := os.WriteFile(res.Target, []byte("edited-by-user-longer"), 0644); err != nil {
		t.Fatal(err)
	}
	out, err := undoLastOrganize(dest, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if out.Removed != 0 || out.Skipped != 1 || out.Failed != 0 {
		t.Fatalf("撤销结果 = %+v，期望 skipped=1", out)
	}
	if _, err := os.Stat(res.Target); err != nil {
		t.Fatal("改动过的副本应保留")
	}
}

// 日志被手工改过也不能把归档目录之外的文件搬走。
func TestUndoRejectsEntriesOutsideDest(t *testing.T) {
	dest := t.TempDir()
	outside := t.TempDir()
	victim := filepath.Join(outside, "system.txt")
	if err := os.WriteFile(victim, []byte("keep-me"), 0644); err != nil {
		t.Fatal(err)
	}
	j := undoJournal{Version: 1, Dest: dest, Entries: []undoEntry{
		{From: filepath.Join(outside, "restored.txt"), To: victim},
	}}
	b, _ := json.Marshal(j)
	dir := undoDir(dest)
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "undo-20260101-000000.000.json"), b, 0644); err != nil {
		t.Fatal(err)
	}
	out, err := undoLastOrganize(dest, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if out.Skipped != 1 || out.Restored != 0 {
		t.Fatalf("越界记录应被跳过，实际 %+v", out)
	}
	if _, err := os.Stat(victim); err != nil {
		t.Fatal("归档目录之外的文件被搬走了")
	}
	if !strings.Contains(strings.Join(out.Details, "\n"), "越界") {
		t.Fatalf("应说明跳过原因，实际 %v", out.Details)
	}
}

// 多份日志取最新一份，已撤销的（.undone）不参与。
func TestLatestUndoJournalPicksNewest(t *testing.T) {
	dest := t.TempDir()
	dir := undoDir(dest)
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{
		"undo-20260101-000000.000.json",
		"undo-20260301-000000.000.json",
		"undo-20260201-000000.000.json.undone",
	} {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("{}"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	got := latestUndoJournal(dest)
	if filepath.Base(got) != "undo-20260301-000000.000.json" {
		t.Fatalf("最新日志 = %q", got)
	}
}
