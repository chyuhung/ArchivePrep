package main

import (
	"context"
	"encoding/json"
	"image/color"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/disintegration/imaging"
)

type testReporter struct {
	total   int
	results int
	stats   Stats
	finish  int
	raws    []rawMode
}

func (r *testReporter) OnStart(total int) { r.total = total }
func (r *testReporter) OnResult(done, total int, x jobResult) {
	r.results++
	r.raws = append(r.raws, x.raw)
}
func (r *testReporter) OnFinish(s Stats) { r.stats = s; r.finish++ }

func writeTestImage(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	img := imaging.New(40, 30, color.NRGBA{R: 200, G: 100, B: 50, A: 255})
	if err := imaging.Save(img, path); err != nil {
		t.Fatalf("save %s: %v", path, err)
	}
}

func TestValidate(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(t.TempDir(), "out")
	cases := []struct {
		name string
		cfg  Config
		ok   bool
	}{
		{"valid", Config{SrcPaths: []string{dir}, DstPath: out, Ratio: 0.5, Quality: 80, Workers: 1}, true},
		{"output to source", Config{SrcPaths: []string{dir}, OutputToSource: true, Ratio: 0.5, Quality: 80, Workers: 1}, true},
		{"missing src", Config{DstPath: out, Ratio: 1, Quality: 80, Workers: 1}, false},
		{"bad src", Config{SrcPaths: []string{filepath.Join(dir, "nope")}, DstPath: out, Ratio: 1, Quality: 80, Workers: 1}, false},
		{"same dir", Config{SrcPaths: []string{dir}, DstPath: dir, Ratio: 1, Quality: 80, Workers: 1}, false},
		{"dst nested", Config{SrcPaths: []string{dir}, DstPath: filepath.Join(dir, "out"), Ratio: 1, Quality: 80, Workers: 1}, false},
		{"bad ratio", Config{SrcPaths: []string{dir}, DstPath: filepath.Join(filepath.Dir(dir), "out"), Ratio: 2, Quality: 80, Workers: 1}, false},
		{"bad quality", Config{SrcPaths: []string{dir}, DstPath: filepath.Join(filepath.Dir(dir), "out"), Ratio: 1, Quality: 0, Workers: 1}, false},
		{"bad max", Config{SrcPaths: []string{dir}, DstPath: filepath.Join(filepath.Dir(dir), "out"), Ratio: 1, Quality: 80, MaxDim: -1, Workers: 1}, false},
		{"bad workers", Config{SrcPaths: []string{dir}, DstPath: filepath.Join(filepath.Dir(dir), "out"), Ratio: 1, Quality: 80, Workers: 0}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.cfg.validate()
			if tc.ok && err != nil {
				t.Fatalf("expected ok, got %v", err)
			}
			if !tc.ok && err == nil {
				t.Fatal("expected error, got nil")
			}
		})
	}
}

func TestCommonParent(t *testing.T) {
	root := t.TempDir()
	a := filepath.Join(root, "a", "p", "1.jpg")
	b := filepath.Join(root, "a", "q", "2.png")
	if got, want := commonParent([]string{a, b}), filepath.Join(root, "a"); got != want {
		t.Fatalf("commonParent = %q, want %q", got, want)
	}
	if got, want := commonParent([]string{filepath.Join(root, "x")}), filepath.Join(root, "x"); got != want {
		t.Fatalf("single = %q, want %q", got, want)
	}
}

func TestCompressImageDir(t *testing.T) {
	src := t.TempDir()
	writeTestImage(t, filepath.Join(src, "a.jpg"))
	writeTestImage(t, filepath.Join(src, "sub", "b.png"))
	dst := filepath.Join(t.TempDir(), "out")

	cfg := Config{SrcPaths: []string{src}, DstPath: dst, Ratio: 0.5, Quality: 70, Workers: 2, Recursive: true, PreserveStructure: true, EnableImage: true}
	if err := cfg.validate(); err != nil {
		t.Fatal(err)
	}
	rep := &testReporter{}
	if err := compressImage(context.Background(), cfg, rep); err != nil {
		t.Fatal(err)
	}
	if rep.total != 2 || rep.stats.OK != 2 {
		t.Fatalf("total=%d ok=%d", rep.total, rep.stats.OK)
	}
	for _, p := range []string{filepath.Join(dst, "a.jpg"), filepath.Join(dst, "sub", "b.png")} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("missing output %s: %v", p, err)
		}
	}
}

func TestCompressImageMultipleFiles(t *testing.T) {
	root := t.TempDir()
	f1 := filepath.Join(root, "p", "1.jpg")
	f2 := filepath.Join(root, "q", "2.jpg")
	writeTestImage(t, f1)
	writeTestImage(t, f2)
	dst := filepath.Join(t.TempDir(), "out")

	cfg := Config{SrcPaths: []string{f1, f2}, DstPath: dst, Ratio: 1, Quality: 80, Workers: 2, PreserveStructure: true, EnableImage: true}
	if err := cfg.validate(); err != nil {
		t.Fatal(err)
	}
	rep := &testReporter{}
	if err := compressImage(context.Background(), cfg, rep); err != nil {
		t.Fatal(err)
	}
	if rep.total != 2 {
		t.Fatalf("total=%d", rep.total)
	}
	for _, p := range []string{filepath.Join(dst, "p", "1.jpg"), filepath.Join(dst, "q", "2.jpg")} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("missing output %s: %v", p, err)
		}
	}
}

