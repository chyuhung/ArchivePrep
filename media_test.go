package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/KarpelesLab/gowebp"
	"github.com/disintegration/imaging"
)

func TestKindOf(t *testing.T) {
	cases := map[string]mediaKind{
		"a.JPG":  kindImage,
		"b.jpeg": kindImage,
		"c.png":  kindImage,
		"d.tiff": kindImage,
		"x.arw":  kindRaw,
		"y.CR3":  kindRaw,
		"z.nef":  kindRaw,
		"m.mp4":  kindVideo,
		"n.AVI":  kindVideo,
		"o.mkv":  kindVideo,
		"r.mp3":  kindAudio,
		"s.M4A":  kindAudio,
		"t.flac": kindAudio,
		"u.wav":  kindAudio,
		"p.txt":  kindUnknown,
		"q":      kindUnknown,
	}
	for name, want := range cases {
		if got := kindOf(name); got != want {
			t.Errorf("kindOf(%q) = %v, want %v", name, got, want)
		}
	}
}

var tinyJPEG = []byte{0xFF, 0xD8, 0x01, 0x02, 0x03, 0xFF, 0xD9}

// buildTIFFWithPreview 构造一个含 JPEGInterchangeFormat 预览的最小 TIFF。
func buildTIFFWithPreview(preview []byte) []byte {
	const ifdOff = 8
	const ifdSize = 2 + 2*12 + 4 // count + 2 entries + next off
	jpegOff := ifdOff + ifdSize

	buf := make([]byte, jpegOff+len(preview))
	buf[0], buf[1] = 'I', 'I'
	binary.LittleEndian.PutUint16(buf[2:], 42)
	binary.LittleEndian.PutUint32(buf[4:], ifdOff)

	binary.LittleEndian.PutUint16(buf[ifdOff:], 2)
	e := ifdOff + 2
	binary.LittleEndian.PutUint16(buf[e:], 0x0201)
	binary.LittleEndian.PutUint16(buf[e+2:], 4)
	binary.LittleEndian.PutUint32(buf[e+4:], 1)
	binary.LittleEndian.PutUint32(buf[e+8:], uint32(jpegOff))
	e += 12
	binary.LittleEndian.PutUint16(buf[e:], 0x0202)
	binary.LittleEndian.PutUint16(buf[e+2:], 4)
	binary.LittleEndian.PutUint32(buf[e+4:], 1)
	binary.LittleEndian.PutUint32(buf[e+8:], uint32(len(preview)))

	copy(buf[jpegOff:], preview)
	return buf
}

func TestTiffEmbeddedJPEG(t *testing.T) {
	data := buildTIFFWithPreview(tinyJPEG)
	got := tiffEmbeddedJPEG(data)
	if len(got) != len(tinyJPEG) {
		t.Fatalf("got %d bytes, want %d", len(got), len(tinyJPEG))
	}
	for i := range got {
		if got[i] != tinyJPEG[i] {
			t.Fatalf("embedded jpeg mismatch at %d", i)
		}
	}
}

func TestTiffEmbeddedJPEGBigEndian(t *testing.T) {
	const ifdOff = 8
	const ifdSize = 2 + 12 + 4
	jpegOff := ifdOff + ifdSize
	buf := make([]byte, jpegOff+len(tinyJPEG))
	buf[0], buf[1] = 'M', 'M'
	binary.BigEndian.PutUint16(buf[2:], 42)
	binary.BigEndian.PutUint32(buf[4:], ifdOff)
	binary.BigEndian.PutUint16(buf[ifdOff:], 1)
	e := ifdOff + 2
	binary.BigEndian.PutUint16(buf[e:], 0x0201)
	binary.BigEndian.PutUint16(buf[e+2:], 4)
	binary.BigEndian.PutUint32(buf[e+4:], 1)
	binary.BigEndian.PutUint32(buf[e+8:], uint32(jpegOff))
	binary.BigEndian.PutUint16(buf[e+12:], 0xFFFF) // wrong tag intentionally ignored
	copy(buf[jpegOff:], tinyJPEG)

	// 该 IFD 没有长度标签，应返回 nil。
	if got := tiffEmbeddedJPEG(buf); got != nil {
		t.Fatalf("expected nil without length tag, got %d bytes", len(got))
	}
}

func TestScanLargestJPEG(t *testing.T) {
	small := []byte{0xFF, 0xD8, 0x00, 0xFF, 0xD9}
	large := make([]byte, 200)
	large[0], large[1] = 0xFF, 0xD8
	large[len(large)-2], large[len(large)-1] = 0xFF, 0xD9
	data := append([]byte{0x00, 0x11}, small...)
	data = append(data, []byte{0x22, 0x33}...)
	data = append(data, large...)

	got := scanLargestJPEG(data)
	if len(got) != len(large) {
		t.Fatalf("got %d bytes, want %d", len(got), len(large))
	}
}

