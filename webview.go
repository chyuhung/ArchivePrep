//go:build windows

package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/moxcomic/go-webview"
	_ "github.com/moxcomic/go-webview/embedded"
)

//go:embed ui/index.html
var indexHTML string

//go:embed ui/style.css
var styleCSS string

//go:embed ui/app.js
var appJS string

// webviewReporter 将处理结果推送到前端 JS。
type webviewReporter struct {
	w    webview.WebView
	mu   sync.Mutex
	total int
	ok, skipped, failed int
}

func (r *webviewReporter) OnStart(total int) {
	r.total = total
	r.eval(fmt.Sprintf("setProgress(0, '共 %d 个文件待处理')", total))
	if total == 0 {
		r.eval("appendLog('未找到可处理的文件', 'warn')")
	}
}

func (r *webviewReporter) OnResult(done, total int, res jobResult) {
	r.mu.Lock()
	switch {
	case res.err != nil:
		r.failed++
		r.eval(fmt.Sprintf("appendLog('错误: %s: %v', 'error')", res.src, res.err))
	case res.skipped:
		r.skipped++
	default:
		r.ok++
		line := fmt.Sprintf("完成: %s -> %s", res.src, res.dst)
		if res.note != "" {
			line += "  [" + res.note + "]"
		}
		r.eval("appendLog('" + jsEscape(line) + "', 'success')")
	}
	pct := 0
	if total > 0 {
		pct = done * 100 / total
	}
	r.mu.Unlock()
	r.eval(fmt.Sprintf("setProgress(%d, '%d%% (%d/%d)  成功 %d 跳过 %d 失败 %d')", pct, pct, done, total, r.ok, r.skipped, r.failed))
}

func (r *webviewReporter) OnFileProgress(src string, pct float64) {
	r.eval(fmt.Sprintf("setProgress(%.0f, '处理中：%s（%.0f%%）')", pct, filepath.Base(src), pct))
}

func (r *webviewReporter) OnFinish(stats Stats) {
	if stats.Total == 0 {
		return
	}
	if stats.RawFull+stats.RawPreview > 0 {
		r.eval(fmt.Sprintf("appendLog('RAW：全解码 %d 个，内嵌预览 %d 个（预览图分辨率较低）', 'info')", stats.RawFull, stats.RawPreview))
	}
	r.eval(fmt.Sprintf("appendLog('完成: 共 %d 个，成功 %d，跳过 %d，失败 %d，节省 %s，耗时 %s', 'success')",
		stats.Total, stats.OK, stats.Skipped, stats.Failed,
		humanBytes(stats.Saved), stats.Elapsed.Round(time.Millisecond)))
	r.eval(fmt.Sprintf("setProgress(100, '完成：成功 %d · 跳过 %d · 失败 %d · 节省 %s')",
		stats.OK, stats.Skipped, stats.Failed, humanBytes(stats.Saved)))
}

func (r *webviewReporter) eval(js string) {
	r.w.Eval(js)
}

// jsEscape 转义 JS 字符串中的特殊字符。
func jsEscape(s string) string {
	s = strings.ReplaceAll(s, "\\", "\\\\")
	s = strings.ReplaceAll(s, "'", "\\'")
	s = strings.ReplaceAll(s, "\n", "\\n")
	s = strings.ReplaceAll(s, "\r", "\\r")
	return s
}

func openURL(url string) {
	_ = exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
}