func TestCompressImageFlatOutput(t *testing.T) {
	src := t.TempDir()
	writeTestImage(t, filepath.Join(src, "a.jpg"))
	writeTestImage(t, filepath.Join(src, "sub", "b.png"))
	dst := filepath.Join(t.TempDir(), "out")

	cfg := Config{SrcPaths: []string{src}, DstPath: dst, Ratio: 1, Quality: 80, Workers: 1, Recursive: true, EnableImage: true}
	if err := cfg.validate(); err != nil {
		t.Fatal(err)
	}
	rep := &testReporter{}
	if err := compressImage(context.Background(), cfg, rep); err != nil {
		t.Fatal(err)
	}
	if rep.total != 2 || rep.stats.OK != 2 {
		t.Fatalf("total=%d ok=%d", rep.total, rep.stats.OK)
	}
	// 不勾选“保持目录结构”时，子目录中的文件应平铺到输出目录。
	for _, p := range []string{filepath.Join(dst, "a.jpg"), filepath.Join(dst, "b.png")} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("missing flat output %s: %v", p, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dst, "sub", "b.png")); err == nil {
		t.Fatal("不应创建子目录结构")
	}
}

func TestCompressImageOutputToSource(t *testing.T) {
	src := t.TempDir()
	writeTestImage(t, filepath.Join(src, "a.jpg"))
	writeTestImage(t, filepath.Join(src, "sub", "b.png"))

	cfg := Config{SrcPaths: []string{src}, Ratio: 1, Quality: 80, Workers: 1,
		Recursive: true, EnableImage: true, OutputToSource: true}
	if err := cfg.validate(); err != nil {
		t.Fatal(err)
	}
	rep := &testReporter{}
	if err := compressImage(context.Background(), cfg, rep); err != nil {
		t.Fatal(err)
	}
	if rep.total != 2 || rep.stats.OK != 2 {
		t.Fatalf("total=%d ok=%d", rep.total, rep.stats.OK)
	}
	// 结果写在源文件旁边；同名的加 _compressed，原文件保留。
	for _, p := range []string{
		filepath.Join(src, "a_compressed.jpg"),
		filepath.Join(src, "sub", "b_compressed.png"),
	} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("missing source-side output %s: %v", p, err)
		}
	}
	if _, err := os.Stat(filepath.Join(src, "a.jpg")); err != nil {
		t.Fatalf("源文件不应被删除: %v", err)
	}
}

func TestCompressImageSkip(t *testing.T) {
	src := t.TempDir()
	writeTestImage(t, filepath.Join(src, "a.jpg"))
	dst := filepath.Join(t.TempDir(), "out")
	cfg := Config{SrcPaths: []string{src}, DstPath: dst, Ratio: 1, Quality: 80, Workers: 1, Recursive: true, EnableImage: true}
	if err := cfg.validate(); err != nil {
		t.Fatal(err)
	}
	if err := compressImage(context.Background(), cfg, &testReporter{}); err != nil {
		t.Fatal(err)
	}
	rep := &testReporter{}
	if err := compressImage(context.Background(), cfg, rep); err != nil {
		t.Fatal(err)
	}
	if rep.stats.Skipped != 1 {
		t.Fatalf("skipped=%d, want 1", rep.stats.Skipped)
	}
}

