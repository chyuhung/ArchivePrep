package main

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/disintegration/imaging"
)

// HEIC/HEIF/AVIF 没有可用的纯 Go 解码器：本项目 CGO 关闭，绑定 libheif/libaom
// 的 cgo 方案要求构建机装 gcc 与几套静态库，exe 也会涨十几 MB。
// 因此走“插件式”后端：把“解出首帧”这一件事交给用户已装的外部程序，
// 缩放/质量/元数据仍然走本程序原有管线，行为与 JPEG/PNG 完全一致。
//
// 探测顺序：ImageMagick（带 heic/avif delegate，最省心）→ heif-convert（专解 HEIC）
// → ffmpeg（自带 HEVC/AV1 解码器时可用）。

// extStillExts 是需要外部解码器才能读入的静态图片格式。
var extStillExts = map[string]bool{
	".heic": true, ".heif": true, ".avif": true,
}

// isExtStillPath 判断是否是“只能靠外部后端解码”的图片。
func isExtStillPath(p string) bool {
	return extStillExts[strings.ToLower(filepath.Ext(p))]
}

type stillDecoderKind int

const (
	decoderMagick stillDecoderKind = iota + 1
	decoderHeifConvert
	decoderFFmpeg
)

// stillDecoder 是一个可用的外部静态图解码后端。
type stillDecoder struct {
	kind stillDecoderKind
	name string // 展示给用户的名字
	path string // 可执行文件绝对路径
}

// stillDecodeTimeout 单张解码上限。HEIC 首帧通常 <1s，
// 超大 AVIF 在旧机器上可能要几秒，留足余量同时避免挂死。
const stillDecodeTimeout = 90 * time.Second

var (
	stillDecMu sync.RWMutex
	stillDec   *stillDecoder
)

// DetectStillDecoder 探测并记住可用的外部解码后端，返回探测结果（可能为 nil）。
// 每次构建计划时都会调用：用户在界面上指定自定义 magick 路径后立即生效。
func DetectStillDecoder(t Tools) *stillDecoder {
	d := detectStillDecoder(t)
	stillDecMu.Lock()
	stillDec = d
	stillDecMu.Unlock()
	return d
}

// detectStillDecoder 按优先级找出一个可用后端；都没有时返回 nil。
func detectStillDecoder(t Tools) *stillDecoder {
	if t.Magick != "" {
		return &stillDecoder{kind: decoderMagick, name: "ImageMagick", path: t.Magick}
	}
	dirs := append(exeDirs(), commonToolDirs()...)
	if p := findProgram(exeNames("heif-convert"), dirs); p != "" {
		return &stillDecoder{kind: decoderHeifConvert, name: "heif-convert", path: p}
	}
	if t.FFmpeg != "" {
		return &stillDecoder{kind: decoderFFmpeg, name: "ffmpeg", path: t.FFmpeg}
	}
	return nil
}

// currentStillDecoder 返回当前生效的后端（可能为 nil）。
func currentStillDecoder() *stillDecoder {
	stillDecMu.RLock()
	defer stillDecMu.RUnlock()
	return stillDec
}

// setStillDecoder 直接覆盖当前后端（测试用；传 nil 表示“这台机器没有后端”）。
func setStillDecoder(d *stillDecoder) {
	stillDecMu.Lock()
	stillDec = d
	stillDecMu.Unlock()
}

// extDecodeUnavailable 生成“没有解码后端”时的报错文案，直接告诉用户该装什么。
func extDecodeUnavailable(ext string) error {
	return fmt.Errorf("%s 需要外部解码器：安装 ImageMagick（推荐，同时支持 HEIC/AVIF）"+
		"或 heif-convert，装好后在「依赖工具」点“重新检测”", ext)
}