// runWebviewGUI 创建 webview 窗口并运行。
func runWebviewGUI() error {
	runtime.LockOSThread()

	// 激活应用清单：PerMonitorV2 DPI 感知（高分屏下界面保持清晰）与
	// Common Controls 6 视觉样式。必须在创建窗口前完成。
	if cleanup, err := activateManifest(); err == nil {
		defer cleanup()
	} else {
		fmt.Printf("激活应用清单失败（忽略，继续运行）: %v\n", err)
	}

	w, err := webview.New(false)
	if err != nil {
		return fmt.Errorf("创建窗口失败: %v", err)
	}
	defer w.Destroy()

	w.SetTitle(fmt.Sprintf("ArchivePrep v%s", version))
	w.SetSize(1000, 780, webview.HintNone)

	// 将 CSS 和 JS 内联到 HTML 中，避免注入时机问题
	fullHTML := "<!DOCTYPE html><html lang=\"zh-CN\"><head><meta charset=\"UTF-8\"><style>" +
		styleCSS + "</style></head><body>" +
		strings.ReplaceAll(indexHTML, `<link rel="stylesheet" href="style.css">`, "") +
		strings.ReplaceAll(indexHTML, `<script src="app.js"></script>`, "") +
		"<script>" + appJS + "</script></body></html>"

	// 绑定 Go 函数到 JS
	bindings := map[string]any{
		// 压缩模式
		"appInit":         func() { onWebviewInit(w) },
		"browseSrcDir":    func() string { return pickFolderWebview(w, "请选择源目录") },
		"browseSrcFile":   func() string { return pickFilesWebview(w, "请选择文件（可多选）") },
		"browseDst":       func() string { return pickFolderWebview(w, "请选择输出目录") },
		"clearSrc":        func() { clearSrcWebview(w) },
		"reDetect":        func() { reDetectWebview(w) },
		"openOut":         func() { openOutWebview(w) },
		"startWithConfig": func(cfgJSON string) { startWithConfigWebview(w, cfgJSON) },
		"openUrl":         func(url string) { openURL(url) },
		"onDropFiles":     func(paths []string) { onDropFilesWebview(w, paths) },
		"browseTool":      func(toolKey string) string { return browseToolWebview(w, toolKey) },
		"openOutDir":      func(dir string) { openOutDir(dir) },
		"getSrcDir":       func() string { return getSrcDir() },
		"saveSettings":    func(ini string) { saveSettings(ini) },
		// 整理模式
		"scanPhotos":     func(src string, recursive bool) string { return scanPhotosWebview(w, src, recursive) },
		"organizePhotos": func(cfgJSON string) { organizePhotosWebview(w, cfgJSON) },
		"deleteDuplicates": func(pathsJSON string) int { return deleteDuplicatesWebview(w, pathsJSON) },
		"getThumb":       func(path string) string { return getThumbWebview(w, path) },
		"getLargeThumb":  func(path string) string { return getLargeThumbWebview(w, path) },
		"openFolder":     func(path string) { openFolder(path) },
	}
	for name, fn := range bindings {
		if err := w.Bind(name, fn); err != nil {
			return fmt.Errorf("绑定 %s 失败: %v", name, err)
		}
	}

	// 设置版本号并确保 init 在 DOM 加载后调用（顶栏已移除，版本号仅在窗口标题体现）
	w.Init("window.addEventListener('DOMContentLoaded', function() { window.appInit(); });")

	// 加载 HTML
	w.SetHtml(fullHTML)

	w.Run()
	return nil
}