func TestExtractEmbeddedJPEGFile(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "sample.arw")
	if err := os.WriteFile(p, buildTIFFWithPreview(tinyJPEG), 0644); err != nil {
		t.Fatal(err)
	}
	got, err := extractEmbeddedJPEG(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(tinyJPEG) {
		t.Fatalf("got %d bytes, want %d", len(got), len(tinyJPEG))
	}
}

func TestBuildFFmpegArgs(t *testing.T) {
	cfg := Config{MaxDim: 1280, VideoCRF: 20, VideoPreset: "fast"}
	args := buildFFmpegArgs(cfg, "in.avi", "out.mp4")

	if args[len(args)-1] != "out.mp4" {
		t.Fatalf("last arg = %q, want out.mp4", args[len(args)-1])
	}
	joined := ""
	for _, a := range args {
		joined += a + "\n"
	}
	for _, want := range []string{"libx264", "-crf\n20", "-preset\nfast", "scale=w=1280:h=1280", "-c:a\naac"} {
		if !contains(joined, want) {
			t.Errorf("args missing %q, got:\n%s", want, joined)
		}
	}
}

// 视频压缩时音频码率应使用 cfg.AudioBitrate 而非硬编码 128k。
func TestBuildFFmpegArgsUsesAudioBitrate(t *testing.T) {
	cfg := Config{VideoCRF: 23, AudioBitrate: 256}
	args := buildFFmpegArgs(cfg, "in.mp4", "out.mp4")
	joined := strings.Join(args, "\n")
	if !contains(joined, "-b:a\n256k") {
		t.Errorf("视频音频码率应使用 AudioBitrate=256k，got:\n%s", joined)
	}
	// 未指定码率时回退到 128k
	cfg2 := Config{VideoCRF: 23}
	args2 := buildFFmpegArgs(cfg2, "in.mp4", "out.mp4")
	joined2 := strings.Join(args2, "\n")
	if !contains(joined2, "-b:a\n128k") {
		t.Errorf("未指定码率应回退 128k，got:\n%s", joined2)
	}
}

func TestAudioCopyUnsupported(t *testing.T) {
	// 真实 ffmpeg 在不同版本/编码下的报错措辞，都应触发回退重编码。
	unsupported := []string{
		"[mp4 @ 0000021c8f4b1c00] Could not find tag for codec opus in stream #1, codec not currently supported in container",
		"[mp4 @ 000001] Could not find tag for codec flac in stream #1, codec not currently supported in container",
		// 实际 stderr 常是两行连在一起，第二行单独看并不指向容器。
		"Could not find tag for codec opus in stream #1, codec not currently supported in container\n" +
			"Could not write header for output file #0 (incorrect codec parameters ?): Invalid argument",
		"Codec opus is not supported in container mp4",
		"Unsupported codec opus in MP4",
	}
	for _, msg := range unsupported {
		if !audioCopyUnsupported(msg) {
			t.Errorf("应判定为容器不兼容，却未命中：%q", msg)
		}
	}

	// 与容器无关的失败不能被误判，否则会多做一次注定失败的编码。
	supported := []string{
		"Invalid data found when processing input",
		"Error while opening encoder for output stream #0:0 - maybe incorrect parameters such as bit_rate, rate, width or height",
		"moov atom not found",
		"No space left on device",
	}
	for _, msg := range supported {
		if audioCopyUnsupported(msg) {
			t.Errorf("不应判定为容器不兼容：%q", msg)
		}
	}
}
func TestExcludeWithoutFFmpeg(t *testing.T) {
	cfg := Config{EnableImage: true, EnableVideo: true, EnableAudio: true}
	msgs := excludeWithoutFFmpeg(&cfg, Tools{})
	if len(msgs) != 2 {
		t.Fatalf("提示条数 = %d, want 2: %v", len(msgs), msgs)
	}
	if cfg.EnableVideo || cfg.EnableAudio {
		t.Fatalf("缺 ffmpeg 时视频/音频应从本次任务剔除: %+v", cfg)
	}
	if !cfg.EnableImage {
		t.Fatal("图片类型不应受影响")
	}

	// 有 ffmpeg 时不得改动配置，也不产生提示。
	cfg2 := Config{EnableVideo: true}
	if msgs := excludeWithoutFFmpeg(&cfg2, Tools{FFmpeg: `C:\bin\ffmpeg.exe`}); len(msgs) != 0 || !cfg2.EnableVideo {
		t.Fatalf("有 ffmpeg 时不应剔除: msgs=%v cfg=%+v", msgs, cfg2)
	}
}

