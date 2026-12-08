package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeSizedFile(t *testing.T, path string, n int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, make([]byte, n), 0644); err != nil {
		t.Fatal(err)
	}
}

// 规划阶段就要把输出路径算死：预检与实际运行共用它，两边不能各算一套。
func TestBuildPlanMapsOutputs(t *testing.T) {
	src := t.TempDir()
	writeSizedFile(t, filepath.Join(src, "a.jpg"), 100)
	writeSizedFile(t, filepath.Join(src, "sub", "b.png"), 200)
	dst := filepath.Join(t.TempDir(), "out")

	cfg := Config{SrcPaths: []string{src}, DstPath: dst, Ratio: 0.5, Quality: 80, Workers: 2,
		Recursive: true, PreserveStructure: true, EnableImage: true}
	if err := cfg.validate(); err != nil {
		t.Fatal(err)
	}
	plan, err := cfg.buildPlan()
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.items) != 2 {
		t.Fatalf("plan items = %d, want 2", len(plan.items))
	}
	got := map[string]string{}
	for _, it := range plan.items {
		got[filepath.Base(it.src)] = it.dst
	}
	if got["a.jpg"] != filepath.Join(dst, "a.jpg") {
		t.Errorf("a.jpg → %q", got["a.jpg"])
	}
	if got["b.png"] != filepath.Join(dst, "sub", "b.png") {
		t.Errorf("b.png → %q", got["b.png"])
	}
	if _, err := os.Stat(dst); !os.IsNotExist(err) {
		t.Fatal("规划阶段不应创建输出目录")
	}
}

// 平铺模式下同名文件必须自动加序号，规划阶段就要去冲突。
func TestBuildPlanFlatDedupe(t *testing.T) {
	src := t.TempDir()
	writeSizedFile(t, filepath.Join(src, "p", "x.jpg"), 10)
	writeSizedFile(t, filepath.Join(src, "q", "x.jpg"), 10)
	dst := filepath.Join(t.TempDir(), "out")
	cfg := Config{SrcPaths: []string{src}, DstPath: dst, Ratio: 1, Quality: 80, Workers: 1,
		Recursive: true, EnableImage: true}
	if err := cfg.validate(); err != nil {
		t.Fatal(err)
	}
	plan, err := cfg.buildPlan()
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, it := range plan.items {
		if seen[it.dst] {
			t.Fatalf("输出路径重复：%s", it.dst)
		}
		seen[it.dst] = true
	}
	if len(seen) != 2 {
		t.Fatalf("应有 2 个不同输出，实际 %d", len(seen))
	}
}

// 预检要能提前说出“有几个会跳过”，否则用户以为会重压一遍。
func TestSummarizeCompressionSkipExisting(t *testing.T) {
	src := t.TempDir()
	writeTestImage(t, filepath.Join(src, "a.jpg"))
	writeTestImage(t, filepath.Join(src, "b.jpg"))
	dst := filepath.Join(t.TempDir(), "out")
	cfg := Config{SrcPaths: []string{src}, DstPath: dst, Ratio: 1, Quality: 80, Workers: 1,
		Recursive: true, EnableImage: true}
	if err := cfg.validate(); err != nil {
		t.Fatal(err)
	}
	// 先跑一遍，制造两个已存在的输出。
	if err := compressImage(context.Background(), cfg, &testReporter{}); err != nil {
		t.Fatal(err)
	}
	p, err := summarizeCompression(&cfg)
	if err != nil {
		t.Fatal(err)
	}
	if p.Files != 2 || p.SkipExisting != 2 {
		t.Fatalf("files=%d skip=%d, want 2/2", p.Files, p.SkipExisting)
	}
	if p.ByKind["image"].Count != 2 || p.ByKind["image"].Bytes <= 0 {
		t.Fatalf("图片统计不对: %+v", p.ByKind)
	}
	if p.Estimated <= 0 || p.Estimated > p.TotalBytes {
		t.Fatalf("粗估输出 %d 应在 (0, %d]", p.Estimated, p.TotalBytes)
	}
	if len(p.Samples) != 2 {
		t.Fatalf("样例路径应有 2 条，实际 %d", len(p.Samples))
	}

	cfg.Overwrite = true
	p2, err := summarizeCompression(&cfg)
	if err != nil {
		t.Fatal(err)
	}
	if p2.SkipExisting != 0 {
		t.Fatalf("勾选覆盖后不应有跳过项，实际 %d", p2.SkipExisting)
	}
}

// 无损格式的体积不会因为质量旋钮变小，粗估不能承诺“减半”。
func TestEstimateOutputNeverExceedsInput(t *testing.T) {
	cfg := Config{Ratio: 1, Quality: 85, ImageFormat: "png", EnableImage: true}
	if got := estimateOutput(cfg, "a.png", 1000); got > 1000 || got <= 0 {
		t.Fatalf("png 粗估 = %d，应落在 (0,1000]", got)
	}
	cfg.ImageFormat = "jpg"
	if got := estimateOutput(cfg, "a.jpg", 1000); got >= 1000 {
		t.Fatalf("jpg 质量 85 的粗估 = %d，应明显小于源文件", got)
	}
}

// HEIC/AVIF 没有解码后端时不能假装能处理：规划阶段就把它们从任务里剔掉，
// 并在预检里说明原因；有后端（如 ImageMagick）时正常入列，输出落到 JPEG。
func TestFilterUndecodableStills(t *testing.T) {
	c := Config{EnableImage: true}
	jobs := []jobItem{
		{src: `C:\p\a.jpg`, dst: `C:\o\a.jpg`},
		{src: `C:\p\b.heic`, dst: `C:\o\b.jpg`},
		{src: `C:\p\c.avif`, dst: `C:\o\c.jpg`},
		{src: `C:\p\d.mov`, dst: `C:\o\d.mp4`},
	}
	kept, skipped := filterUndecodableStills(c, jobs)
	if len(kept) != 2 || skipped != 2 {
		t.Fatalf("应保留 jpg+mov、剔除 2 个 HEIC/AVIF，实际 kept=%d skipped=%d", len(kept), skipped)
	}
	if !strings.HasSuffix(kept[0].src, "a.jpg") || !strings.HasSuffix(kept[1].src, "d.mov") {
		t.Fatalf("保留项顺序/内容不对: %v", kept)
	}
}