// jsStr 将 Go 字符串转为 JS 字符串字面量。
func jsStr(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// ===== 前端回调实现 =====

type webviewState struct {
	w         webview.WebView
	cancel    context.CancelFunc
	running   bool
	sources   []string
	thumbs    *ThumbCache
	thumbsBig *ThumbCache
	sortItems []PhotoItem
}

var wvState = &webviewState{}

func onWebviewInit(w webview.WebView) {
	w.Eval("appendLog('程序启动', 'info')")
	wvState.w = w
	wvState.thumbs = NewThumbCache(120)
	wvState.thumbsBig = NewThumbCache(480)
	// 检测工具
	detectToolsWebview(w)
	// 加载设置
	loadSettingsWebview(w)
}

func detectToolsWebview(w webview.WebView) {
	t := DiscoverTools()
	exe, _ := os.Executable()
	wd, _ := os.Getwd()
	w.Dispatch(func() {
		w.Eval(fmt.Sprintf("appendLog('程序路径: %s', 'info')", jsEscape(exe)))
		w.Eval(fmt.Sprintf("appendLog('工作目录: %s', 'info')", jsEscape(wd)))
		w.Eval(fmt.Sprintf("appendLog('检测工具: ffmpeg=%s, ffprobe=%s, dcraw=%s, magick=%s', 'info')",
			jsEscape(t.FFmpeg), jsEscape(t.FFprobe), jsEscape(t.DCraw), jsEscape(t.Magick)))
		setToolPath(w, "ffmpeg", t.FFmpeg, true, true)
		setToolPath(w, "ffprobe", t.FFprobe, false, true)
		setToolPath(w, "dcraw", t.DCraw, false, true)
		setToolPath(w, "magick", t.Magick, false, true)
		// 工具可用性变化后同步“视频/音频参数置灰”状态。
		w.Eval("window.refreshContext && window.refreshContext();")
	})
}

// setToolPath 填充工具路径并标记来源（auto=true 为自动探测，不应持久化；
// 用户手动浏览选择的路径需要持久化）。
func setToolPath(w webview.WebView, key, path string, required, auto bool) {
	statusClass := "optional"
	statusText := "可选"
	color := "var(--text-hint)"
	if path != "" {
		statusClass = "ok"
		statusText = "可用"
		color = "var(--success)"
	} else if required {
		statusClass = "missing"
		statusText = "缺失"
		color = "var(--danger)"
	}
	w.Dispatch(func() {
		w.Eval(fmt.Sprintf("var el = document.getElementById('tool_%s'); if(el){ el.value='%s'; el.dataset.auto=%t; }", key, jsEscape(path), auto))
		w.Eval(fmt.Sprintf("var s = document.getElementById('status_%s'); if(s) { s.textContent = '%s'; s.className = 'tool-status %s'; s.style.color = '%s'; }",
			key, statusText, statusClass, color))
	})
}

func loadSettingsWebview(w webview.WebView) {
	w.Dispatch(func() {
		applySettings(w, readSettingsFile())
		// 初始日志放在设置恢复之后，保证顺序可读。
		w.Eval("appendLog('提示：点击\"浏览…\"，或直接把文件/文件夹拖入窗口以选择源；\"整理照片\"页可扫描归档。', 'info')")
	})
}

// readSettingsFile 读取 settings.ini 全部内容（不存在时返回空串）。
func readSettingsFile() string {
	data, err := os.ReadFile("settings.ini")
	if err != nil {
		return ""
	}
	return string(data)
}

// splitIniLine 把 "key=value" 拆为两段；value 可含 "="。
func splitIniLine(ln string) (key, value string, ok bool) {
	parts := strings.SplitN(ln, "=", 2)
	if len(parts) != 2 {
		return "", "", false
	}
	return strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1]), true
}

// saveSettings 由前端收集全部可持久化设置并写回 settings.ini。
func saveSettings(ini string) {
	if strings.TrimSpace(ini) == "" {
		return
	}
	_ = os.WriteFile("settings.ini", []byte(ini+"\n"), 0644)
}

// setSliderVal 同步滑块取值与数值标签（值来自 ini，为纯数字，直接拼接）。
func setSliderVal(w webview.WebView, id, valId, val string) {
	w.Eval(fmt.Sprintf("var s=document.getElementById('%s'); if(s){s.value=%s; document.getElementById('%s').textContent=%s;}", id, val, valId, val))
}