func TestExtAllowedMiscFallback(t *testing.T) {
	// 界面上没有“其他”复选框：内置但未单独列出的后缀，应跟随所属大类放行。
	on := Config{EnableVideo: true, EnabledExts: map[string]bool{".mp4": true}}
	for _, ext := range []string{".mxf", ".vob", ".divx", ".ogv"} {
		if !on.extAllowed(ext) {
			t.Errorf("%s 应作为「其他」跟随视频大类放行", ext)
		}
	}
	if on.extAllowed(".mp4") == false {
		t.Fatal(".mp4 已勾选，应放行")
	}
	// 具名但未勾选的后缀不能被“其他”规则带进来。
	if on.extAllowed(".mov") {
		t.Error(".mov 未勾选时不应处理")
	}
	// 大类关闭时，「其他」也要一并拦住。
	off := Config{EnableVideo: false, EnabledExts: map[string]bool{".mp4": true}}
	if off.extAllowed(".mxf") {
		t.Error("视频大类已关闭，.mxf 不应处理")
	}
	// 音频与 RAW 同样适用。
	aud := Config{EnableAudio: true, EnabledExts: map[string]bool{".mp3": true}}
	if !aud.extAllowed(".ape") {
		t.Error(".ape 应作为「其他」跟随音频大类放行")
	}
	raw := Config{EnableRaw: true, EnabledExts: map[string]bool{".arw": true}}
	if !raw.extAllowed(".x3f") {
		t.Error(".x3f 应作为「其他」跟随 RAW 大类放行")
	}
}

func TestBuildFFmpegArgsAudioCopy(t *testing.T) {
	args := buildFFmpegArgs(Config{VideoAudioCopy: true}, "in.mp4", "out.mp4")
	joined := ""
	for _, a := range args {
		joined += a + "\n"
	}
	if !contains(joined, "-c:a\ncopy") {
		t.Errorf("expected audio copy, got:\n%s", joined)
	}
}

func TestDiscoverToolsExplicitDir(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "ffmpeg.exe"), []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	tools := DiscoverTools(dir)
	if tools.FFmpeg != filepath.Join(dir, "ffmpeg.exe") {
		t.Fatalf("FFmpeg = %q, want %q", tools.FFmpeg, filepath.Join(dir, "ffmpeg.exe"))
	}
}

func TestInWindowsDir(t *testing.T) {
	root := os.Getenv("SystemRoot")
	if root == "" {
		root = `C:\Windows`
	}
	if !inWindowsDir(filepath.Join(root, "System32", "convert.exe")) {
		t.Errorf("System32\\convert.exe 应被识别为系统目录")
	}
	if inWindowsDir(filepath.Join(t.TempDir(), "convert.exe")) {
		t.Errorf("临时目录下的 convert.exe 不应被识别为系统目录")
	}
}

func TestMatchInDirCaseInsensitiveWildcard(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "FFmpeg-master-win64-gpl.EXE"), []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	got := matchInDir(dir, exeNames("ffmpeg"))
	if got == "" || !strings.EqualFold(filepath.Base(got), "FFmpeg-master-win64-gpl.EXE") {
		t.Fatalf("matchInDir = %q, want the ffmpeg-* file", got)
	}
}

func TestMatchInDirPrefersExact(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"ffmpeg-master.exe", "ffmpeg.exe", "ffmpeg-build-tools.exe"} {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("x"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	got := matchInDir(dir, exeNames("ffmpeg"))
	if filepath.Base(got) != "ffmpeg.exe" {
		t.Fatalf("matchInDir = %q, want ffmpeg.exe", got)
	}
}

func TestMatchInDirIgnoresNonExecutable(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "ffmpeg-version.txt"), []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	if got := matchInDir(dir, exeNames("ffmpeg")); got != "" {
		t.Fatalf("matchInDir = %q, want empty", got)
	}
}

func TestCollectSubdirs(t *testing.T) {
	root := t.TempDir()
	want := filepath.Join(root, "bin", "ffmpeg-9.0", "bin")
	if err := os.MkdirAll(want, 0755); err != nil {
		t.Fatal(err)
	}
	got := collectSubdirs(filepath.Join(root, "bin"), 4, 100)
	found := false
	for _, d := range got {
		if d == want {
			found = true
		}
	}
	if !found {
		t.Fatalf("collectSubdirs 未包含 %q：%v", want, got)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

func TestRawEmbeddedPreviewEndToEnd(t *testing.T) {
	var jbuf bytes.Buffer
	img := imaging.New(64, 48, color.NRGBA{R: 120, G: 180, B: 60, A: 255})
	if err := imaging.Encode(&jbuf, img, imaging.JPEG); err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	srcDir := filepath.Join(dir, "src")
	if err := os.MkdirAll(srcDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "shot.arw"), buildTIFFWithPreview(jbuf.Bytes()), 0644); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "out")

	cfg := Config{SrcPaths: []string{srcDir}, DstPath: dst, Ratio: 1, Quality: 80, MaxDim: 32, Workers: 1, Recursive: true, EnableRaw: true}
	if err := cfg.validate(); err != nil {
		t.Fatal(err)
	}
	rep := &testReporter{}
	if err := compressImage(context.Background(), cfg, rep); err != nil {
		t.Fatal(err)
	}
	if rep.stats.OK != 1 {
		t.Fatalf("ok=%d failed=%d, want 1 ok", rep.stats.OK, rep.stats.Failed)
	}
	if _, err := os.Stat(filepath.Join(dst, "shot.jpg")); err != nil {
		t.Fatalf("missing raw output: %v", err)
	}
	// 未安装 dcraw/ImageMagick 时应回退到内嵌预览，并在统计中体现。
	tools := DiscoverTools()
	if tools.DCraw == "" && tools.Magick == "" {
		if rep.stats.RawPreview != 1 || rep.stats.RawFull != 0 {
			t.Fatalf("RawPreview=%d RawFull=%d, want 1/0", rep.stats.RawPreview, rep.stats.RawFull)
		}
	}
}

