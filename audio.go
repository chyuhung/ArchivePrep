package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// audioCodecs 支持的音频输出格式（扩展名，不含点）到 ffmpeg 编码器。
var audioCodecs = map[string]string{
	"mp3":  "libmp3lame",
	"m4a":  "aac",
	"aac":  "aac",
	"flac": "flac",
	"wav":  "pcm_s16le",
	"ogg":  "libvorbis",
	"opus": "libopus",
	"wma":  "wmav2",
}

// bitrateBased 标记该输出格式使用 -b:a 码率参数（无损/未压缩格式忽略码率）。
var bitrateBased = map[string]bool{
	"mp3": true, "m4a": true, "aac": true, "ogg": true, "opus": true, "wma": true,
}

// normalizeAudioFormat 规范化音频输出格式名（去点、转小写），空值返回默认 mp3。
func normalizeAudioFormat(s string) string {
	f := strings.ToLower(strings.TrimSpace(s))
	f = strings.TrimPrefix(f, ".")
	if f == "" {
		f = "mp3"
	}
	return f
}

func processAudio(ctx context.Context, srcFile, dstFile string, cfg Config, tools Tools, rep Reporter, fi os.FileInfo) jobResult {
	res := jobResult{src: srcFile, dst: dstFile}

	if !cfg.Overwrite {
		if _, err := os.Stat(dstFile); err == nil {
			res.skipped = true
			return res
		}
	}
	if !tools.HasFFmpeg() {
		res.err = errors.New("未找到 ffmpeg，无法压缩音频（请在界面中指定 ffmpeg.exe 路径）")
		return res
	}

	srcInfo := fi
	if srcInfo == nil {
		var err error
		srcInfo, err = os.Stat(srcFile)
		if err != nil {
			res.err = fmt.Errorf("读取源文件失败: %v", err)
			return res
		}
	}
	if err := os.MkdirAll(filepath.Dir(dstFile), 0755); err != nil {
		res.err = fmt.Errorf("创建输出目录失败: %v", err)
		return res
	}

	args, aerr := buildAudioArgs(cfg, srcFile, dstFile)
	if aerr != nil {
		res.err = aerr
		return res
	}

	total := probeDuration(ctx, tools.FFprobe, srcFile)

	cmd := exec.CommandContext(ctx, tools.FFmpeg, args...)
	hideConsole(cmd)

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		res.err = fmt.Errorf("ffmpeg 启动失败: %v", err)
		return res
	}
	var errBuf bytes.Buffer
	cmd.Stderr = &errBuf

	if err := cmd.Start(); err != nil {
		res.err = fmt.Errorf("ffmpeg 启动失败: %v", err)
		return res
	}

	scan := bufio.NewScanner(stdout)
	scan.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	lastPct := -1.0
	for scan.Scan() {
		key, val, ok := strings.Cut(scan.Text(), "=")
		if !ok {
			continue
		}
		if key != "out_time_ms" && key != "out_time_us" {
			continue
		}
		us, perr := strconv.ParseInt(val, 10, 64)
		if perr != nil || total <= 0 {
			continue
		}
		pct := float64(us) / 1e6 / total * 100
		if pct > 100 {
			pct = 100
		}
		if pct-lastPct >= 1 {
			lastPct = pct
			reportFileProgress(rep, srcFile, pct)
		}
	}

	if err := cmd.Wait(); err != nil {
		if ctx.Err() != nil {
			discardPartial(dstFile)
			res.err = errors.New("已取消")
			return res
		}
		msg := strings.TrimSpace(errBuf.String())
		if msg == "" {
			msg = err.Error()
		}
		discardPartial(dstFile)
		res.err = fmt.Errorf("ffmpeg 失败: %s", firstLines(msg, 4))
		return res
	}

	if dstInfo, err := os.Stat(dstFile); err == nil {
		res.saved = srcInfo.Size() - dstInfo.Size()
	}
	if err := copyMetadata(srcFile, dstFile, kindAudio, cfg); err != nil {
		reportWarn(rep, err.Error())
	}
	return res
}

// buildAudioArgs 构造把 src 转码为 dst 的 ffmpeg 参数。
func buildAudioArgs(cfg Config, src, dst string) ([]string, error) {
	format := normalizeAudioFormat(cfg.AudioFormat)
	codec, ok := audioCodecs[format]
	if !ok {
		return nil, fmt.Errorf("不支持的音频输出格式 %q（可用：%s）", cfg.AudioFormat, strings.Join(sortedExts(audioExts), " "))
	}

	args := []string{"-hide_banner", "-loglevel", "error", "-nostdin", "-y", "-i", src, "-vn", "-c:a", codec}
	if br := cfg.AudioBitrate; br > 0 && bitrateBased[format] {
		args = append(args, "-b:a", strconv.Itoa(br)+"k")
	}
	args = append(args, "-progress", "pipe:1", "-nostats")
	args = append(args, mapMetadataArgs(cfg)...)
	return append(args, dst), nil
}
