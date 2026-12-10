package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// 压缩页「预览」列出的必须就是本次会处理的图片：视频、压缩包、文本都不该混进来，
// 否则预览里看到的和实际跑的不是同一批。
func TestPreviewCompressSourcesOnlyStills(t *testing.T) {
	work := t.TempDir()
	writeTestImage(t, filepath.Join(work, "a.jpg"))
	writeTestImage(t, filepath.Join(work, "b.jpg"))
	if err := os.WriteFile(filepath.Join(work, "notes.txt"), []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "clip.mp4"), make([]byte, 1024), 0644); err != nil {
		t.Fatal(err)
	}

	cfg := Config{
		SrcPaths:    []string{work},
		DstPath:     filepath.Join(t.TempDir(), "out"),
		Ratio:       0.6,
		Quality:     85,
		Workers:     1,
		EnableImage: true,
	}
	raw, err := json.Marshal(configWire{Config: cfg})
	if err != nil {
		t.Fatal(err)
	}

	var res previewListResult
	if err := json.Unmarshal([]byte(previewCompressSources(string(raw))), &res); err != nil {
		t.Fatalf("预览清单不是合法 JSON: %v", err)
	}
	if res.Error != "" {
		t.Fatalf("预览失败: %s", res.Error)
	}
	if len(res.Items) != 2 {
		t.Fatalf("条目数 = %d，期望 2（只列静态图）：%+v", len(res.Items), res.Items)
	}
	for _, it := range res.Items {
		if it.Kind != "image" {
			t.Fatalf("%s 的类型 = %q，期望 image", it.Name, it.Kind)
		}
		if filepath.Ext(it.Path) != ".jpg" {
			t.Fatalf("混进了非图片: %s", it.Path)
		}
	}
}

// 没有输出目录时也要能预览：预览只关心“扫出哪些图片”，
// 不该因为用户还没选输出就弹「未指定输出目录」。
func TestPreviewCompressSourcesWithoutDst(t *testing.T) {
	work := t.TempDir()
	writeTestImage(t, filepath.Join(work, "a.jpg"))

	cfg := Config{SrcPaths: []string{work}, Ratio: 0.6, Quality: 85, Workers: 1, EnableImage: true}
	raw, _ := json.Marshal(configWire{Config: cfg})

	var res previewListResult
	if err := json.Unmarshal([]byte(previewCompressSources(string(raw))), &res); err != nil {
		t.Fatalf("预览清单不是合法 JSON: %v", err)
	}
	if res.Error != "" {
		t.Fatalf("没填输出目录也应能预览，实际报错: %s", res.Error)
	}
	if len(res.Items) != 1 {
		t.Fatalf("条目数 = %d，期望 1", len(res.Items))
	}
}

func TestIniValueAndHasKey(t *testing.T) {
	ini := "ratio_pct=60\nwindow_w=1200\n# 注释\nexclude_rules=*.tmp;/^cache/"
	if v := iniValue(ini, "window_w"); v != "1200" {
		t.Fatalf("window_w = %q", v)
	}
	// 值里带 = 也要原样取回（正则、URL 参数都会这样）。
	if v := iniValue(ini, "exclude_rules"); v != "*.tmp;/^cache/" {
		t.Fatalf("exclude_rules = %q", v)
	}
	if v := iniValue(ini, "nope"); v != "" {
		t.Fatalf("不存在的键应返回空串，得到 %q", v)
	}
	if !iniHasKey(ini, "ratio_pct") {
		t.Fatal("ratio_pct 应被识别为已存在")
	}
	if iniHasKey(ini, "window_h") {
		t.Fatal("window_h 不该被识别为已存在")
	}
}