func TestVideoEndToEnd(t *testing.T) {
	tools := DiscoverTools()
	if !tools.HasFFmpeg() {
		t.Skip("ffmpeg 不可用，跳过视频端到端测试")
	}

	dir := t.TempDir()
	srcDir := filepath.Join(dir, "src")
	if err := os.MkdirAll(srcDir, 0755); err != nil {
		t.Fatal(err)
	}
	in := filepath.Join(srcDir, "clip.mp4")
	gen := exec.Command(tools.FFmpeg,
		"-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "testsrc=duration=2:size=640x480:rate=15",
		"-pix_fmt", "yuv420p", in)
	hideConsole(gen)
	if out, err := gen.CombinedOutput(); err != nil {
		t.Fatalf("生成测试视频失败: %v\n%s", err, out)
	}

	dst := filepath.Join(dir, "out")
	cfg := Config{
		SrcPaths: []string{srcDir}, DstPath: dst,
		Ratio: 1, Quality: 80, MaxDim: 320, Workers: 1, Recursive: true,
		EnableVideo: true, VideoCRF: 30,
	}
	if err := cfg.validate(); err != nil {
		t.Fatal(err)
	}
	rep := &testReporter{}
	if err := compressImage(context.Background(), cfg, rep); err != nil {
		t.Fatal(err)
	}
	if rep.stats.OK != 1 {
		t.Fatalf("ok=%d failed=%d, want 1 ok (results=%v)", rep.stats.OK, rep.stats.Failed, rep.results)
	}
	fi, err := os.Stat(filepath.Join(dst, "clip.mp4"))
	if err != nil {
		t.Fatalf("missing video output: %v", err)
	}
	if fi.Size() == 0 {
		t.Fatal("video output is empty")
	}
}

// buildExifAPP1 构造只含 Orientation 标签的最小 EXIF APP1 段（小端）。
func buildExifAPP1(orient uint16) []byte {
	order := binary.LittleEndian
	tiff := make([]byte, 26)
	copy(tiff[0:2], []byte{'I', 'I'})
	order.PutUint16(tiff[2:4], 0x002A)
	order.PutUint32(tiff[4:8], 8)
	order.PutUint16(tiff[8:10], 1)
	e := 10
	order.PutUint16(tiff[e:], 0x0112)
	order.PutUint16(tiff[e+2:], 3)
	order.PutUint32(tiff[e+4:], 1)
	order.PutUint16(tiff[e+8:], orient)

	payload := append([]byte("Exif\x00\x00"), tiff...)
	seg := []byte{0xFF, 0xE1, 0, 0}
	binary.BigEndian.PutUint16(seg[2:4], uint16(len(payload)+2))
	return append(seg, payload...)
}

