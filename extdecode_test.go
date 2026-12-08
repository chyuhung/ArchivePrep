package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// 解码后端探测：ImageMagick 优先，其次 heif-convert，最后 ffmpeg。
func TestDetectStillDecoderPriority(t *testing.T) {
	if d := detectStillDecoder(Tools{Magick: `C:\im\magick.exe`, FFmpeg: `C:\ff\ffmpeg.exe`}); d == nil || d.kind != decoderMagick {
		t.Fatalf("有 ImageMagick 时应优先选它，实际 %+v", d)
	}
	if d := detectStillDecoder(Tools{FFmpeg: `C:\ff\ffmpeg.exe`}); d == nil || d.kind != decoderFFmpeg {
		t.Fatalf("只有 ffmpeg 时应选 ffmpeg，实际 %+v", d)
	}
}

// 没有后端时的报错必须直接告诉用户装什么，而不是抛一句“不支持该格式”。
func TestExtDecodeUnavailableHint(t *testing.T) {
	err := extDecodeUnavailable(".heic")
	if err == nil {
		t.Fatal("应返回错误")
	}
	msg := err.Error()
	for _, want := range []string{".heic", "ImageMagick", "heif-convert"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("错误文案缺少 %q: %s", want, msg)
		}
	}
}

// 端到端：用本机 ImageMagick 造一张 AVIF，再走“解码 → 缩放 → 编码 JPEG”的完整链路。
// 没有 ImageMagick（或它的构建不能写 AVIF）时跳过，不让缺少外部工具的机器红。
func TestCompressAVIFViaImageMagick(t *testing.T) {
	magick := DiscoverTools().Magick
	if magick == "" {
		t.Skip("未安装 ImageMagick，跳过外部解码用例")
	}
	work := t.TempDir()
	src := filepath.Join(work, "sample.jpg")
	writeTestImage(t, src)

	avif := filepath.Join(work, "sample.avif")
	cmd := exec.Command(magick, src, "-quality", "90", avif)
	hideConsole(cmd)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("本机 ImageMagick 不能写 AVIF：%v %s", err, out)
	}
	if fi, err := os.Stat(avif); err != nil || fi.Size() == 0 {
		t.Skip("ImageMagick 未产出 AVIF 文件")
	}

	DetectStillDecoder(Tools{Magick: magick})
	defer setStillDecoder(nil)

	img, err := decodeAnyImage(avif, true)
	if err != nil {
		t.Fatalf("AVIF 解码失败: %v", err)
	}
	if b := img.Bounds(); b.Dx() != 40 || b.Dy() != 30 {
		t.Fatalf("解码尺寸不对: %dx%d", b.Dx(), b.Dy())
	}

	out := filepath.Join(work, "out")
	cfg := Config{SrcPaths: []string{avif}, DstPath: out, Ratio: 1, Quality: 80,
		Workers: 1, EnableImage: true}
	if err := cfg.validate(); err != nil {
		t.Fatalf("AVIF 应可通过校验: %v", err)
	}
	if err := compressImage(context.Background(), cfg, nil); err != nil {
		t.Fatalf("压缩 AVIF 失败: %v", err)
	}
	dst := filepath.Join(out, "sample.jpg")
	fi, err := os.Stat(dst)
	if err != nil {
		t.Fatalf("应输出 %s: %v", dst, err)
	}
	if fi.Size() == 0 {
		t.Fatal("输出的 JPEG 是空文件")
	}
}