func TestConfigPassFilter(t *testing.T) {
	dir := t.TempDir()
	mk := func(name string, size int, mod time.Time) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, make([]byte, size), 0644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, mod, mod); err != nil {
			t.Fatal(err)
		}
		return p
	}
	base := time.Date(2020, 1, 1, 12, 0, 0, 0, time.Local)
	small := mk("small.jpg", 100, base)
	big := mk("big.JPG", 5000, base.Add(48*time.Hour))
	note := mk("note.txt", 5000, base)
	// 小视频：用来验证图片的区间不会误伤到视频（反之亦然）。
	mkVideo := mk("clip.mp4", 5000, base)

	tests := []struct {
		name string
		cfg  Config
		path string
		want bool
	}{
		{"type image on", Config{EnableImage: true}, small, true},
		{"type image off", Config{}, small, false},
		{"unknown ext", Config{EnableImage: true}, note, false},
		{"image min pass", Config{EnableImage: true, ImageMinSize: 50}, small, true},
		{"image min fail", Config{EnableImage: true, ImageMinSize: 200}, small, false},
		{"image max pass", Config{EnableImage: true, ImageMaxSize: 200}, small, true},
		{"image max fail", Config{EnableImage: true, ImageMaxSize: 200}, big, false},
		// 大小限制按类型分开：图片的区间不能管到视频，反之亦然。
		{"image range ignores video", Config{EnableVideo: true, ImageMinSize: 1 << 20, ImageMaxSize: 2 << 20}, mkVideo, true},
		{"video range applies", Config{EnableVideo: true, VideoMaxSize: 1000}, mkVideo, false},
		{"raw range vs image", Config{EnableImage: true, RawMaxSize: 1000}, small, true},
		{"after pass", Config{EnableImage: true, ModifiedAfter: base.Add(-time.Hour)}, small, true},
		{"after fail", Config{EnableImage: true, ModifiedAfter: base.Add(time.Hour)}, small, false},
		{"before pass", Config{EnableImage: true, ModifiedBefore: base.Add(time.Hour)}, small, true},
		{"before fail", Config{EnableImage: true, ModifiedBefore: base}, small, false},
		{"name match", Config{EnableImage: true, NamePattern: "small.*"}, small, true},
		{"name case-insensitive", Config{EnableImage: true, NamePattern: "BIG.*"}, big, true},
		{"name mismatch", Config{EnableImage: true, NamePattern: "zzz*"}, small, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.cfg.passFilter(tc.path, nil); got != tc.want {
				t.Fatalf("passFilter = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestCompressImageNameFilter(t *testing.T) {
	src := t.TempDir()
	writeTestImage(t, filepath.Join(src, "keep_1.jpg"))
	writeTestImage(t, filepath.Join(src, "skip_1.jpg"))
	dst := filepath.Join(t.TempDir(), "out")

	cfg := Config{SrcPaths: []string{src}, DstPath: dst, Ratio: 1, Quality: 80, Workers: 1,
		Recursive: true, EnableImage: true, NamePattern: "keep_*"}
	if err := cfg.validate(); err != nil {
		t.Fatal(err)
	}
	rep := &testReporter{}
	if err := compressImage(context.Background(), cfg, rep); err != nil {
		t.Fatal(err)
	}
	if rep.total != 1 || rep.stats.OK != 1 {
		t.Fatalf("total=%d ok=%d, want 1/1", rep.total, rep.stats.OK)
	}
	if _, err := os.Stat(filepath.Join(dst, "keep_1.jpg")); err != nil {
		t.Fatalf("missing kept output: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dst, "skip_1.jpg")); err == nil {
		t.Fatal("skip_1.jpg 不应被处理")
	}
}

func TestHumanBytes(t *testing.T) {
	if got := humanBytes(512); got != "512B" {
		t.Fatalf("got %q", got)
	}
	if got := humanBytes(1536); got != "1.5KB" {
		t.Fatalf("got %q", got)
	}
	if got := humanBytes(-2048); got != "-2.0KB" {
		t.Fatalf("got %q", got)
	}
}

func TestKindOfPathCustomExt(t *testing.T) {
	cfg := Config{CustomExtKind: map[string]mediaKind{".webp": kindImage, ".heic": kindImage}}
	if got := cfg.kindOfPath("a.WEBP"); got != kindImage {
		t.Fatalf("custom webp = %v, want image", got)
	}
	if got := cfg.kindOfPath("a.jpg"); got != kindImage {
		t.Fatalf("builtin jpg = %v, want image", got)
	}
	if got := cfg.kindOfPath("a.xyz"); got != kindUnknown {
		t.Fatalf("unknown = %v, want unknown", got)
	}
}

func TestExtAllowed(t *testing.T) {
	if !(Config{EnableImage: true}).extAllowed(".jpg") {
		t.Fatal("image on should allow .jpg")
	}
	if (Config{EnableImage: false}).extAllowed(".jpg") {
		t.Fatal("image off should reject .jpg")
	}
	cfg := Config{EnableImage: true, EnabledExts: map[string]bool{".png": true}}
	if cfg.extAllowed(".jpg") {
		t.Fatal("unselected .jpg should be rejected")
	}
	if !cfg.extAllowed(".png") {
		t.Fatal("selected .png should be allowed")
	}
	custom := Config{EnableImage: true, EnabledExts: map[string]bool{".webp": true}, CustomExtKind: map[string]mediaKind{".webp": kindImage}}
	if !custom.extAllowed(".webp") {
		t.Fatal("custom .webp should be allowed when image on")
	}
	off := Config{EnableImage: false, EnabledExts: map[string]bool{".webp": true}, CustomExtKind: map[string]mediaKind{".webp": kindImage}}
	if off.extAllowed(".webp") {
		t.Fatal("custom .webp should be rejected when image off")
	}
}

func TestExtOptionsCoverBuiltin(t *testing.T) {
	kinds := []mediaKind{kindImage, kindRaw, kindVideo, kindAudio}
	for _, k := range kinds {
		builtin := extsForKind(k)
		covered := map[string]bool{}
		seenPrimary := map[string]bool{}
		for _, o := range extOptions(k) {
			if seenPrimary[o.Primary] {
				t.Fatalf("%s: duplicate primary %q", k, o.Primary)
			}
			seenPrimary[o.Primary] = true
			found := false
			for _, e := range o.Exts {
				if !builtin[e] {
					t.Fatalf("%s: option %q covers %q which is not a builtin ext", k, o.Primary, e)
				}
				if e == o.Primary {
					found = true
				}
				covered[e] = true
			}
			if !found {
				t.Fatalf("%s: primary %q not present in Exts %v", k, o.Primary, o.Exts)
			}
		}
		for _, e := range miscExts(k) {
			if covered[e] {
				t.Fatalf("%s: %q both named and misc", k, e)
			}
			covered[e] = true
		}
		for e := range builtin {
			if !covered[e] {
				t.Fatalf("%s: builtin ext %q not covered by any option", k, e)
			}
		}
	}
}

func TestJpgCoversJpeg(t *testing.T) {
	var got []string
	for _, o := range extOptions(kindImage) {
		if o.Primary == ".jpg" {
			got = o.Exts
		}
	}
	if len(got) != 2 || got[0] != ".jpg" || got[1] != ".jpeg" {
		t.Fatalf(".jpg option Exts = %v, want [.jpg .jpeg]", got)
	}
}

func TestExcludeRules(t *testing.T) {
	dir := t.TempDir()
	write := func(rel string) string {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	img := write("a.jpg")
	zip := write("pack.zip")
	tmp := write("note.tmp")
	cached := write(filepath.Join("node_modules", "b.jpg"))

	// 预设与自定义规则统一走 validate 预编译通道。
	cfg := Config{SrcPaths: []string{dir}, DstPath: filepath.Join(t.TempDir(), "out"), EnableImage: true,
		Ratio: 1, Quality: 80, Workers: 1, ExcludePresets: []string{"archive", "cache"},
		ExcludePatterns: []string{"*.tmp", "/^cache_/"}}
	if err := cfg.validate(); err != nil {
		t.Fatal(err)
	}
	if !cfg.excludedByCompiled(zip) {
		t.Fatal("zip should be excluded by archive preset")
	}
	if cfg.excludedByCompiled(img) {
		t.Fatal("jpg should not be excluded by archive preset")
	}
	if !cfg.excludedByCompiled(cached) {
		t.Fatal("node_modules file should be excluded by cache preset")
	}
	if cfg.excludedByCompiled(img) {
		t.Fatal("plain file should not be excluded by cache preset")
	}
	if !cfg.excludedByCompiled(tmp) {
		t.Fatal("*.tmp should exclude note.tmp")
	}
	if !cfg.excludedByCompiled(write("CACHE_1.jpg")) {
		t.Fatal("regex should exclude CACHE_1.jpg case-insensitively")
	}

	if !cfg.passFilter(img, nil) {
		t.Fatal("jpg should still pass under exclude-only rules")
	}
	if cfg.passFilter(cached, nil) {
		t.Fatal("cached jpg should be filtered out")
	}
	if cfg.passFilter(tmp, nil) {
		t.Fatal("note.tmp should be filtered out by custom rule")
	}
}

func TestValidateExcludePatterns(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(t.TempDir(), "out")
	ok := Config{SrcPaths: []string{dir}, DstPath: out, Ratio: 0.5, Quality: 80, Workers: 1,
		ExcludePatterns: []string{"*.tmp", "/^cache/"}}
	if err := ok.validate(); err != nil {
		t.Fatalf("valid patterns rejected: %v", err)
	}
	bad := Config{SrcPaths: []string{dir}, DstPath: out, Ratio: 0.5, Quality: 80, Workers: 1,
		ExcludePatterns: []string{"["}}
	if err := bad.validate(); err == nil {
		t.Fatal("invalid wildcard should be rejected")
	}
	badRe := Config{SrcPaths: []string{dir}, DstPath: out, Ratio: 0.5, Quality: 80, Workers: 1,
		ExcludePatterns: []string{"/(/"}}
	if err := badRe.validate(); err == nil {
		t.Fatal("invalid regex should be rejected")
	}
}

// 回归：validate 必须把编译后的排除规则写回调用方配置（曾因值接收者静默失效）。
func TestValidateWritesCompiledExcludes(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "note.tmp")
	if err := os.WriteFile(p, []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	cfg := Config{SrcPaths: []string{dir}, DstPath: filepath.Join(t.TempDir(), "out"),
		Ratio: 1, Quality: 80, Workers: 1, EnableImage: true,
		ExcludePatterns: []string{"*.tmp", "/^cache_/"}}
	if err := cfg.validate(); err != nil {
		t.Fatal(err)
	}
	if len(cfg.compiledExcludes) != 2 {
		t.Fatalf("compiledExcludes len=%d, want 2（validate 未写回编译结果）", len(cfg.compiledExcludes))
	}
	if cfg.passFilter(p, nil) {
		t.Fatal("*.tmp 排除规则未生效")
	}
}

func TestOutputNameImageFormat(t *testing.T) {
	cases := []struct {
		imgFmt string
		src    string
		want   string
	}{
		{"", "a.png", "a.png"},
		{"jpg", "a.png", "a.jpg"},
		{"webp", "a.tiff", "a.webp"},
		{"png", "a.jpeg", "a.png"},
	}
	for _, tc := range cases {
		cfg := Config{EnableImage: true, ImageFormat: tc.imgFmt}
		if got := cfg.outputName(tc.src); got != tc.want {
			t.Errorf("outputName(%q, fmt=%q) = %q, want %q", tc.src, tc.imgFmt, got, tc.want)
		}
	}
	if got := normalizeImageFormat("原格式"); got != "" {
		t.Fatalf("normalizeImageFormat(原格式) = %q, want empty", got)
	}
	if got := normalizeImageFormat(".WebP"); got != "webp" {
		t.Fatalf("normalizeImageFormat(.WebP) = %q, want webp", got)
	}
}

func TestValidateImageFormat(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(t.TempDir(), "out")
	base := func() Config {
		return Config{SrcPaths: []string{dir}, DstPath: out, Ratio: 1, Quality: 80, Workers: 1, EnableImage: true}
	}

	ok := base()
	ok.ImageFormat = "webp"
	if err := ok.validate(); err != nil {
		t.Fatalf("valid image format rejected: %v", err)
	}

	bad := base()
	bad.ImageFormat = "heic"
	if err := bad.validate(); err == nil {
		t.Fatal("unsupported image format should be rejected")
	}

	// 自定义图片扩展名在“原格式”下无法确定输出编码，应提前报错。
	keep := base()
	keep.CustomExtKind = map[string]mediaKind{".jfif": kindImage}
	if err := keep.validate(); err == nil {
		t.Fatal("custom image ext under keep-format should be rejected")
	}

	// 指定了图片输出格式后，自定义输入扩展名即可通过校验。
	conv := base()
	conv.CustomExtKind = map[string]mediaKind{".jfif": kindImage}
	conv.ImageFormat = "jpg"
	if err := conv.validate(); err != nil {
		t.Fatalf("custom image ext with output format should pass: %v", err)
	}
}

// 前端生成的配置 JSON：日期为 null/RFC3339，自定义类型用字符串表示。
func TestConfigWireJSON(t *testing.T) {
	dir := t.TempDir()
	js := `{"srcPaths":["` + filepath.ToSlash(dir) + `"],"dstPath":"out","ratio":1,"quality":80,"workers":1,
		"enableImage":true,"enabledExts":{".heic":true},"customKind":{".heic":"image"},
		"modifiedAfter":null,"modifiedBefore":"2026-12-03T16:00:00.000Z","imageFormat":"jpg"}`
	var wire configWire
	if err := json.Unmarshal([]byte(js), &wire); err != nil {
		t.Fatalf("配置 JSON 解析失败: %v", err)
	}
	cfg := wire.toConfig()
	if !cfg.ModifiedAfter.IsZero() {
		t.Fatal("null 日期应解析为零值")
	}
	if cfg.ModifiedBefore.IsZero() {
		t.Fatal("RFC3339 日期应正确解析")
	}
	if got := cfg.CustomExtKind[".heic"]; got != kindImage {
		t.Fatalf("customKind 映射 = %v，期望 image", got)
	}
	if err := cfg.validate(); err != nil {
		t.Fatalf("转换后的配置应可用: %v", err)
	}
}

// 勾选 .jpg 时，同组的 .jpeg 也必须被处理。
func TestValidateExpandsAliasExts(t *testing.T) {
	dir := t.TempDir()
	cfg := Config{SrcPaths: []string{dir}, DstPath: filepath.Join(dir, "..", "out"),
		Ratio: 1, Quality: 80, Workers: 1, EnableImage: true,
		EnabledExts: map[string]bool{".jpg": true}}
	if err := cfg.validate(); err != nil {
		t.Fatal(err)
	}
	if !cfg.extAllowed(".jpg") || !cfg.extAllowed(".jpeg") {
		t.Fatalf("别名未展开: EnabledExts=%v", cfg.EnabledExts)
	}
	// 显式关闭的别名不应被展开覆盖。
	cfg2 := Config{SrcPaths: []string{dir}, DstPath: filepath.Join(dir, "..", "out2"),
		Ratio: 1, Quality: 80, Workers: 1, EnableImage: true,
		EnabledExts: map[string]bool{".jpg": true, ".jpeg": false}}
	if err := cfg2.validate(); err != nil {
		t.Fatal(err)
	}
	if cfg2.extAllowed(".jpeg") {
		t.Fatal("显式关闭的 .jpeg 不应被展开为允许")
	}
}

// 不同目录下的同名文件必须规划出不同目标，避免执行时相互覆盖。
func TestPlanMovesNoTargetCollision(t *testing.T) {
	date := time.Date(2024, 3, 15, 0, 0, 0, 0, time.Local)
	items := []PhotoItem{
		{Path: filepath.Join("a", "IMG.jpg"), ResolvedDate: date, DateSource: "EXIF"},
		{Path: filepath.Join("b", "IMG.jpg"), ResolvedDate: date, DateSource: "EXIF"},
	}
	plan := PlanMoves(items, "dest", "2026-01", false)
	if len(plan) != 2 || plan[0].Target == plan[1].Target {
		t.Fatalf("目标冲突: %+v", plan)
	}
}

// 重复组号和“保留项”标记：每组第一张要带组号但不是重复项。
func TestDedupeMarksWholeGroup(t *testing.T) {
	dir := t.TempDir()
	p1 := filepath.Join(dir, "a.jpg")
	p2 := filepath.Join(dir, "b.jpg")
	writeTestImage(t, p1)
	writeTestImage(t, p2)
	items := []PhotoItem{{Path: p1}, {Path: p2}}
	if groups := ComputeHashes(items, nil); groups != 1 {
		t.Fatalf("重复组数 = %d，期望 1", groups)
	}
	if items[0].DupGroup != 1 || items[1].DupGroup != 1 {
		t.Fatalf("组号 = %d/%d，期望 1/1", items[0].DupGroup, items[1].DupGroup)
	}
	if items[0].IsDuplicate || !items[1].IsDuplicate {
		t.Fatal("应保留第一张，标记第二张为重复")
	}
}

// 体积唯一的文件不可能重复，应该被直接跳过（不读盘、不参与分组）；
// 体积相同但内容不同的文件仍要按哈希区分。
func TestComputeHashesSizePrefilter(t *testing.T) {
	dir := t.TempDir()
	same := []byte("0123456789")
	p1 := filepath.Join(dir, "a.jpg")
	p2 := filepath.Join(dir, "b.jpg")
	p3 := filepath.Join(dir, "c.jpg")
	p4 := filepath.Join(dir, "d.jpg")
	if err := os.WriteFile(p1, same, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p2, same, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p3, []byte("012345678X"), 0644); err != nil { // 同体积，内容不同
		t.Fatal(err)
	}
	if err := os.WriteFile(p4, []byte("unique-size"), 0644); err != nil { // 体积唯一
		t.Fatal(err)
	}

	items := []PhotoItem{
		{Path: p1, Size: int64(len(same))},
		{Path: p2, Size: int64(len(same))},
		{Path: p3, Size: int64(len(same))},
		{Path: p4, Size: int64(len("unique-size"))},
	}
	if groups := ComputeHashes(items, nil); groups != 1 {
		t.Fatalf("重复组数 = %d，期望 1", groups)
	}
	if items[3].SHA256 != "" {
		t.Error("体积唯一的文件不应被读取计算哈希")
	}
	if items[0].IsDuplicate || !items[1].IsDuplicate {
		t.Fatal("同内容的两张应保留第一张")
	}
	if items[2].IsDuplicate {
		t.Fatal("同体积但内容不同，不应判为重复")
	}
	if got := GroupDuplicates(items); len(got) != 1 || len(got[0]) != 2 {
		t.Fatalf("重复分组 = %v，期望 1 组 2 张", got)
	}
}

// 内联后的页面只能包含一份 DOM；两种模式的输入输出各自独立，id 不能重名。
func TestBuildFullHTMLNoDuplicateIDs(t *testing.T) {
	html := buildFullHTML()
	for _, id := range []string{
		`id="srcPath"`, `id="compressDst"`, `id="btnBrowseCompressDst"`,
		`id="sorterSrc"`, `id="sorterDst"`, `id="btnSorterBrowseDst"`,
		`id="btnStart"`, `id="btnOrganize"`,
	} {
		if n := strings.Count(html, id); n != 1 {
			t.Errorf("%s 出现 %d 次，期望 1", id, n)
		}
	}
	if strings.Contains(html, `id="dstPath"`) {
		t.Error("旧的共用输出目录 dstPath 应已拆分为 compressDst / sorterDst")
	}
	if strings.Contains(html, `<script src="app.js"></script>`) || strings.Contains(html, `<link rel="stylesheet"`) {
		t.Fatal("外部 CSS/JS 引用未被内联")
	}
	if !strings.Contains(html, "function collectConfig()") {
		t.Fatal("内联 JS 缺失")
	}
}

// 滑块初始化脚本中，数值和带单位的标签必须分别作为 JS 字符串注入。
func TestSliderSetupJS(t *testing.T) {
	js, ok := sliderSetupJS("ratioSlider", "ratioVal", "50", "50%")
	if !ok {
		t.Fatal("纯数字值应被接受")
	}
	if strings.Contains(js, "s.value=50%") || !strings.Contains(js, "s.value=50;") {
		t.Fatalf("生成了非法 JS: %s", js)
	}
	if !strings.Contains(js, `"50%"`) {
		t.Fatalf("标签未单独注入: %s", js)
	}
	if _, ok := sliderSetupJS("x", "y", "50%", "50%"); ok {
		t.Fatal("非数字值应被拒绝")
	}
}

// 工具状态脚本必须按最终生效路径计算，不能只看自动检测结果。
func TestToolStatusJS(t *testing.T) {
	empty := ""
	manual := `C:\Tools\ffmpeg.exe`

	missing := toolStatusJS("ffmpeg", &empty, true)
	if !strings.Contains(missing, `"缺失"`) || !strings.Contains(missing, `'tool-status '+`) {
		t.Fatalf("必填工具为空应显示缺失: %s", missing)
	}
	if !strings.Contains(missing, `"var(--danger)"`) {
		t.Fatalf("缺失状态应使用危险色: %s", missing)
	}

	ok := toolStatusJS("ffmpeg", &manual, true)
	if !strings.Contains(ok, `"可用"`) || !strings.Contains(ok, `"ok"`) {
		t.Fatalf("手动路径应显示可用: %s", ok)
	}

	optional := toolStatusJS("dcraw", &empty, false)
	if !strings.Contains(optional, `"可选"`) || strings.Contains(optional, `"缺失"`) {
		t.Fatalf("可选工具为空应显示可选: %s", optional)
	}
}

// 自动检测合并脚本必须保留用户手动指定的路径，并按最终路径刷新状态。
func TestMergeDetectedToolJSPreservesManualPath(t *testing.T) {
	js := mergeDetectedToolJS("ffmpeg", "", true)
	if !strings.Contains(js, `el.dataset.auto==='0' && el.value!==''`) {
		t.Fatalf("未识别手动路径: %s", js)
	}
	if !strings.Contains(js, `var path=manual ? el.value :`) {
		t.Fatalf("手动路径未生效: %s", js)
	}
	// 自动检测为空时，状态脚本必须动态判断（不能写死“缺失”）。
	if !strings.Contains(js, `if(path){`) || !strings.Contains(js, `"缺失"`) {
		t.Fatalf("状态未随最终路径计算: %s", js)
	}
}

// Windows 路径注入 JS 时必须正确转义反斜杠与引号。
func TestJSStrEscapesWindowsPath(t *testing.T) {
	got := jsStr(`C:\Tools\ffmpeg.exe`)
	want := `"C:\\Tools\\ffmpeg.exe"`
	if got != want {
		t.Fatalf("jsStr = %q, want %q", got, want)
	}
}

// 自动/手动标记的前后端约定必须一致：'1'=自动，'0'=手动。
func TestToolPathJSAutoFlag(t *testing.T) {
	auto := toolPathJS("ffmpeg", `C:\Tools\ffmpeg.exe`, true)
	if !strings.Contains(auto, `el.dataset.auto="1"`) {
		t.Fatalf("自动检测应标记 '1'（前端按此判断）: %s", auto)
	}
	manual := toolPathJS("ffmpeg", `C:\Tools\ffmpeg.exe`, false)
	if !strings.Contains(manual, `el.dataset.auto="0"`) {
		t.Fatalf("手动指定应标记 '0': %s", manual)
	}
	data, err := os.ReadFile(filepath.Join("ui", "app.js"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `el.dataset.auto === '1'`) {
		t.Fatal("前端自动标记约定已变化，请同步 Go 侧 toolPathJS")
	}
}

func TestAvoidSelfOverwrite(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "a.jpg")
	if got := avoidSelfOverwrite(src, src); got != filepath.Join(dir, "a_compressed.jpg") {
		t.Fatalf("同路径应加后缀，得到 %q", got)
	}
	other := filepath.Join(dir, "b.jpg")
	if got := avoidSelfOverwrite(other, src); got != other {
		t.Fatalf("不同路径不应改名，得到 %q", got)
	}
	// 大小写不同也算同一个文件（Windows）。
	upper := filepath.Join(dir, "A.JPG")
	if got := avoidSelfOverwrite(upper, src); got != filepath.Join(dir, "A_compressed.JPG") {
		t.Fatalf("大小写不同也应视为同一文件，得到 %q", got)
	}
}

// 输出目录恰好是源文件所在目录时，绝不能把源文件本身写掉。
func TestCompressDoesNotOverwriteSourceFile(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "only.jpg")
	writeTestImage(t, src)
	before, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}

	cfg := Config{SrcPaths: []string{src}, DstPath: dir, Ratio: 0.5, Quality: 60,
		Workers: 1, Overwrite: true, EnableImage: true}
	if err := cfg.validate(); err != nil {
		t.Fatal(err)
	}
	rep := &testReporter{}
	if err := compressImage(context.Background(), cfg, rep); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatal("源文件被覆盖了")
	}
	if _, err := os.Stat(filepath.Join(dir, "only_compressed.jpg")); err != nil {
		t.Fatalf("没有生成带 _compressed 的输出: %v", err)
	}
}

// Windows 路径大小写不敏感：嵌套校验必须能识别出“大小写不同的同一个目录”。
func TestPathsNestedCaseInsensitive(t *testing.T) {
	parent := `D:/Photos`
	if !pathsNested(parent, `d:/photos/out`) {
		t.Fatal("大小写不同的嵌套目录未被识别")
	}
	if pathsNested(parent, `D:/Photos2/out`) {
		t.Fatal("前缀相同但不是子目录，误判为嵌套")
	}
	if !pathsNested(parent, parent) {
		t.Fatal("同一目录应视为嵌套")
	}
}

// 源路径回填脚本必须让 dataset.paths 保持合法 JSON：Windows 路径全是反斜杠，
// 转义错一层就会变成 ["D:/photos"]，JSON.parse 直接失败（表现为源路径“看着有、实际为空”）。
func TestSourcesJSParsesBack(t *testing.T) {
	paths := []string{`D:/photos/2024`, `E:/a"b/c.jpg`}
	js := sourcesJS(paths)

	const marker = "el.dataset.paths="
	i := strings.Index(js, marker)
	if i < 0 {
		t.Fatalf("脚本里找不到 dataset.paths: %s", js)
	}
	lit := strings.TrimSuffix(js[i+len(marker):], "; }")
	// jsStr 产出的是 JSON 字符串字面量，与 Go 的双引号字面量语义一致。
	decoded, err := strconv.Unquote(lit)
	if err != nil {
		t.Fatalf("字面量无法还原: %v (%s)", err, lit)
	}
	var got []string
	if err := json.Unmarshal([]byte(decoded), &got); err != nil {
		t.Fatalf("还原后的 JSON 无法解析: %v (%q)", err, decoded)
	}
	if len(got) != len(paths) {
		t.Fatalf("路径数 = %d，期望 %d", len(got), len(paths))
	}
	for i := range paths {
		if got[i] != paths[i] {
			t.Fatalf("第 %d 条路径 = %q，期望 %q", i, got[i], paths[i])
		}
	}
}

// 嵌套量词正则应被 validate 拒绝，避免灾难性回溯。
func TestValidateRejectsDangerousRegex(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(t.TempDir(), "out")
	base := Config{SrcPaths: []string{dir}, DstPath: out, Ratio: 1, Quality: 80, Workers: 1, EnableImage: true}
	// 嵌套量词：(a+)+ 是经典的 ReDoS 模式
	bad := base
	bad.ExcludePatterns = []string{"/(a+)+/"}
	if err := bad.validate(); err == nil {
		t.Fatal("嵌套量词正则应被拒绝")
	}
	// 正常正则不应被拒绝
	ok := base
	ok.ExcludePatterns = []string{"/^cache_/"}
	if err := ok.validate(); err != nil {
		t.Fatalf("正常正则不应被拒绝: %v", err)
	}
}

// 无效 VideoPreset 应被 validate 拒绝。
func TestValidateVideoPreset(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(t.TempDir(), "out")
	base := Config{SrcPaths: []string{dir}, DstPath: out, Ratio: 1, Quality: 80, Workers: 1, EnableImage: true}
	// 无效 preset
	bad := base
	bad.VideoPreset = "ultrafast"
	bad.EnableVideo = true
	if err := bad.validate(); err != nil {
		t.Fatalf("ultrafast 是有效 preset: %v", err)
	}
	invalid := base
	invalid.VideoPreset = "invalid_preset"
	invalid.EnableVideo = true
	if err := invalid.validate(); err == nil {
		t.Fatal("无效 preset 应被拒绝")
	}
}

// 界面提交的是 camelCase 字段名，Go 结构体是 PascalCase：json 忽略大小写匹配。
// 这条用例把四类大小的映射钉住，改名后不会静默丢配置。
func TestConfigWirePerKindSizes(t *testing.T) {
	js := `{"enableImage":true,` +
		`"imageMinSize":1048576,"imageMaxSize":20971520,` +
		`"rawMinSize":2,"rawMaxSize":3,` +
		`"videoMinSize":4,"videoMaxSize":5,` +
		`"audioMinSize":6,"audioMaxSize":7}`
	var w configWire
	if err := json.Unmarshal([]byte(js), &w); err != nil {
		t.Fatal(err)
	}
	c := w.toConfig()
	if c.ImageMinSize != 1<<20 || c.ImageMaxSize != 20<<20 {
		t.Fatalf("图片大小 = %d..%d", c.ImageMinSize, c.ImageMaxSize)
	}
	if c.RawMinSize != 2 || c.RawMaxSize != 3 {
		t.Fatalf("RAW 大小 = %d..%d", c.RawMinSize, c.RawMaxSize)
	}
	if c.VideoMinSize != 4 || c.VideoMaxSize != 5 {
		t.Fatalf("视频大小 = %d..%d", c.VideoMinSize, c.VideoMaxSize)
	}
	if c.AudioMinSize != 6 || c.AudioMaxSize != 7 {
		t.Fatalf("音频大小 = %d..%d", c.AudioMinSize, c.AudioMaxSize)
	}
}

// 上下限填反或为负数时，报错要指明是哪个类型，别只说“文件大小”。
func TestValidatePerKindSizeRange(t *testing.T) {
	base := Config{
		SrcPaths: []string{t.TempDir()}, DstPath: filepath.Join(t.TempDir(), "out"),
		Ratio: 1, Quality: 80, Workers: 1, EnableImage: true,
	}
	bad := base
	bad.ImageMinSize, bad.ImageMaxSize = 10, 5
	if err := bad.validate(); err == nil || !strings.Contains(err.Error(), "图片") {
		t.Fatalf("应报图片大小区间错误，实际 %v", err)
	}
	neg := base
	neg.AudioMinSize = -1
	if err := neg.validate(); err == nil || !strings.Contains(err.Error(), "音频") {
		t.Fatalf("应报音频负数错误，实际 %v", err)
	}
	ok := base
	ok.ImageMinSize, ok.ImageMaxSize = 5, 10
	if err := ok.validate(); err != nil {
		t.Fatalf("合法区间被拒: %v", err)
	}
}

// 设置的键名必须按模式分开存：压缩走 compress_dst，整理走 sorter_dst。
// 两个输入框各自独立，才能保证切换模式时不互相覆盖。
func TestSettingsKeysSplitByMode(t *testing.T) {
	html := buildFullHTML()
	for _, key := range []string{"kv('compress_dst'", "kv('sorter_dst'"} {
		if !strings.Contains(html, key) {
			t.Errorf("设置里缺少分模式的输出目录键：%s", key)
		}
	}
	if strings.Contains(html, "kv('dst'") {
		t.Error("仍在写旧的共用 dst 键，压缩与整理会互相覆盖")
	}
}

// 元数据的三个开关必须同时出现在界面、提交配置与 settings.ini 里，
// 少一处就会出现“勾了但不生效”或“重启后勾选丢失”。
func TestMetaOptionWiring(t *testing.T) {
	html := buildFullHTML()
	for _, want := range []string{
		`id="chkKeepShootInfo"`, `id="chkKeepFileTimes"`, `id="chkShootTimeFix"`,
		"keepShootInfo:", "keepFileTimes:", "useShootTime:",
		"kv('meta_shoot_info'", "kv('meta_file_times'", "kv('meta_shoot_fix'",
	} {
		if !strings.Contains(html, want) {
			t.Errorf("缺少 %s", want)
		}
	}
}