// applySettings 把 settings.ini 的全部键恢复到界面（键与前端一一对应）。
func applySettings(w webview.WebView, data string) {
	for _, line := range strings.Split(data, "\n") {
		key, val, ok := splitIniLine(line)
		if !ok || key == "" || strings.HasPrefix(key, "#") {
			continue
		}
		switch key {
		case "ratio_pct":
			setSliderVal(w, "ratioSlider", "ratioVal", val+"%")
		case "quality":
			setSliderVal(w, "qualitySlider", "qualityVal", val)
		case "max":
			if val == "0" {
				w.Eval("var s=document.getElementById('maxSlider'); if(s){s.value=0; document.getElementById('maxVal').textContent='不限制';}")
			} else {
				setSliderVal(w, "maxSlider", "maxVal", val+" px")
			}
		case "video_crf":
			setSliderVal(w, "crfSlider", "crfVal", val)
		case "recursive":
			w.Eval(fmt.Sprintf("document.getElementById('chkRecursive').checked = %s == '1';", val))
		case "overwrite":
			w.Eval(fmt.Sprintf("document.getElementById('chkOverwrite').checked = %s == '1';", val))
		case "preserve_structure":
			w.Eval(fmt.Sprintf("document.getElementById('chkPreserveStructure').checked = %s == '1';", val))
		case "output_to_source":
			w.Eval(fmt.Sprintf("document.getElementById('chkOutputToSource').checked = %s == '1';", val))
		case "audio_copy":
			w.Eval(fmt.Sprintf("document.getElementById('chkAudioCopy').checked = %s == '1';", val))
		case "exclude_archive":
			w.Eval(fmt.Sprintf("document.getElementById('chkExcludeArchive').checked = %s == '1';", val))
		case "exclude_cache":
			w.Eval(fmt.Sprintf("document.getElementById('chkExcludeCache').checked = %s == '1';", val))
		case "filter_min_mb":
			w.Eval(fmt.Sprintf("document.getElementById('minSize').value = '%s';", jsEscape(val)))
		case "filter_max_mb":
			w.Eval(fmt.Sprintf("document.getElementById('maxSize').value = '%s';", jsEscape(val)))
		case "filter_name":
			w.Eval(fmt.Sprintf("document.getElementById('namePattern').value = '%s';", jsEscape(val)))
		case "filter_date_from":
			w.Eval(fmt.Sprintf("document.getElementById('dateFrom').value = '%s';", jsEscape(val)))
		case "filter_date_to":
			w.Eval(fmt.Sprintf("document.getElementById('dateTo').value = '%s';", jsEscape(val)))
		case "exclude_rules":
			w.Eval(fmt.Sprintf("document.getElementById('excludeRules').value = '%s';", jsEscape(val)))
		case "image_format":
			w.Eval(fmt.Sprintf("document.getElementById('imageFormat').value = '%s';", jsEscape(val)))
		case "audio_format":
			w.Eval(fmt.Sprintf("document.getElementById('audioFormat').value = '%s';", jsEscape(val)))
		case "audio_bitrate":
			w.Eval(fmt.Sprintf("document.getElementById('audioBitrate').value = '%s';", jsEscape(val)))
		case "sources":
			if val != "" {
				var valid []string
				for _, p := range strings.Split(val, "\n") {
					p = strings.TrimSpace(p)
					if p != "" {
						if _, err := os.Stat(p); err == nil {
							valid = append(valid, p)
						}
					}
				}
				if len(valid) > 0 {
					setSourcesWebview(w, valid)
				}
			}
		case "dst":
			if val != "" {
				w.Eval(fmt.Sprintf("document.getElementById('dstPath').value = '%s';", jsEscape(val)))
			}
		case "ffmpeg", "ffprobe", "dcraw", "magick":
			// 来自 settings.ini 的是用户手动指定路径，标记为非自动（需持久化）。
			w.Eval(fmt.Sprintf("var el=document.getElementById('tool_%s'); if(el){ el.value='%s'; el.dataset.auto='0'; }", key, jsEscape(val)))
		case "exts_image", "exts_raw", "exts_video", "exts_audio":
			kind := strings.TrimPrefix(key, "exts_")
			// 兼容 buildSettingsIni 的 "v2:" 版本前缀。
			val = strings.TrimPrefix(val, "v2:")
			for _, item := range strings.Split(val, ",") {
				item = strings.TrimSpace(item)
				if item == "" || item == "misc=0" || item == "misc=1" {
					continue // “其他”选项暂不持久化
				}
				kv := strings.SplitN(item, "=", 2)
				if len(kv) != 2 {
					continue
				}
				ext := strings.ToLower(strings.TrimSpace(kv[0]))
				if !strings.HasPrefix(ext, ".") {
					ext = "." + ext
				}
				checked := strings.TrimSpace(kv[1]) == "1"
				w.Eval(fmt.Sprintf("window.applyExtState(%s,%s,%t);", jsStr(kind), jsStr(ext), checked))
			}
		case "enable_image", "enable_raw", "enable_video", "enable_audio":
			kind := strings.TrimPrefix(key, "enable_")
			on := val == "1"
			w.Eval(fmt.Sprintf("var g=document.getElementById('ext_group_%s'); if(g){ g.classList.toggle('disabled', !%t); } window.refreshContext && window.refreshContext();", kind, on))
		case "sorter_src":
			if val != "" {
				if _, err := os.Stat(val); err == nil {
					w.Eval(fmt.Sprintf("document.getElementById('sorterSrc').value='%s';", jsEscape(val)))
				}
			}
		case "sorter_dst":
			if val != "" {
				w.Eval(fmt.Sprintf("document.getElementById('sorterDst').value='%s';", jsEscape(val)))
			}
		case "sorter_datefmt":
			w.Eval(fmt.Sprintf("document.getElementById('sorterDateFmt').value='%s';", jsEscape(val)))
		case "sorter_bytype":
			w.Eval(fmt.Sprintf("document.getElementById('sorterByType').checked = %s == '1';", val))
		case "sorter_copy":
			w.Eval(fmt.Sprintf("document.getElementById('sorterCopy').checked = %s == '1';", val))
		case "sorter_recursive":
			w.Eval(fmt.Sprintf("document.getElementById('sorterRecursive').checked = %s == '1';", val))
		}
	}
	// 恢复扩展名勾选后同步分组状态与置灰上下文。
	w.Eval("window.refreshExtGroups && window.refreshExtGroups(); window.refreshContext && window.refreshContext();")
}