func TestJpegExifRoundTrip(t *testing.T) {
	seg := buildExifAPP1(6)
	jpeg := append([]byte{0xFF, 0xD8}, seg...)
	jpeg = append(jpeg, 0xFF, 0xD9)

	got := jpegExifSegment(jpeg)
	if !bytes.Equal(got, seg) {
		t.Fatalf("jpegExifSegment mismatch:\n got %x\nwant %x", got, seg)
	}

	// 二次注入应替换旧 EXIF 而不是叠加。
	dst := injectJPEGExif(jpeg, seg)
	count := 0
	for _, s := range splitSegments(dst) {
		if len(s) > 0 && s[0] == 0xFF && s[1] == 0xE1 {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("EXIF segments = %d, want 1\n%x", count, dst)
	}
}

func TestSetEXIFOrientation(t *testing.T) {
	seg := buildExifAPP1(6)
	out := setEXIFOrientation(seg, 1)
	payload := out[10:]
	if got := binary.LittleEndian.Uint16(payload[10+8:]); got != 1 {
		t.Fatalf("orientation = %d, want 1", got)
	}
	if seg[10+10+8] == out[10+10+8] && binary.LittleEndian.Uint16(seg[10+10+8:]) == 1 {
		t.Fatal("原段不应被就地修改")
	}
}

func splitSegments(jpeg []byte) [][]byte {
	var segs [][]byte
	i := 2
	for i+3 < len(jpeg) {
		if jpeg[i] != 0xFF {
			break
		}
		if jpeg[i+1] == 0xDA {
			break
		}
		l := int(binary.BigEndian.Uint16(jpeg[i+2 : i+4]))
		segs = append(segs, jpeg[i:i+2+l])
		i += 2 + l
	}
	return segs
}

func TestCompressImagePreservesMetadata(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "photo.jpg")

	var buf bytes.Buffer
	img := imaging.New(80, 60, color.NRGBA{R: 30, G: 90, B: 200, A: 255})
	if err := imaging.Encode(&buf, img, imaging.JPEG, imaging.JPEGQuality(95)); err != nil {
		t.Fatal(err)
	}
	seg := buildExifAPP1(6)
	jpeg := injectJPEGExif(buf.Bytes(), seg)
	if err := os.WriteFile(src, jpeg, 0644); err != nil {
		t.Fatal(err)
	}
	want := time.Date(2019, 5, 4, 3, 2, 1, 0, time.Local)
	if err := os.Chtimes(src, want, want); err != nil {
		t.Fatal(err)
	}

	dst := filepath.Join(dir, "out")
	cfg := Config{SrcPaths: []string{src}, DstPath: dst, Ratio: 1, Quality: 80, Workers: 1, EnableImage: true,
		KeepShootInfo: true, KeepFileTimes: true}
	if err := cfg.validate(); err != nil {
		t.Fatal(err)
	}
	if err := compressImage(context.Background(), cfg, &testReporter{}); err != nil {
		t.Fatal(err)
	}

	outPath := filepath.Join(dst, "photo.jpg")
	data, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	gotExif := jpegExifSegment(data)
	wantExif := setEXIFOrientation(seg, 1)
	if !bytes.Equal(gotExif, wantExif) {
		t.Fatalf("EXIF 未按预期复制（含方向重置）:\n got %x\nwant %x", gotExif, wantExif)
	}
	fi, err := os.Stat(outPath)
	if err != nil {
		t.Fatal(err)
	}
	if !fi.ModTime().Equal(want) {
		t.Fatalf("修改时间 = %v, want %v", fi.ModTime(), want)
	}
}

func TestBuildAudioArgs(t *testing.T) {
	args, err := buildAudioArgs(Config{AudioFormat: "mp3", AudioBitrate: 192}, "in.wav", "out.mp3")
	if err != nil {
		t.Fatal(err)
	}
	if args[len(args)-1] != "out.mp3" {
		t.Fatalf("last arg = %q, want out.mp3", args[len(args)-1])
	}
	joined := strings.Join(args, "\n")
	for _, want := range []string{"libmp3lame", "-b:a\n192k", "-vn"} {
		if !contains(joined, want) {
			t.Errorf("args missing %q, got:\n%s", want, joined)
		}
	}

	lossless, err := buildAudioArgs(Config{AudioFormat: "flac", AudioBitrate: 320}, "in.wav", "out.flac")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(lossless, "\n"), "-b:a") {
		t.Fatal("lossless flac should ignore bitrate")
	}

	if _, err := buildAudioArgs(Config{AudioFormat: "mp4"}, "a.wav", "b.mp4"); err == nil {
		t.Fatal("unsupported audio format should error")
	}

	def, err := buildAudioArgs(Config{}, "in.wav", "out.mp3")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(def, "\n"), "libmp3lame") {
		t.Fatal("empty format should default to mp3")
	}
}

func TestAudioEndToEnd(t *testing.T) {
	tools := DiscoverTools()
	if !tools.HasFFmpeg() {
		t.Skip("ffmpeg 不可用，跳过音频端到端测试")
	}

	dir := t.TempDir()
	srcDir := filepath.Join(dir, "src")
	if err := os.MkdirAll(srcDir, 0755); err != nil {
		t.Fatal(err)
	}
	in := filepath.Join(srcDir, "tone.wav")
	gen := exec.Command(tools.FFmpeg,
		"-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=1",
		in)
	hideConsole(gen)
	if out, err := gen.CombinedOutput(); err != nil {
		t.Fatalf("生成测试音频失败: %v\n%s", err, out)
	}

	dst := filepath.Join(dir, "out")
	cfg := Config{
		SrcPaths: []string{srcDir}, DstPath: dst,
		Ratio: 1, Quality: 80, Workers: 1, Recursive: true,
		EnableAudio: true, AudioFormat: "mp3", AudioBitrate: 128,
	}
	if err := cfg.validate(); err != nil {
		t.Fatal(err)
	}
	rep := &testReporter{}
	if err := compressImage(context.Background(), cfg, rep); err != nil {
		t.Fatal(err)
	}
	if rep.stats.OK != 1 {
		t.Fatalf("ok=%d failed=%d, want 1 ok", rep.stats.OK, rep.stats.Failed)
	}
	fi, err := os.Stat(filepath.Join(dst, "tone.mp3"))
	if err != nil {
		t.Fatalf("missing audio output: %v", err)
	}
	if fi.Size() == 0 {
		t.Fatal("audio output is empty")
	}
}