// HEIC 的“原格式”输出必须落到 JPEG（没有对应编码器），否则会写出 .heic 空壳。
func TestOutputNameFallsBackToJPEGForReadOnlyStills(t *testing.T) {
	c := Config{EnableImage: true}
	for _, src := range []string{"C:/p/a.heic", "C:/p/a.avif"} {
		if got := c.outputName(src); !strings.HasSuffix(got, ".jpg") {
			t.Fatalf("%s 的输出名应为 .jpg，实际 %s", src, got)
		}
	}
	// 显式指定输出格式时以用户选择为准。
	c.ImageFormat = "webp"
	if got := c.outputName("C:/p/a.heic"); !strings.HasSuffix(got, ".webp") {
		t.Fatalf("显式格式应优先，实际 %s", got)
	}
}

// 绑定层要把预检结果序列化成前端能 JSON.parse 的对象；参数错误也要给出 error 字段。
func TestPlanCompressionBinding(t *testing.T) {
	src := t.TempDir()
	writeTestImage(t, filepath.Join(src, "a.jpg"))
	dst := filepath.Join(t.TempDir(), "out")
	req, _ := json.Marshal(map[string]any{
		"srcPaths": []string{src}, "dstPath": dst, "ratio": 0.5, "quality": 80,
		"workers": 1, "recursive": true, "enableImage": true,
	})
	var p compressPlan
	if err := json.Unmarshal([]byte(planCompressionWebview(string(req))), &p); err != nil {
		t.Fatalf("预检返回值不是 JSON: %v", err)
	}
	if p.Files != 1 || p.ByKind["image"].Count != 1 {
		t.Fatalf("预检统计不对: %+v", p)
	}
	if p.Dst == "" || p.TotalBytes <= 0 {
		t.Fatalf("预检缺少输出目录或体积: %+v", p)
	}

	bad := `{"srcPaths":[],"dstPath":"x","ratio":1,"quality":80,"workers":1}`
	var e map[string]string
	if err := json.Unmarshal([]byte(planCompressionWebview(bad)), &e); err != nil || e["error"] == "" {
		t.Fatalf("参数错误应返回 error 字段，实际 %q", planCompressionWebview(bad))
	}
}

// 压缩结束后要能算出“源 → 输出”的总量与压缩率。
func TestCompressStatsInputOutput(t *testing.T) {
	src := t.TempDir()
	writeTestImage(t, filepath.Join(src, "a.jpg"))
	dst := filepath.Join(t.TempDir(), "out")
	cfg := Config{SrcPaths: []string{src}, DstPath: dst, Ratio: 0.5, Quality: 60, Workers: 1,
		Recursive: true, EnableImage: true}
	if err := cfg.validate(); err != nil {
		t.Fatal(err)
	}
	rep := &testReporter{}
	if err := compressImage(context.Background(), cfg, rep); err != nil {
		t.Fatal(err)
	}
	if rep.stats.InputBytes <= 0 || rep.stats.OutputBytes <= 0 {
		t.Fatalf("统计缺少输入/输出总量: %+v", rep.stats)
	}
	if rep.stats.OutputBytes > rep.stats.InputBytes {
		t.Fatalf("50%% 缩放后输出 %d 不应大于输入 %d", rep.stats.OutputBytes, rep.stats.InputBytes)
	}
}

// 只压大文件：低于门槛的文件不进计划，预检里要说明跳过了多少个。
// 这是“不必把缩略图、表情包也重编码一遍”的直接实现。
func TestBuildPlanSkipsUndersizedFiles(t *testing.T) {
	src := t.TempDir()
	// 小图（几十字节）与大图（200KB）放在一起，用 100KB 的门槛切开。
	writeTestImage(t, filepath.Join(src, "small.jpg"))
	if err := os.WriteFile(filepath.Join(src, "big.jpg"), make([]byte, 200<<10), 0644); err != nil {
		t.Fatal(err)
	}
	cfg := Config{SrcPaths: []string{src}, DstPath: filepath.Join(t.TempDir(), "out"),
		Ratio: 1, Quality: 80, Workers: 1, EnableImage: true, ImageMinSize: 100 << 10}
	plan, err := cfg.buildPlan()
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.items) != 1 || !strings.HasSuffix(plan.items[0].src, "big.jpg") {
		t.Fatalf("门槛应只剩 big.jpg，实际 %d 项", len(plan.items))
	}
	joined := strings.Join(plan.warnings, "|")
	if !strings.Contains(joined, "低于体积门槛") || !strings.Contains(joined, "1 个") {
		t.Fatalf("应说明跳过了 1 个低于门槛的文件，实际 %v", plan.warnings)
	}

	// 门槛为 0 时不限制：两个都进计划，也不产生这类告警。
	cfg.ImageMinSize = 0
	plan2, err := cfg.buildPlan()
	if err != nil {
		t.Fatal(err)
	}
	if len(plan2.items) != 2 {
		t.Fatalf("无门槛时应处理 2 个，实际 %d", len(plan2.items))
	}
	if strings.Contains(strings.Join(plan2.warnings, "|"), "低于体积门槛") {
		t.Fatalf("无门槛时不该有跳过告警: %v", plan2.warnings)
	}
}