func setSourcesWebview(w webview.WebView, sources []string) {
	wvState.sources = sources
	pathsJSON, _ := json.Marshal(sources)
	w.Dispatch(func() {
		w.Eval(fmt.Sprintf("document.getElementById('srcPath').value = '%s'; document.getElementById('srcPath').dataset.paths = '%s';",
			jsEscape(strings.Join(sources, "\n")), string(pathsJSON)))
	})
}

func pickFolderWebview(w webview.WebView, title string) string {
	hwnd := uintptr(w.Window())
	path, err := pickFolder(hwnd, title)
	if err != nil {
		return ""
	}
	return path
}

func pickFilesWebview(w webview.WebView, title string) string {
	hwnd := uintptr(w.Window())
	paths, err := pickFiles(hwnd, title)
	if err != nil || len(paths) == 0 {
		return ""
	}
	return strings.Join(paths, "\n")
}

func clearSrcWebview(w webview.WebView) {
	wvState.sources = nil
	w.Dispatch(func() {
		w.Eval("document.getElementById('srcPath').value = ''; document.getElementById('srcPath').dataset.paths = '[]';")
	})
}

func reDetectWebview(w webview.WebView) {
	detectToolsWebview(w)
}

func browseToolWebview(w webview.WebView, toolKey string) string {
	var title string
	switch toolKey {
	case "ffmpeg":
		title = "请选择 ffmpeg.exe"
	case "ffprobe":
		title = "请选择 ffprobe.exe"
	case "dcraw":
		title = "请选择 dcraw.exe"
	case "magick":
		title = "请选择 magick.exe（ImageMagick）"
	default:
		return ""
	}
	hwnd := uintptr(w.Window())
	path, err := pickExecutable(hwnd, title)
	if err != nil {
		return ""
	}
	setToolPath(w, toolKey, path, toolKey == "ffmpeg", false)
	return path
}

