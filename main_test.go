package main

import (
	"context"
	"image/color"
	"os"
	"path/filepath"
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

	tests := []struct {
		name string
		cfg  Config
		path string
		want bool
	}{
		{"type image on", Config{EnableImage: true}, small, true},
		{"type image off", Config{}, small, false},
		{"unknown ext", Config{EnableImage: true}, note, false},
		{"min size pass", Config{EnableImage: true, MinSize: 50}, small, true},
		{"min size fail", Config{EnableImage: true, MinSize: 200}, small, false},
		{"max size pass", Config{EnableImage: true, MaxSize: 200}, small, true},
		{"max size fail", Config{EnableImage: true, MaxSize: 200}, big, false},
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