func TestImageFormatConversion(t *testing.T) {
	src := t.TempDir()
	writeTestImage(t, filepath.Join(src, "a.png"))
	dst := filepath.Join(t.TempDir(), "out")

	cfg := Config{SrcPaths: []string{src}, DstPath: dst, Ratio: 1, Quality: 80,
		Workers: 1, Recursive: true, EnableImage: true, ImageFormat: "jpg"}
	if err := cfg.validate(); err != nil {
		t.Fatal(err)
	}
	rep := &testReporter{}
	if err := compressImage(context.Background(), cfg, rep); err != nil {
		t.Fatal(err)
	}
	if rep.stats.OK != 1 {
		t.Fatalf("ok=%d failed=%d, want 1 ok", rep.stats.OK, rep.stats.Failed)
	}
	out := filepath.Join(dst, "a.jpg")
	if _, err := os.Stat(out); err != nil {
		t.Fatalf("missing jpg output: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dst, "a.png")); err == nil {
		t.Fatal("原 png 不应作为输出保留")
	}
	img, err := imaging.Open(out)
	if err != nil {
		t.Fatalf("打开转换输出失败: %v", err)
	}
	if b := img.Bounds(); b.Dx() != 40 || b.Dy() != 30 {
		t.Fatalf("尺寸 = %v, want 40x30", b)
	}
}

func TestImageFormatWebPOutput(t *testing.T) {
	src := t.TempDir()
	writeTestImage(t, filepath.Join(src, "a.png"))
	dst := filepath.Join(t.TempDir(), "out")

	cfg := Config{SrcPaths: []string{src}, DstPath: dst, Ratio: 1, Quality: 80,
		Workers: 1, Recursive: true, EnableImage: true, ImageFormat: "webp"}
	if err := cfg.validate(); err != nil {
		t.Fatal(err)
	}
	rep := &testReporter{}
	if err := compressImage(context.Background(), cfg, rep); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dst, "a.webp")
	fi, err := os.Stat(out)
	if err != nil {
		t.Fatalf("missing webp output: %v", err)
	}
	if fi.Size() == 0 {
		t.Fatal("webp output is empty")
	}
	// 借助已注册的 golang.org/x/image/webp 解码器读回。
	img, err := imaging.Open(out)
	if err != nil {
		t.Fatalf("解码 webp 输出失败: %v", err)
	}
	if b := img.Bounds(); b.Dx() != 40 || b.Dy() != 30 {
		t.Fatalf("尺寸 = %v, want 40x30", b)
	}
}

func TestWebPOutputFromJPEG(t *testing.T) {
	src := t.TempDir()
	writeTestImage(t, filepath.Join(src, "photo.jpg")) // JPEG 解码为 *image.YCbCr
	dst := filepath.Join(t.TempDir(), "out")

	cfg := Config{SrcPaths: []string{src}, DstPath: dst, Ratio: 1, Quality: 80,
		Workers: 1, Recursive: true, EnableImage: true, ImageFormat: "webp"}
	if err := cfg.validate(); err != nil {
		t.Fatal(err)
	}
	rep := &testReporter{}
	if err := compressImage(context.Background(), cfg, rep); err != nil {
		t.Fatal(err)
	}
	if rep.stats.OK != 1 {
		t.Fatalf("ok=%d failed=%d, want 1 ok", rep.stats.OK, rep.stats.Failed)
	}
	out := filepath.Join(dst, "photo.webp")
	if fi, err := os.Stat(out); err != nil {
		t.Fatalf("missing webp output: %v", err)
	} else if fi.Size() == 0 {
		t.Fatal("webp output is empty")
	}
	if _, err := imaging.Open(out); err != nil {
		t.Fatalf("解码 webp 输出失败: %v", err)
	}
}

func TestWebPInputConversion(t *testing.T) {
	dir := t.TempDir()
	srcDir := filepath.Join(dir, "src")
	if err := os.MkdirAll(srcDir, 0755); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := gowebp.Encode(&buf, imaging.New(24, 18, color.NRGBA{R: 20, G: 160, B: 90, A: 255}),
		&gowebp.Options{Lossy: true, Quality: 80}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "pic.webp"), buf.Bytes(), 0644); err != nil {
		t.Fatal(err)
	}

	dst := filepath.Join(dir, "out")
	cfg := Config{SrcPaths: []string{srcDir}, DstPath: dst, Ratio: 1, Quality: 80,
		Workers: 1, Recursive: true, EnableImage: true, ImageFormat: "png"}
	if err := cfg.validate(); err != nil {
		t.Fatal(err)
	}
	rep := &testReporter{}
	if err := compressImage(context.Background(), cfg, rep); err != nil {
		t.Fatal(err)
	}
	if rep.stats.OK != 1 {
		t.Fatalf("ok=%d failed=%d, want 1 ok", rep.stats.OK, rep.stats.Failed)
	}
	if _, err := os.Stat(filepath.Join(dst, "pic.png")); err != nil {
		t.Fatalf("missing png output: %v", err)
	}
}