func openOutWebview(w webview.WebView) {
	// 通过 JS 读取输出目录并调用 Go
	w.Eval(`(function() {
		var toSource = document.getElementById('chkOutputToSource').checked;
		var dir = '';
		if (toSource) {
			dir = window.getSrcDir();
		} else {
			dir = document.getElementById('dstPath').value;
		}
		if (dir) window.openOutDir(dir);
	})();`)
}

// openOutDir 由 JS 调用，打开指定目录。
func openOutDir(dir string) {
	if _, err := os.Stat(dir); err != nil {
		return
	}
	openURL("file:///" + filepath.ToSlash(dir))
}

// getSrcDir 返回源目录（第一个源路径的目录部分）。
func getSrcDir() string {
	if len(wvState.sources) > 0 {
		if info, err := os.Stat(wvState.sources[0]); err == nil && info.IsDir() {
			return wvState.sources[0]
		}
		return filepath.Dir(wvState.sources[0])
	}
	return ""
}

func startWithConfigWebview(w webview.WebView, cfgJSON string) {
	if wvState.running {
		if wvState.cancel != nil {
			wvState.cancel()
		}
		return
	}

	var cfg Config
	if err := json.Unmarshal([]byte(cfgJSON), &cfg); err != nil {
		w.Eval(fmt.Sprintf("appendLog('配置解析失败: %s', 'error'); alert('配置解析失败: %s');", jsEscape(err.Error()), jsEscape(err.Error())))
		return
	}
	if err := cfg.validate(); err != nil {
		w.Eval(fmt.Sprintf("appendLog('参数错误: %s', 'error'); alert('参数错误: %s');", jsEscape(err.Error()), jsEscape(err.Error())))
		return
	}

	// 用户确认开始处理：先把当前界面设置持久化，即使随后取消也不丢失。
	w.Eval("if (window.buildSettingsIni) window.saveSettings(window.buildSettingsIni());")

	wvState.running = true
	w.Eval("document.getElementById('btnStartText').textContent = '取消'; document.getElementById('btnStart').dataset.running = 'true';")
	w.Eval("document.getElementById('btnStart').querySelector('use').setAttribute('href','#i-stop');")
	w.Eval("document.getElementById('logView').textContent = '';")
	w.Eval("setProgress(0, '正在扫描文件…');")
	w.Eval(fmt.Sprintf("document.title = 'ArchivePrep v%s — 处理中…';", version))

	ctx, cancel := context.WithCancel(context.Background())
	wvState.cancel = cancel

	rep := &webviewReporter{w: w}
	go func() {
		err := compressImage(ctx, cfg, rep)
		cancel()
		w.Eval(fmt.Sprintf("document.title = 'ArchivePrep v%s';", version))
		wvState.running = false
		w.Eval("document.getElementById('btnStartText').textContent = '开始压缩'; document.getElementById('btnStart').dataset.running = 'false';")
		w.Eval("document.getElementById('btnStart').querySelector('use').setAttribute('href','#i-play');")
		if err != nil {
			w.Eval(fmt.Sprintf("appendLog('错误: %s', 'error'); alert('处理结束，但存在错误:\\n%s');", jsEscape(err.Error()), jsEscape(err.Error())))
		} else {
			w.Eval("alert('全部处理完成。');")
		}
	}()
}

func onDropFilesWebview(w webview.WebView, paths []string) {
	if wvState.running || len(paths) == 0 {
		return
	}
	var keep []string
	for _, f := range paths {
		info, err := os.Stat(f)
		if err != nil {
			continue
		}
		if info.IsDir() || kindOf(f) != kindUnknown {
			keep = append(keep, f)
		}
	}
	if len(keep) > 0 {
		setSourcesWebview(w, keep)
	}
}

