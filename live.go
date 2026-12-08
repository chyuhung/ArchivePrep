package main

import (
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Live Photo（实况照片）：一张静态图 + 一段约 3 秒的短视频。
// iPhone 导出到 Windows 后通常是同名的一对文件（IMG_1234.HEIC + IMG_1234.MOV），
// 灯箱里把配到的视频当“实况”播放。
//
// WebView2 只保证能放 H.264/AAC 的 mp4，.mov 容器不可靠，
// 因此 mov 先用 ffmpeg 转一份缓存，按“源路径 + 大小 + 修改时间”做键，转完可复用。

var liveCompanionExts = []string{".mov", ".mp4", ".m4v"}

// findLiveCompanion 返回与 path 同名的实况视频（不存在时返回空串）。
// Windows 上 Stat 不区分大小写，因此 .MOV / .mov 都能命中。
func findLiveCompanion(path string) string {
	ext := filepath.Ext(path)
	if ext == "" {
		return ""
	}
	base := strings.TrimSuffix(path, ext)
	for _, ve := range liveCompanionExts {
		cand := base + ve
		if strings.EqualFold(cand, path) {
			continue
		}
		if fi, err := os.Stat(cand); err == nil && !fi.IsDir() && fi.Size() > 0 {
			return cand
		}
	}
	return ""
}

// liveCacheDir 返回实况转码缓存目录（与本程序的断点日志同属一个数据目录）。
func liveCacheDir() string {
	dir := filepath.Join(appDataDir(), "live")
	_ = os.MkdirAll(dir, 0755)
	return dir
}

// liveMu 让转码串行：ffmpeg 本身吃满 CPU，并发只会让每段都更慢。
var liveMu sync.Mutex

// liveDataURL 读出实况视频并转成 data URL。
// 为什么不用 file:// 直接给 <video>：界面 HTML 是通过 SetHtml 注入的，
// 文档来源不是 file://，Chromium 会以“不允许加载本地资源”拦掉 file:// 子资源。
// 走 base64 与缩略图同一条路子，最稳。
//
// 上限 48MB：实况片段一般 1~5MB，超过这个尺寸多半是误配对了整段视频，
// 与其把几十 MB 的字符串压进 JS，不如直接说清楚。
const liveDataURLMax = 48 << 20

func liveVideoFor(path string, tools Tools) (string, string, error) {
	file, note, err := liveVideoFile(path, tools)
	if err != nil {
		return "", "", err
	}
	fi, err := os.Stat(file)
	if err != nil {
		return "", "", fmt.Errorf("读取实况视频失败: %v", err)
	}
	if fi.Size() > liveDataURLMax {
		return "", "", fmt.Errorf("实况视频过大（%s），已跳过播放", humanBytes(fi.Size()))
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return "", "", fmt.Errorf("读取实况视频失败: %v", err)
	}
	return "data:video/mp4;base64," + base64.StdEncoding.EncodeToString(data), note, nil
}

// liveVideoFile 保证存在一份“浏览器能放”的 mp4，返回其本地路径。
func liveVideoFile(path string, tools Tools) (string, string, error) {
	live := findLiveCompanion(path)
	if live == "" {
		return "", "", fmt.Errorf("这张照片没有配对的实况视频")
	}
	fi, err := os.Stat(live)
	if err != nil {
		return "", "", fmt.Errorf("读取实况视频失败: %v", err)
	}
	ext := strings.ToLower(filepath.Ext(live))
	if ext == ".mp4" || ext == ".m4v" {
		// 已经是浏览器能放的容器，不需要转码。
		return live, "", nil
	}
	if !tools.HasFFmpeg() {
		return "", "", fmt.Errorf("播放实况需要 ffmpeg：要把 MOV 转成浏览器能放的 mp4")
	}

	liveMu.Lock()
	defer liveMu.Unlock()

	dst := filepath.Join(liveCacheDir(), liveCacheName(live, fi))
	if st, err := os.Stat(dst); err == nil && st.Size() > 0 {
		return dst, "", nil
	}
	tmp := dst + ".part.mp4"
	_ = os.Remove(tmp)
	cmd := exec.Command(tools.FFmpeg,
		"-y", "-v", "error", "-i", live,
		"-c:v", "libx264", "-preset", "veryfast", "-crf", "23", "-pix_fmt", "yuv420p",
		"-c:a", "aac", "-b:a", "128k",
		"-movflags", "+faststart", "-f", "mp4", tmp)
	hideConsole(cmd)
	if out, err := cmd.CombinedOutput(); err != nil {
		os.Remove(tmp)
		return "", "", fmt.Errorf("实况转码失败: %v（%s）", err, firstLine(string(out)))
	}
	if err := os.Rename(tmp, dst); err != nil {
		os.Remove(tmp)
		return "", "", fmt.Errorf("保存实况缓存失败: %v", err)
	}
	pruneLiveCache()
	return dst, "已转成可播放格式并缓存", nil
}

// liveCacheName 用源路径 + 大小 + 修改时间做键：源文件一改就自动失效，不会放到旧画面。
func liveCacheName(src string, fi os.FileInfo) string {
	key := fmt.Sprintf("%s|%d|%d", strings.ToLower(filepath.Clean(src)), fi.Size(), fi.ModTime().UnixNano())
	h := sha1.Sum([]byte(key))
	return hex.EncodeToString(h[:8]) + ".mp4"
}

// liveCacheKeep 缓存保留的段数：实况视频很小（几 MB），留 60 段足够翻很久，
// 又不会把用户的磁盘堆满。
const liveCacheKeep = 60

// pruneLiveCache 按修改时间清理过老的转码缓存（失败不影响播放）。
func pruneLiveCache() {
	dir := liveCacheDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	type item struct {
		name string
		mod  time.Time
	}
	files := make([]item, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".mp4") {
			continue
		}
		if info, err := e.Info(); err == nil {
			files = append(files, item{name: e.Name(), mod: info.ModTime()})
		}
	}
	if len(files) <= liveCacheKeep {
		return
	}
	sort.Slice(files, func(i, j int) bool { return files[i].mod.After(files[j].mod) })
	for _, f := range files[liveCacheKeep:] {
		_ = os.Remove(filepath.Join(dir, f.name))
	}
}

// firstLine 取外部程序输出的第一行，避免把整段日志塞进界面提示。
func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i > 0 {
		return s[:i]
	}
	return s
}
