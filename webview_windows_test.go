//go:build windows

package main

import (
	"encoding/json"
	"fmt"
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

// 设置里的体积门槛只剩两个：静态图（RAW 共用）与视频。
// 旧版的 *_max_mb 与 filter_audio_min_mb 必须明确不命中，避免把旧值塞进新语义。
func TestSizeFilterInputID(t *testing.T) {
	want := map[string]string{
		"filter_image_min_mb": "imgMinSize",
		"filter_raw_min_mb":   "imgMinSize",
		"filter_video_min_mb": "vidMinSize",
	}
	for key, id := range want {
		got, ok := sizeFilterInputID(key)
		if !ok || got != id {
			t.Fatalf("%s → %q, want %q", key, got, id)
		}
	}
	for _, key := range []string{
		"filter_image_max_mb", "filter_raw_max_mb", "filter_video_max_mb",
		"filter_audio_min_mb", "filter_audio_max_mb",
		"filter_min_mb", "filter_max_mb", "filter_name",
	} {
		if _, ok := sizeFilterInputID(key); ok {
			t.Fatalf("%s 不该命中体积门槛键", key)
		}
	}
}

// recordingWebView 记录 applySettings 写进界面的脚本，用于断言“哪个值落到哪个框”。
type recordingWebView struct {
	webview.WebView
	evals []string
}

func (r *recordingWebView) Eval(s string) { r.evals = append(r.evals, s) }

func (r *recordingWebView) joined() string { return strings.Join(r.evals, "\n") }

// 压缩输出与整理输出各恢复各的，不能互相覆盖；旧版共用键 dst 只补空缺。
func TestApplySettingsSplitsDstInputs(t *testing.T) {
	valJS := func(id, v string) string {
		return fmt.Sprintf("getElementById('%s').value = %s;", id, jsStr(v))
	}

	cases := []struct {
		name  string
		lines []string
		wantC string
		wantS string
	}{
		{
			name:  "两套独立",
			lines: []string{"compress_dst=D:/out/c", "sorter_dst=E:/out/s"},
			wantC: "D:/out/c",
			wantS: "E:/out/s",
		},
		{
			name:  "只有新压缩键时整理留空",
			lines: []string{"compress_dst=D:/out/c"},
			wantC: "D:/out/c",
		},
		{
			name:  "旧 dst 同时补两个空位",
			lines: []string{"dst=F:/old"},
			wantC: "F:/old",
			wantS: "F:/old",
		},
		{
			name:  "已有的新键不被旧 dst 覆盖",
			lines: []string{"dst=F:/old", "compress_dst=D:/keep", "sorter_dst=E:/keep"},
			wantC: "D:/keep",
			wantS: "E:/keep",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := &recordingWebView{}
			applySettings(r, strings.Join(tc.lines, "\n")+"\n")
			got := r.joined()
			if tc.wantC != "" && !strings.Contains(got, valJS("compressDst", tc.wantC)) {
				t.Fatalf("压缩输出未恢复为 %q\n%s", tc.wantC, got)
			}
			if tc.wantS != "" && !strings.Contains(got, valJS("sorterDst", tc.wantS)) {
				t.Fatalf("整理输出未恢复为 %q\n%s", tc.wantS, got)
			}
			if tc.wantC == "" && strings.Contains(got, "getElementById('compressDst')") {
				t.Fatalf("压缩输出应为空\n%s", got)
			}
			if tc.wantS == "" && strings.Contains(got, "getElementById('sorterDst')") {
				t.Fatalf("整理输出应为空\n%s", got)
			}
		})
	}
}

// 三个元数据开关都要能从 settings.ini 恢复，且恢复后重算联动状态。
func TestApplySettingsMetaOptions(t *testing.T) {
	r := &recordingWebView{}
	applySettings(r, "meta_shoot_info=0\nmeta_file_times=1\nmeta_shoot_fix=0\n")
	got := r.joined()
	for _, want := range []string{
		"getElementById('chkKeepShootInfo').checked = 0 == '1'",
		"getElementById('chkKeepFileTimes').checked = 1 == '1'",
		"getElementById('chkShootTimeFix').checked = 0 == '1'",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("缺少恢复语句 %q\n%s", want, got)
		}
	}
	if !strings.Contains(got, "syncMetaOptions") {
		t.Fatalf("恢复后应重算元数据联动\n%s", got)
	}
}

// 新增的预检、视频最长边、清理空目录三项设置都要能恢复。
func TestApplySettingsNewOptions(t *testing.T) {
	r := &recordingWebView{}
	applySettings(r, "video_max=1080\npreflight=0\nsorter_clean_empty=1\n")
	got := r.joined()
	for _, want := range []string{
		"videoMaxSlider",
		"1080",
		"getElementById('chkPreflight').checked = 0 == '1'",
		"getElementById('chkCleanEmpty').checked = 1 == '1'",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("缺少恢复语句 %q\n%s", want, got)
		}
	}
}