// ===== 整理模式 =====

// photoItemJSON 前端使用的照片条目（与安全序列化）。
type photoItemJSON struct {
	Path        string `json:"path"`
	Name        string `json:"name"`
	Size        int64  `json:"size"`
	SizeText    string `json:"sizeText"`
	Date        string `json:"date"`       // 归档日期（空串表示无）
	DateSource  string `json:"dateSource"` // EXIF / 创建时间 / 修改时间 / 文件名 / 无
	IsDuplicate bool   `json:"isDuplicate"`
	DupGroup    int    `json:"dupGroup"` // 重复组号（0 表示非重复）
}

func (p PhotoItem) toJSON() photoItemJSON {
	date := ""
	if !p.IsNoDate() {
		date = p.ResolvedDate.Format("2006-01-02")
	}
	return photoItemJSON{
		Path:        p.Path,
		Name:        filepath.Base(p.Path),
		Size:        p.Size,
		SizeText:    p.SizeText(),
		Date:        date,
		DateSource:  p.DateSource,
		IsDuplicate: p.IsDuplicate,
		DupGroup:    p.DupGroup,
	}
}

// scanPhotosWebview 扫描照片文件夹：EXIF/文件名多来源日期解析 + SHA-256 去重。
func scanPhotosWebview(w webview.WebView, src string, recursive bool) string {
	if src == "" {
		return "[]"
	}
	if _, err := os.Stat(src); err != nil {
		w.Eval("appendLog('源文件夹不存在：' + " + jsStr(src) + ", 'error')")
		return "[]"
	}
	items, err := ScanFolder(src, recursive)
	if err != nil {
		w.Eval("appendLog('扫描失败: " + jsEscape(err.Error()) + "', 'error')")
		return "[]"
	}
	ComputeHashes(items, nil)
	wvState.sortItems = items

	out := make([]photoItemJSON, 0, len(items))
	for _, it := range items {
		out = append(out, it.toJSON())
	}
	b, _ := json.Marshal(out)
	return string(b)
}

// organizeCfg 整理请求（前端发送）。
type organizeCfg struct {
	Dest    string   `json:"dest"`
	DateFmt string   `json:"dateFmt"`
	ByType  bool     `json:"byType"`
	Copy    bool     `json:"copy"`
	Paths   []string `json:"paths"`
}