func TestRawSavedUsesOriginalSize(t *testing.T) {
	var jbuf bytes.Buffer
	img := imaging.New(64, 48, color.NRGBA{R: 120, G: 180, B: 60, A: 255})
	if err := imaging.Encode(&jbuf, img, imaging.JPEG); err != nil {
		t.Fatal(err)
	}
	raw := buildTIFFWithPreview(jbuf.Bytes())
	raw = append(raw, make([]byte, 30000)...) // 放大原始 RAW，使“节省”非平凡

	dir := t.TempDir()
	srcDir := filepath.Join(dir, "src")
	if err := os.MkdirAll(srcDir, 0755); err != nil {
		t.Fatal(err)
	}
	rawPath := filepath.Join(srcDir, "shot.arw")
	if err := os.WriteFile(rawPath, raw, 0644); err != nil {
		t.Fatal(err)
	}
	srcFi, err := os.Stat(rawPath)
	if err != nil {
		t.Fatal(err)
	}

	dst := filepath.Join(dir, "out")
	// 指向不存在的工具，强制走“内嵌预览”路径，保证测试与是否安装 dcraw/magick 无关。
	cfg := Config{SrcPaths: []string{srcDir}, DstPath: dst, Ratio: 1, Quality: 80,
		Workers: 1, Recursive: true, EnableRaw: true,
		DCrawPath: filepath.Join(dir, "no-dcraw.exe"), MagickPath: filepath.Join(dir, "no-magick.exe")}
	if err := cfg.validate(); err != nil {
		t.Fatal(err)
	}
	rep := &testReporter{}
	if err := compressImage(context.Background(), cfg, rep); err != nil {
		t.Fatal(err)
	}
	if rep.stats.OK != 1 {
		t.Fatalf("ok=%d failed=%d, want 1 ok", rep.stats.OK, rep.stats.Failed)
	}
	outFi, err := os.Stat(filepath.Join(dst, "shot.jpg"))
	if err != nil {
		t.Fatal(err)
	}
	want := srcFi.Size() - outFi.Size()
	if rep.stats.Saved != want {
		t.Fatalf("Saved=%d, want %d（原始 RAW=%d 输出=%d）", rep.stats.Saved, want, srcFi.Size(), outFi.Size())
	}
}

