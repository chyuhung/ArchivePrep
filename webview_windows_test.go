//go:build windows

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/moxcomic/go-webview"
)

// stubWebView 只实现 Eval：删重复项的流程只往界面写日志，不碰窗口。
type stubWebView struct {
	webview.WebView
}

func (s *stubWebView) Eval(string) {}

func TestDeleteDuplicatesMovesToRecycleBin(t *testing.T) {
	dir := t.TempDir()
	tag := time.Now().UnixNano()
	keep := filepath.Join(dir, "archiveprep-keep-"+strconv.FormatInt(tag, 10)+".jpg")
	dup := filepath.Join(dir, "archiveprep-dup-"+strconv.FormatInt(tag, 10)+".jpg")
	other := filepath.Join(dir, "archiveprep-other-"+strconv.FormatInt(tag, 10)+".jpg")
	for _, p := range []string{keep, dup, other} {
		if err := os.WriteFile(p, []byte("same-bytes"), 0644); err != nil {
			t.Fatal(err)
		}
	}

	prev := wvState.sortItems
	wvState.sortItems = []PhotoItem{
		{Path: keep, DupGroup: 1},
		{Path: dup, DupGroup: 1, IsDuplicate: true},
		{Path: other},
	}
	defer func() { wvState.sortItems = prev }()

	paths, _ := json.Marshal([]string{dup, other}) // other 不是重复项，必须被忽略
	out := deleteDuplicatesWebview(&stubWebView{}, string(paths))

	var deleted []string
	if err := json.Unmarshal([]byte(out), &deleted); err != nil {
		t.Fatalf("返回值不是 JSON 数组：%q", out)
	}
	if len(deleted) != 1 || !strings.EqualFold(deleted[0], dup) {
		t.Fatalf("只应删除重复项 %s，实际 %v", dup, deleted)
	}
	if _, err := os.Stat(dup); !os.IsNotExist(err) {
		t.Fatal("重复项仍在磁盘上")
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatal("保留项被误删")
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatal("非重复项被误删")
	}
	if len(wvState.sortItems) != 2 {
		t.Fatalf("内部列表应剔除已删除项，实际剩 %d 项", len(wvState.sortItems))
	}
	if !recycleBinPaths(t)[strings.ToLower(dup)] {
		t.Fatal("回收站里没有这条记录")
	}
}