// organizePhotosWebview 执行整理：移动/复制到 年/月 目录，重复/无日期分流。
func organizePhotosWebview(w webview.WebView, cfgJSON string) {
	if wvState.running {
		w.Eval("appendLog('已有任务进行中，请稍候', 'warn')")
		return
	}
	var cfg organizeCfg
	if err := json.Unmarshal([]byte(cfgJSON), &cfg); err != nil {
		w.Eval("appendLog('整理参数解析失败: " + jsEscape(err.Error()) + "', 'error')")
		return
	}
	if cfg.Dest == "" {
		w.Eval("appendLog('未指定输出目录', 'error')")
		return
	}
	if _, err := os.Stat(cfg.Dest); err != nil {
		if err := os.MkdirAll(cfg.Dest, 0755); err != nil {
			w.Eval("appendLog('创建输出目录失败: " + jsEscape(err.Error()) + "', 'error')")
			return
		}
	}
	// 目标不能位于源文件夹内部
	srcOf := ""
	if len(wvState.sortItems) > 0 {
		srcOf = filepath.Dir(wvState.sortItems[0].Path)
	}
	if srcOf != "" {
		if rel, err := filepath.Rel(srcOf, cfg.Dest); err == nil &&
			rel != "." && rel != ".." &&
			!strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			w.Eval("appendLog('输出目录不能在源文件夹内部', 'error')")
			return
		}
	}

	// 按路径匹配回 PhotoItem（保留哈希/重复标记）
	byPath := map[string]PhotoItem{}
	for _, it := range wvState.sortItems {
		byPath[it.Path] = it
	}
	var items []PhotoItem
	for _, p := range cfg.Paths {
		if it, ok := byPath[p]; ok {
			items = append(items, it)
		}
	}
	if len(items) == 0 {
		w.Eval("appendLog('没有可整理的照片', 'warn')")
		return
	}

	plan := PlanMoves(items, cfg.Dest, cfg.DateFmt, cfg.ByType, cfg.Copy)
	wvState.running = true
	w.Eval("document.getElementById('btnOrganizeText').textContent = '整理中…'; document.getElementById('btnOrganize').dataset.running = 'true';")
	w.Eval("setProgress(0, '正在整理…');")

	go func() {
		results := ExecuteMoves(plan, cfg.Copy, func(done, total int) {
			w.Eval(fmt.Sprintf("setProgress(%d, '整理中 %d/%d')", done*100/max(1, total), done, total))
		})
		dupGroups := GroupDuplicates(wvState.sortItems)
		reportName := fmt.Sprintf("整理报告_%s.xlsx", time.Now().Format("20060102_150405"))
		reportPath := filepath.Join(cfg.Dest, reportName)
		if err := WriteReport(results, dupGroups, len(wvState.sortItems), reportPath); err != nil {
			w.Eval("appendLog('Excel 报告生成失败: " + jsEscape(err.Error()) + "', 'warn')")
		} else {
			w.Eval("appendLog('Excel 报告已生成: " + jsEscape(reportPath) + "', 'success')")
		}
		dupMoved, noDateMoved := 0, 0
		for _, r := range results {
			if r.Item.IsDuplicate {
				dupMoved++
			}
			if r.Item.IsNoDate() {
				noDateMoved++
			}
		}
		w.Eval(fmt.Sprintf("appendLog('整理完成: %d 张（重复 %d，无日期 %d）', 'success')",
			len(results), dupMoved, noDateMoved))
		w.Eval(fmt.Sprintf("setProgress(100, '完成: %d 张已整理')", len(results)))
		wvState.running = false
		w.Eval("document.getElementById('btnOrganizeText').textContent = '开始整理'; document.getElementById('btnOrganize').dataset.running = 'false';")
		// 通知前端刷新网格（已整理的从列表移除）
		w.Eval("window.onOrganizeDone && window.onOrganizeDone();")
	}()
}

// deleteDuplicatesWebview 删除重复照片（每组保留第一张）。
func deleteDuplicatesWebview(w webview.WebView, pathsJSON string) int {
	var paths []string
	if err := json.Unmarshal([]byte(pathsJSON), &paths); err != nil {
		return 0
	}
	deleted := 0
	for _, p := range paths {
		if err := os.Remove(p); err == nil {
			deleted++
		}
	}
	// 从列表移除已删除项
	removed := map[string]bool{}
	for _, p := range paths {
		removed[p] = true
	}
	var kept []PhotoItem
	for _, it := range wvState.sortItems {
		if !removed[it.Path] {
			kept = append(kept, it)
		}
	}
	wvState.sortItems = kept
	return deleted
}

// getThumbWebview 返回缩略图 data URL（未就绪返回空串，前端轮询重试）。
func getThumbWebview(w webview.WebView, path string) string {
	wvState.thumbs.Request(path)
	return wvState.thumbs.Get(path)
}

// getLargeThumbWebview 返回大图预览 data URL（480px）。
func getLargeThumbWebview(w webview.WebView, path string) string {
	wvState.thumbsBig.Request(path)
	return wvState.thumbsBig.Get(path)
}

// openFolder 用资源管理器打开文件夹。
func openFolder(path string) {
	if path == "" {
		return
	}
	if _, err := os.Stat(path); err != nil {
		return
	}
	_ = exec.Command("explorer", path).Start()
}