// 造一个“真实形状”的 RAW：文件头 256KB 内有 IFD0 + IFD1（小缩略图），
// 大预览（>300KB）位于 256KB 之后。extractEmbeddedJPEG 应返回大预览。
func TestExtractEmbeddedJPEGPrefersLargePreview(t *testing.T) {
	const headLimit = exifReadLimit // 256KB
	big := make([]byte, 400*1024)
	big[0], big[1] = 0xFF, 0xD8
	big[len(big)-2], big[len(big)-1] = 0xFF, 0xD9
	small := tinyJPEG

	// 布局：IFD0@8, IFD1@8+2+12+4, SubIFD@..., 小图紧跟头部, 大图在 512KB 处
	ifd0 := 8
	ifd1 := ifd0 + 2 + 12 + 4
	sub := ifd1 + 2 + 2*12 + 4
	smallOff := sub + 2 + 2*12 + 4
	bigOff := 512 * 1024

	buf := make([]byte, bigOff+len(big))
	buf[0], buf[1] = 'I', 'I'
	binary.LittleEndian.PutUint16(buf[2:], 42)
	binary.LittleEndian.PutUint32(buf[4:], uint32(ifd0))

	// IFD0：1 项 SubIFDs(0x014A)，next -> IFD1
	binary.LittleEndian.PutUint16(buf[ifd0:], 1)
	e := ifd0 + 2
	binary.LittleEndian.PutUint16(buf[e:], 0x014A)
	binary.LittleEndian.PutUint16(buf[e+2:], 4) // LONG
	binary.LittleEndian.PutUint32(buf[e+4:], 1)
	binary.LittleEndian.PutUint32(buf[e+8:], uint32(sub))
	binary.LittleEndian.PutUint32(buf[ifd0+2+12:], uint32(ifd1))

	// IFD1：2 项，小缩略图（文件头内）
	binary.LittleEndian.PutUint16(buf[ifd1:], 2)
	e = ifd1 + 2
	binary.LittleEndian.PutUint16(buf[e:], 0x0201)
	binary.LittleEndian.PutUint16(buf[e+2:], 4)
	binary.LittleEndian.PutUint32(buf[e+4:], 1)
	binary.LittleEndian.PutUint32(buf[e+8:], uint32(smallOff))
	e += 12
	binary.LittleEndian.PutUint16(buf[e:], 0x0202)
	binary.LittleEndian.PutUint16(buf[e+2:], 4)
	binary.LittleEndian.PutUint32(buf[e+4:], 1)
	binary.LittleEndian.PutUint32(buf[e+8:], uint32(len(small)))
	binary.LittleEndian.PutUint32(buf[ifd1+2+2*12:], 0)
	copy(buf[smallOff:], small)

	// SubIFD：2 项，大预览（文件头之外）
	binary.LittleEndian.PutUint16(buf[sub:], 2)
	e = sub + 2
	binary.LittleEndian.PutUint16(buf[e:], 0x0201)
	binary.LittleEndian.PutUint16(buf[e+2:], 4)
	binary.LittleEndian.PutUint32(buf[e+4:], 1)
	binary.LittleEndian.PutUint32(buf[e+8:], uint32(bigOff))
	e += 12
	binary.LittleEndian.PutUint16(buf[e:], 0x0202)
	binary.LittleEndian.PutUint16(buf[e+2:], 4)
	binary.LittleEndian.PutUint32(buf[e+4:], 1)
	binary.LittleEndian.PutUint32(buf[e+8:], uint32(len(big)))
	binary.LittleEndian.PutUint32(buf[sub+2+2*12:], 0)
	copy(buf[bigOff:], big)

	p := filepath.Join(t.TempDir(), "shot.arw")
	if err := os.WriteFile(p, buf, 0644); err != nil {
		t.Fatal(err)
	}
	if smallOff >= headLimit {
		t.Fatalf("测试构造错误：缩略图不在文件头内 (%d)", smallOff)
	}
	got, err := extractEmbeddedJPEG(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(big) {
		t.Fatalf("取到的是 %d 字节的预览，期望 %d 字节的大预览（很可能拿到了 IFD1 缩略图）", len(got), len(big))
	}
}

// 竖拍照片（像素横放 + EXIF Orientation=6）压缩后：像素必须真的转正，
// 且 EXIF 方向标签重置为 1，否则用资源管理器再看又会被转一次。
func TestCompressOrientationEndToEnd(t *testing.T) {
	const w, h = 300, 150
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	quad := []color.RGBA{{255, 0, 0, 255}, {0, 200, 0, 255}, {0, 0, 255, 255}, {255, 220, 0, 255}}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			i := 0
			if x >= w/2 {
				i++
			}
			if y >= h/2 {
				i += 2
			}
			img.Set(x, y, quad[i])
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(t.TempDir(), "rot.jpg")
	if err := os.WriteFile(src, injectJPEGExif(buf.Bytes(), buildExifAPP1(6)), 0644); err != nil {
		t.Fatal(err)
	}
	if got := fileOrientation(src); got != 6 {
		t.Fatalf("源方向 = %d, want 6", got)
	}

	dst := filepath.Join(t.TempDir(), "out")
	cfg := Config{SrcPaths: []string{src}, DstPath: dst, Ratio: 1, Quality: 95,
		Workers: 1, EnableImage: true}
	if err := cfg.validate(); err != nil {
		t.Fatal(err)
	}
	if err := compressImage(context.Background(), cfg, &testReporter{}); err != nil {
		t.Fatal(err)
	}

	out := filepath.Join(dst, "rot.jpg")
	if got := fileOrientation(out); got != 1 {
		t.Fatalf("输出方向标签 = %d, want 1（应重置，避免二次旋转）", got)
	}
	got, err := imaging.Open(out, imaging.AutoOrientation(true))
	if err != nil {
		t.Fatal(err)
	}
	if b := got.Bounds(); b.Dx() != h || b.Dy() != w {
		t.Fatalf("输出尺寸 = %dx%d, want %dx%d（像素应已转正）", b.Dx(), b.Dy(), h, w)
	}
	// 顺时针 90° 后，原左上角（红）落到右上角。
	r, g, bl, _ := got.At(h-1, 0).RGBA()
	if r < 0xC000 || g > 0x4000 || bl > 0x4000 {
		t.Fatalf("右上角颜色 = (%d,%d,%d)，期望红", r>>8, g>>8, bl>>8)
	}
}

// 元数据开关要真的影响 ffmpeg：开着搬运源元数据，关掉明确清空。
func TestMapMetadataArgs(t *testing.T) {
	hasPair := func(args []string, a, b string) bool {
		for i := 0; i+1 < len(args); i++ {
			if args[i] == a && args[i+1] == b {
				return true
			}
		}
		return false
	}

	on := buildFFmpegArgs(Config{KeepShootInfo: true}, "in.mp4", "out.mp4")
	if !hasPair(on, "-map_metadata", "0") {
		t.Fatalf("开启保留时缺少 -map_metadata 0: %v", on)
	}
	off := buildFFmpegArgs(Config{}, "in.mp4", "out.mp4")
	if !hasPair(off, "-map_metadata", "-1") {
		t.Fatalf("关闭保留时应清空元数据: %v", off)
	}

	audioOn, err := buildAudioArgs(Config{AudioFormat: "mp3", KeepShootInfo: true}, "a.wav", "b.mp3")
	if err != nil {
		t.Fatal(err)
	}
	if !hasPair(audioOn, "-map_metadata", "0") {
		t.Fatalf("音频缺少 -map_metadata 0: %v", audioOn)
	}
	audioOff, err := buildAudioArgs(Config{AudioFormat: "mp3"}, "a.wav", "b.mp3")
	if err != nil {
		t.Fatal(err)
	}
	if !hasPair(audioOff, "-map_metadata", "-1") {
		t.Fatalf("音频关闭保留时应清空元数据: %v", audioOff)
	}
}
