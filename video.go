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
	"sync/atomic"
)

// tempOutputSeq 给并发转码的临时文件编号，避免同一目录下同名目标撞车。
var tempOutputSeq atomic.Int64

// fileProgressReporter 是 Reporter 的可选扩展：报告单个文件的处理进度（0-100）。
type fileProgressReporter interface {
	OnFileProgress(src string, pct float64)
}

func reportFileProgress(rep Reporter, src string, pct float64) {
	if r, ok := rep.(fileProgressReporter); ok {
		r.OnFileProgress(src, pct)
	}
}

// discardPartial 删除失败或取消时写了一半的输出文件。
// 必须删掉：否则下一次运行会因为它“已存在”而跳过，用户拿到的是损坏文件。
func discardPartial(dst string) {
	if dst == "" {
		return
	}
	if fi, err := os.Stat(dst); err == nil && !fi.IsDir() {
		_ = os.Remove(dst)
	}
}

func processVideo(ctx context.Context, srcFile, dstFile string, cfg Config, tools Tools, rep Reporter, fi os.FileInfo) jobResult {
	res := jobResult{src: srcFile, dst: dstFile}

	if !cfg.Overwrite {
		if _, err := os.Stat(dstFile); err == nil {
			res.skipped = true
			return res
		}
	}
	if !tools.HasFFmpeg() {
		res.err = errors.New("未找到 ffmpeg，无法压缩视频（请在界面中指定 ffmpeg.exe 路径）")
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

	// 输出先写临时文件：ffmpeg 被迫中断时不会留下“看似完成”的半截 mp4。
	out := partialMediaPath(dstFile)
	total := probeDuration(ctx, tools.FFprobe, srcFile)

	cmd := exec.CommandContext(ctx, tools.FFmpeg, buildFFmpegArgs(cfg, srcFile, out)...)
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
		if key == "out_time_ms" || key == "out_time_us" {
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
	}

	if err := cmd.Wait(); err != nil {
		if ctx.Err() != nil {
			discardPartial(out)
			res.err = errors.New("已取消")
			return res
		}
		msg := strings.TrimSpace(errBuf.String())
		if msg == "" {
			msg = err.Error()
		}
		// “音频直接复制”遇到源音频编码不被 MP4 容器支持（如 opus/flac）时，
		// 自动回退为音频重新编码，避免用户逐个文件看到失败。
		if cfg.VideoAudioCopy && audioCopyUnsupported(msg) {
			discardPartial(out)
			backup := cfg.VideoAudioCopy
			cfg.VideoAudioCopy = false
			retryArgs := buildFFmpegArgs(cfg, srcFile, out)
			cfg.VideoAudioCopy = backup

			cmd2 := exec.CommandContext(ctx, tools.FFmpeg, retryArgs...)
			hideConsole(cmd2)
			stdout2, _ := cmd2.StdoutPipe()
			var errBuf2 bytes.Buffer
			cmd2.Stderr = &errBuf2
			if err := cmd2.Start(); err != nil {
				discardPartial(out)
				res.err = fmt.Errorf("ffmpeg 重试启动失败: %v", err)
				return res
			}
			scan2 := bufio.NewScanner(stdout2)
			scan2.Buffer(make([]byte, 0, 64*1024), 1024*1024)
			for scan2.Scan() {
				if ctx.Err() != nil {
					break
				}
			}
			if err := cmd2.Wait(); err == nil {
				if err := commitMedia(out, dstFile); err != nil {
					res.err = err
					return res
				}
				if dstInfo, err := os.Stat(dstFile); err == nil {
					res.saved = srcInfo.Size() - dstInfo.Size()
				}
				if err := copyMetadata(srcFile, dstFile, kindVideo, cfg); err != nil {
					reportWarn(rep, err.Error())
				}
				res.note = "音频已重新编码（源音频编码不被 MP4 容器支持）"
				return res
			}
			discardPartial(out)
			res.err = fmt.Errorf("ffmpeg 失败: %s", firstLines(msg+"\n"+errBuf2.String(), 4))
			return res
		}
		discardPartial(out)
		res.err = fmt.Errorf("ffmpeg 失败: %s", firstLines(msg, 4))
		return res
	}

	if err := commitMedia(out, dstFile); err != nil {
		res.err = err
		return res
	}
	if dstInfo, err := os.Stat(dstFile); err == nil {
		res.saved = srcInfo.Size() - dstInfo.Size()
	}
	if err := copyMetadata(srcFile, dstFile, kindVideo, cfg); err != nil {
		reportWarn(rep, err.Error())
	}
	return res
}

// partialMediaPath 生成 ffmpeg 的临时输出路径。扩展名必须保留：
// ffmpeg 是按扩展名选容器的，去掉 .mp4 会写不出来。
func partialMediaPath(dst string) string {
	ext := filepath.Ext(dst)
	base := strings.TrimSuffix(filepath.Base(dst), ext)
	return filepath.Join(filepath.Dir(dst), fmt.Sprintf(".%s.ap-%d%s", base, tempOutputSeq.Add(1), ext))
}

// commitMedia 把临时输出原子改名为最终文件。
func commitMedia(tmp, dst string) error {
	if err := os.Rename(tmp, dst); err != nil {
		discardPartial(tmp)
		return fmt.Errorf("写入输出文件失败: %v", err)
	}
	return nil
}

// audioCopyUnsupported 判断 ffmpeg 报错是否属于「-c:a copy 的源音频装不进 MP4 容器」。
// 各版本 ffmpeg 的措辞不同，这里按关键字兜住常见几种：
//   - Could not find tag for codec opus in stream #1, codec not currently supported in container
//   - Codec ... is not supported in container mp4
//   - Unsupported codec ...
//
// 只认这几种，避免把无关的编码失败也当成容器不兼容（误判会白白多编码一次）。
func audioCopyUnsupported(msg string) bool {
	m := strings.ToLower(msg)
	for _, p := range []string{
		"is not supported",
		"not currently supported in container",
		"not supported in container",
		"could not find tag for codec",
		"unsupported codec",
	} {
		if strings.Contains(m, p) {
			return true
		}
	}
	return false
}

func buildFFmpegArgs(cfg Config, src, dst string) []string {
	args := []string{"-hide_banner", "-loglevel", "error", "-nostdin", "-y", "-i", src}

	if cfg.VideoMaxDim > 0 {
		args = append(args, "-vf",
			fmt.Sprintf("scale=w=%d:h=%d:force_original_aspect_ratio=decrease:force_divisible_by=2", cfg.VideoMaxDim, cfg.VideoMaxDim))
	}

	crf := cfg.VideoCRF
	if crf <= 0 {
		crf = 23
	}
	preset := strings.TrimSpace(cfg.VideoPreset)
	if preset == "" {
		preset = "veryfast"
	}
	args = append(args,
		"-c:v", "libx264",
		"-preset", preset,
		"-crf", strconv.Itoa(crf),
		"-pix_fmt", "yuv420p",
	)

	if cfg.VideoAudioCopy {
		args = append(args, "-c:a", "copy")
	} else {
		// 音轨固定 128k：视频里的声音不是本次要调的变量，
		// 多一个码率旋钮只会增加“这到底管谁”的解释成本。
		args = append(args, "-c:a", "aac", "-b:a", "128k")
	}

	args = append(args, "-progress", "pipe:1", "-nostats")
	args = append(args, mapMetadataArgs(cfg)...)
	return append(args, "-movflags", "+faststart", dst)
}

func probeDuration(ctx context.Context, ffprobe, src string) float64 {
	if ffprobe == "" {
		return 0
	}
	cmd := exec.CommandContext(ctx, ffprobe,
		"-v", "error",
		"-show_entries", "format=duration",
		"-of", "default=nw=1:nk=1",
		src)
	hideConsole(cmd)
	out, err := cmd.Output()
	if err != nil {
		return 0
	}
	f, err := strconv.ParseFloat(strings.TrimSpace(string(out)), 64)
	if err != nil || f <= 0 {
		return 0
	}
	return f
}

func firstLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[:n]
	}
	return strings.Join(lines, "\n")
}