// decode 解出首帧。autoOrient 为 true 时按 EXIF/容器方向旋正。
func (d *stillDecoder) decode(src string, autoOrient bool) (image.Image, error) {
	ctx, cancel := context.WithTimeout(context.Background(), stillDecodeTimeout)
	defer cancel()

	switch d.kind {
	case decoderMagick:
		// [0] 只取首帧：HEIC 可能内含多张（连拍/网格），多帧写进 png:- 会得到无法解析的流。
		args := []string{src + "[0]"}
		if autoOrient {
			args = append(args, "-auto-orient")
		}
		args = append(args, "-depth", "8", "png:-")
		out, err := runCapture(ctx, d.path, "ImageMagick", args)
		if err != nil {
			return nil, err
		}
		return decodePNGBytes(out)

	case decoderFFmpeg:
		out, err := runCapture(ctx, d.path, "ffmpeg", []string{
			"-v", "error", "-i", src, "-frames:v", "1",
			"-f", "image2pipe", "-vcodec", "png", "-",
		})
		if err != nil {
			return nil, err
		}
		return decodePNGBytes(out)

	case decoderHeifConvert:
		// heif-convert 只能写文件，给它一个临时目录，读完即删。
		tmpDir, err := os.MkdirTemp("", "ap-heif")
		if err != nil {
			return nil, fmt.Errorf("创建临时目录失败: %v", err)
		}
		defer os.RemoveAll(tmpDir)
		dst := filepath.Join(tmpDir, "frame.png")
		if _, err := runCapture(ctx, d.path, "heif-convert", []string{"-q", "100", src, dst}); err != nil {
			return nil, err
		}
		f, err := os.Open(dst)
		if err != nil {
			return nil, fmt.Errorf("heif-convert 未产出图片: %v", err)
		}
		defer f.Close()
		img, _, derr := image.Decode(f)
		if derr != nil {
			return nil, fmt.Errorf("读取 heif-convert 输出失败: %v", derr)
		}
		return img, nil
	}
	return nil, fmt.Errorf("未知的解码后端")
}

// runCapture 执行外部程序并收集 stdout；失败时把 stderr 首行拼进错误，
// 避免界面只显示一个“exit status 1”而无从下手。
func runCapture(ctx context.Context, bin, label string, args []string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, bin, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	hideConsole(cmd)
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if i := strings.IndexByte(msg, '\n'); i > 0 {
			msg = msg[:i]
		}
		if msg != "" {
			return nil, fmt.Errorf("%s 解码失败: %v（%s）", label, err, msg)
		}
		return nil, fmt.Errorf("%s 解码失败: %v", label, err)
	}
	if stdout.Len() == 0 {
		return nil, fmt.Errorf("%s 没有输出图像数据", label)
	}
	return stdout.Bytes(), nil
}

// decodePNGBytes 解码外部程序输出的 PNG。
func decodePNGBytes(b []byte) (image.Image, error) {
	img, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, fmt.Errorf("外部解码器输出的图像无法解析: %v", err)
	}
	return img, nil
}

// decodeAnyImage 是图片解码的统一入口（缩略图、判重、压缩三处共用）：
// 常规格式走 imaging（快、纯 Go）；HEIC/AVIF 或 imaging 解不开时交给外部后端。
func decodeAnyImage(path string, autoOrient bool) (image.Image, error) {
	var stdErr error
	if !isExtStillPath(path) {
		img, err := imaging.Open(path, imaging.AutoOrientation(autoOrient))
		if err == nil {
			return img, nil
		}
		stdErr = err
	}
	d := currentStillDecoder()
	if d == nil {
		if stdErr != nil {
			return nil, stdErr
		}
		return nil, extDecodeUnavailable(strings.ToLower(filepath.Ext(path)))
	}
	img, err := d.decode(path, autoOrient)
	if err == nil {
		return img, nil
	}
	if stdErr != nil {
		// 两边都失败时保留标准解码的原始错误（诊断价值更高），并附上后端尝试结果。
		return nil, fmt.Errorf("%v（外部后端 %s 也失败: %v）", stdErr, d.name, err)
	}
	return nil, err
}
