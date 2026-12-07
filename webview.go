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
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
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
	w                   webview.WebView
	mu                  sync.Mutex
	total               int
	ok, skipped, failed int
}

func (r *webviewReporter) OnStart(total int) {
	r.total = total
	r.eval(fmt.Sprintf("setProgress(0, %s)", jsStr(fmt.Sprintf("共 %d 个文件待处理", total))))
	if total == 0 {
		r.eval("appendLog('未找到可处理的文件', 'warn')")
	}
}

func (r *webviewReporter) OnWarn(msg string) {
	r.eval(fmt.Sprintf("appendLog(%s, 'warn')", jsStr(msg)))
}

func (r *webviewReporter) OnResult(done, total int, res jobResult) {
	var logExpr string
	r.mu.Lock()
	switch {
	case res.err != nil:
		r.failed++
		logExpr = fmt.Sprintf("appendLog(%s, 'error')",
			jsStr(fmt.Sprintf("错误: %s: %v", res.src, res.err)))
	case res.skipped:
		r.skipped++
		// 跳过也要留痕：否则用户只能看到“跳过 N 个”，无法知道是哪些文件、
		// 为什么没处理（最常见原因是目标已存在且未勾选覆盖）。
		logExpr = fmt.Sprintf("appendLog(%s, 'info')",
			jsStr(fmt.Sprintf("跳过: %s（输出已存在，未勾选「覆盖」）", res.src)))
	default:
		r.ok++
		line := fmt.Sprintf("完成: %s -> %s", res.src, res.dst)
		if res.note != "" {
			line += "  [" + res.note + "]"
		}
		logExpr = fmt.Sprintf("appendLog(%s, 'success')", jsStr(line))
	}
	pct := 0
	if total > 0 {
		pct = done * 100 / total
	}
	// 计数读取与递增必须在同一临界区内，避免竞态导致统计错乱。
	progressExpr := fmt.Sprintf("setProgress(%d, %s)", pct, jsStr(fmt.Sprintf(
		"%d%% (%d/%d)  成功 %d 跳过 %d 失败 %d", pct, done, total, r.ok, r.skipped, r.failed)))
	r.mu.Unlock()
	if logExpr != "" {
		r.eval(logExpr)
	}
	r.eval(progressExpr)
}

func (r *webviewReporter) OnFileProgress(src string, pct float64) {
	text := fmt.Sprintf("处理中：%s（%.0f%%）", filepath.Base(src), pct)
	r.eval(fmt.Sprintf("setProgress(%.0f, %s)", pct, jsStr(text)))
}

func (r *webviewReporter) OnFinish(stats Stats) {
	if stats.Total == 0 {
		return
	}
	if stats.RawFull+stats.RawPreview > 0 {
		text := fmt.Sprintf("RAW：全解码 %d 个，内嵌预览 %d 个（预览图分辨率较低）", stats.RawFull, stats.RawPreview)
		r.eval(fmt.Sprintf("appendLog(%s, 'info')", jsStr(text)))
	}
	text := fmt.Sprintf("完成: 共 %d 个，成功 %d，跳过 %d，失败 %d，节省 %s，耗时 %s",
		stats.Total, stats.OK, stats.Skipped, stats.Failed,
		humanBytes(stats.Saved), stats.Elapsed.Round(time.Millisecond))
	r.eval(fmt.Sprintf("appendLog(%s, 'success')", jsStr(text)))
	text = fmt.Sprintf("完成：成功 %d · 跳过 %d · 失败 %d · 节省 %s",
		stats.OK, stats.Skipped, stats.Failed, humanBytes(stats.Saved))
	r.eval(fmt.Sprintf("setProgress(100, %s)", jsStr(text)))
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

	// 将 CSS 和 JS 内联到 HTML 中，避免注入时机问题。
	fullHTML := buildFullHTML()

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
		"cancelTask":      func() { cancelCurrentTask(w) },
		"openUrl":         func(url string) { openURL(url) },
		"onDropFiles":     func(paths []string) { onDropFilesWebview(w, paths) },
		"browseTool":      func(toolKey string) string { return browseToolWebview(w, toolKey) },
		"openOutDir":      func(dir string) { openOutDir(dir) },
		"getSrcDir":       func() string { return getSrcDir() },
		"saveSettings":    func(ini string) { saveSettings(ini) },
		// 整理模式
		"scanPhotos":       func(src string, recursive bool) string { return scanPhotosWebview(w, src, recursive) },
		"organizePhotos":   func(cfgJSON string) { organizePhotosWebview(w, cfgJSON) },
		"deleteDuplicates": func(pathsJSON string) string { return deleteDuplicatesWebview(w, pathsJSON) },
		"getThumb":         func(path string) string { return getThumbWebview(w, path) },
		"getLargeThumb":    func(path string) string { return getLargeThumbWebview(w, path) },
		"openFolder":       func(path string) { openFolder(path) },
		// 日期目录格式的实时预览（用真实的日期渲染，保证与落盘一致）
		"previewDateFmt": func(pattern, date string) string { return previewDateFmt(pattern, date) },
		"inspectDateFmt": func(pattern, date string) string {
			b, _ := json.Marshal(inspectDateFmt(pattern, date))
			return string(b)
		},
	}
	for name, fn := range bindings {
		if err := w.Bind(name, fn); err != nil {
			return fmt.Errorf("绑定 %s 失败: %v", name, err)
		}
	}

	// appInit 由 ui/app.js 末尾调用一次（绑定在 SetHtml 前已完成），
	// 不要再注册 DOMContentLoaded 回调，否则初始化会执行两遍。

	// 加载 HTML
	w.SetHtml(fullHTML)

	w.Run()
	return nil
}

// buildFullHTML 把 CSS/JS 内联进 index.html。
// 必须在同一份 indexHTML 上依次替换：分别 ReplaceAll 后再相加会把整个
// 页面拼接两遍，产生大量重复 id，导致第二份界面按钮全部失效。
func buildFullHTML() string {
	s := strings.ReplaceAll(indexHTML,
		`<link rel="stylesheet" href="style.css">`, "<style>"+styleCSS+"</style>")
	return strings.ReplaceAll(s,
		`<script src="app.js"></script>`, "<script>"+appJS+"</script>")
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
	running   atomic.Bool // 界面线程与后台 goroutine 都会读写，必须是原子量
	sources   []string
	thumbs    *ThumbCache
	thumbsBig *ThumbCache
	sortItems []PhotoItem
	srcRoot   string // 最近一次扫描的根目录，用于校验输出目录不在源内
}

var wvState = &webviewState{}

func onWebviewInit(w webview.WebView) {
	w.Eval("appendLog('程序启动', 'info')")
	wvState.w = w
	wvState.thumbs = NewThumbCache(120, thumbCacheEntries)
	// 大图预览：按高分屏窗口给足边长，用高质量重采样（不是放大的缩略图）。
	wvState.thumbsBig = NewThumbCache(1600, previewCacheEntries)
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
		// 自动检测只填充非手动字段：用户已指定的路径不被覆盖，
		// 状态标记按最终生效路径计算（含手动路径），避免误判“缺失”。
		w.Eval(mergeDetectedToolJS("ffmpeg", t.FFmpeg, true))
		w.Eval(mergeDetectedToolJS("ffprobe", t.FFprobe, false))
		w.Eval(mergeDetectedToolJS("dcraw", t.DCraw, false))
		w.Eval(mergeDetectedToolJS("magick", t.Magick, false))
		// 工具可用性变化后同步“视频/音频参数置灰”状态。
		w.Eval("window.refreshContext && window.refreshContext();")
	})
}

// toolStatusJS 生成同步工具状态标记（文字 / class / 颜色）的 JS。
// path 为 nil 时由 JS 局部变量 path 决定状态，用于自动检测的合并脚本。
func toolStatusJS(key string, path *string, required bool) string {
	okText, okClass, okColor := "可用", "ok", "var(--success)"
	noneText, noneClass, noneColor := "可选", "optional", "var(--text-hint)"
	if required {
		noneText, noneClass, noneColor = "缺失", "missing", "var(--danger)"
	}
	if path == nil {
		return fmt.Sprintf("var s=document.getElementById(%s); if(s){ if(path){ s.textContent=%s; s.className='tool-status '+%s; s.style.color=%s; } else { s.textContent=%s; s.className='tool-status '+%s; s.style.color=%s; } }",
			jsStr("status_"+key), jsStr(okText), jsStr(okClass), jsStr(okColor),
			jsStr(noneText), jsStr(noneClass), jsStr(noneColor))
	}
	statusClass, statusText, color := noneClass, noneText, noneColor
	if *path != "" {
		statusClass, statusText, color = okClass, okText, okColor
	}
	return fmt.Sprintf("var s=document.getElementById(%s); if(s){s.textContent=%s; s.className='tool-status '+%s; s.style.color=%s;}",
		jsStr("status_"+key), jsStr(statusText), jsStr(statusClass), jsStr(color))
}

// toolPathJS 生成填充工具路径并标记来源的 JS。
// 约定：'1' = 自动检测，'0' = 手动指定，必须与 ui/app.js 中
// buildSettingsIni 的 el.dataset.auto === '1' 保持一致，否则自动检测的
// 路径会被当成手动路径持久化，下次启动又反过来覆盖新的检测结果。
func toolPathJS(key, path string, auto bool) string {
	flag := "0"
	if auto {
		flag = "1"
	}
	return fmt.Sprintf("var el=document.getElementById(%s); if(el){ el.value=%s; el.dataset.auto=%s; }",
		jsStr("tool_"+key), jsStr(path), jsStr(flag))
}

// setToolPath 强制填充工具路径并同步状态（用于手动浏览选择）。
func setToolPath(w webview.WebView, key, path string, required, auto bool) {
	w.Dispatch(func() {
		w.Eval(toolPathJS(key, path, auto))
		w.Eval(toolStatusJS(key, &path, required))
	})
}

// mergeDetectedToolJS 生成自动检测脚本：只填充非手动指定的字段。
// 用户手动选择的路径（dataset.auto==='0'）不会被覆盖，即使本次未检测到该工具；
// 状态标记按最终生效的路径计算，避免“已指定却显示缺失”。
func mergeDetectedToolJS(key, detected string, required bool) string {
	return fmt.Sprintf(`(function(){
		var el=document.getElementById(%s);
		var manual=!!(el && el.dataset.auto==='0' && el.value!=='');
		var path=manual ? el.value : %s;
		if(el && !manual){ el.value=path; el.dataset.auto='1'; }
		%s
	})();`, jsStr("tool_"+key), jsStr(detected), toolStatusJS(key, nil, required))
}

func loadSettingsWebview(w webview.WebView) {
	w.Dispatch(func() {
		applySettings(w, readSettingsFile())
		// 初始日志放在设置恢复之后，保证顺序可读。
		w.Eval("appendLog('提示：点击\"浏览…\"，或直接把文件/文件夹拖入窗口以选择源；\"整理照片\"页可扫描归档。', 'info')")
	})
}

// settingsPath 返回设置文件的主路径：程序所在目录。
// 之前用相对路径 "settings.ini" 依赖“工作目录”，从快捷方式或资源管理器启动时
// 工作目录可能是别处，设置就会看起来“记不住”。exe 目录不可写时下面各函数回退到工作目录。
func settingsPath() string {
	exe, err := os.Executable()
	if err != nil {
		return "settings.ini"
	}
	return filepath.Join(filepath.Dir(exe), "settings.ini")
}

// readSettingsFile 读取 settings.ini 全部内容（不存在时返回空串）。
// 先读 exe 目录，再兼容旧版放在工作目录里的那份。
func readSettingsFile() string {
	for _, p := range []string{settingsPath(), "settings.ini"} {
		if data, err := os.ReadFile(p); err == nil {
			return string(data)
		}
	}
	return ""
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
	data := []byte(ini + "\n")
	if err := os.WriteFile(settingsPath(), data, 0644); err == nil {
		return
	}
	// exe 目录只读（例如放在 Program Files）：退回工作目录，至少这次能记住。
	_ = os.WriteFile("settings.ini", data, 0644)
}

// sliderSetupJS 生成滑块初始化脚本。val 必须是纯数字，label 可带单位；
// 两者分别注入，避免生成 "s.value=50%" 这类语法错误。
func sliderSetupJS(id, valId, val, label string) (string, bool) {
	if _, err := strconv.Atoi(val); err != nil {
		return "", false
	}
	return fmt.Sprintf("var s=document.getElementById(%s); if(s){s.value=%s; var l=document.getElementById(%s); if(l) l.textContent=%s; if(window.paintSlider) window.paintSlider(s);}",
		jsStr(id), val, jsStr(valId), jsStr(label)), true
}

// setSliderVal 同步滑块取值与数值标签。
func setSliderVal(w webview.WebView, id, valId, val, label string) {
	if js, ok := sliderSetupJS(id, valId, val, label); ok {
		w.Eval(js)
	}
}

// sizeFilterInputID 把 settings.ini 里“按类型的大小过滤”键映射到界面输入框 id。
func sizeFilterInputID(key string) (string, bool) {
	switch key {
	case "filter_image_min_mb":
		return "imgMinSize", true
	case "filter_image_max_mb":
		return "imgMaxSize", true
	case "filter_raw_min_mb":
		return "rawMinSize", true
	case "filter_raw_max_mb":
		return "rawMaxSize", true
	case "filter_video_min_mb":
		return "vidMinSize", true
	case "filter_video_max_mb":
		return "vidMaxSize", true
	case "filter_audio_min_mb":
		return "audMinSize", true
	case "filter_audio_max_mb":
		return "audMaxSize", true
	}
	return "", false
}

// applySettings 把 settings.ini 的全部键恢复到界面（键与前端一一对应）。
func applySettings(w webview.WebView, data string) {
	// 输入输出按模式分开存：compress_dst / sorter_dst。旧版只有一个共用键 dst，
	// 留到最后统一迁移（谁缺就补谁），避免“先读到 dst 再被新键覆盖”的顺序问题。
	var legacyDst, compressDst, sorterDst string
	for _, line := range strings.Split(data, "\n") {
		key, val, ok := splitIniLine(line)
		if !ok || key == "" || strings.HasPrefix(key, "#") {
			continue
		}
		// 文件大小按类型各一组；旧版只有一个全局 filter_min_mb / filter_max_mb，
		// 读到时平移到四类，升级后原有设置不会突然失效。
		if id, ok := sizeFilterInputID(key); ok {
			w.Eval(fmt.Sprintf("var e=document.getElementById(%s); if(e) e.value=%s;", jsStr(id), jsStr(strings.TrimSpace(val))))
			continue
		}
		if key == "filter_min_mb" || key == "filter_max_mb" {
			suffix := "MinSize"
			if key == "filter_max_mb" {
				suffix = "MaxSize"
			}
			for _, prefix := range []string{"img", "raw", "vid", "aud"} {
				w.Eval(fmt.Sprintf("var e=document.getElementById(%s); if(e) e.value=%s;", jsStr(prefix+suffix), jsStr(strings.TrimSpace(val))))
			}
			continue
		}
		switch key {
		case "ratio_pct":
			setSliderVal(w, "ratioSlider", "ratioVal", val, val+"%")
		case "quality":
			setSliderVal(w, "qualitySlider", "qualityVal", val, val)
		case "max":
			if val == "0" {
				w.Eval("var s=document.getElementById('maxSlider'); if(s){s.value=0; var l=document.getElementById('maxVal'); if(l) l.textContent='不限制'; if(window.paintSlider) window.paintSlider(s);}")
			} else {
				setSliderVal(w, "maxSlider", "maxVal", val, val+" px")
			}
		case "video_crf":
			setSliderVal(w, "crfSlider", "crfVal", val, val)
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
		case "meta_shoot_info":
			w.Eval(fmt.Sprintf("document.getElementById('chkKeepShootInfo').checked = %s == '1';", val))
		case "meta_file_times":
			w.Eval(fmt.Sprintf("document.getElementById('chkKeepFileTimes').checked = %s == '1';", val))
		case "meta_shoot_fix":
			w.Eval(fmt.Sprintf("document.getElementById('chkShootTimeFix').checked = %s == '1';", val))
		case "exclude_archive":
			w.Eval(fmt.Sprintf("document.getElementById('chkExcludeArchive').checked = %s == '1';", val))
		case "exclude_cache":
			w.Eval(fmt.Sprintf("document.getElementById('chkExcludeCache').checked = %s == '1';", val))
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
				// 新格式用制表符分隔（Windows 路径不能含制表符）；
				// 同时兼容旧版按换行保存的 settings.ini。
				for _, p := range strings.FieldsFunc(val, func(r rune) bool {
					return r == '\t' || r == '\n' || r == '\r'
				}) {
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
			// 旧版的共用输出目录：只做迁移，不再直接写某个输入框。
			legacyDst = val
		case "compress_dst":
			compressDst = val
		case "sorter_dst":
			sorterDst = val
		case "ffmpeg", "ffprobe", "dcraw", "magick":
			// 只有手动指定的路径才覆盖自动探测结果；空值不能清空已检测到的工具，
			// 否则视频/音频参数会被错误置灰。恢复路径时必须同步状态标记，
			// 否则 refreshContext 仍按自动检测时的“缺失”判断，把参数组置灰。
			if val != "" {
				w.Eval(toolPathJS(key, val, false))
				w.Eval(toolStatusJS(key, &val, key == "ffmpeg"))
			}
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
		case "custom_image", "custom_raw", "custom_video", "custom_audio":
			kind := strings.TrimPrefix(key, "custom_")
			w.Eval(fmt.Sprintf(
				"var ci=document.querySelector('.ext-custom-input[data-kind=%s]'); if(ci){ ci.value=%s; }",
				jsStr(kind), jsStr(val)))
		case "sorter_datefmt":
			// 旧版存的是下拉框的示例值（"2026-01"），这里先归一化成占位符格式，
			// 否则“2026-01”会被当成字面目录名，所有照片都堆进同一层。
			w.Eval(fmt.Sprintf("window.setDateFmt(%s);", jsStr(normalizeDatePattern(val))))
		case "sorter_bytype":
			w.Eval(fmt.Sprintf("document.getElementById('sorterByType').checked = %s == '1';", val))
		case "sorter_copy":
			// 移动/复制是 radio 组，两个必须一起设置。
			w.Eval(fmt.Sprintf("window.setSorterCopy && window.setSorterCopy(%s == '1');", val))
		case "sorter_recursive":
			w.Eval(fmt.Sprintf("document.getElementById('sorterRecursive').checked = %s == '1';", val))
		}
	}
	// 两个输出目录分别恢复到各自的输入框；旧键 dst 只用来补空缺，
	// 升级后不会把“压缩输出”错写成“整理输出”（反之亦然）。
	if compressDst == "" {
		compressDst = legacyDst
	}
	if sorterDst == "" {
		sorterDst = legacyDst
	}
	if compressDst != "" {
		w.Eval(fmt.Sprintf("document.getElementById('compressDst').value = %s;", jsStr(compressDst)))
	}
	if sorterDst != "" {
		w.Eval(fmt.Sprintf("document.getElementById('sorterDst').value = %s;", jsStr(sorterDst)))
	}
	// 恢复扩展名勾选后同步分组状态与置灰上下文；元数据选项也要重算一次
	// （「用拍摄时间校准」依赖「保留文件时间」的勾选状态）。
	w.Eval("window.refreshExtGroups && window.refreshExtGroups(); window.refreshContext && window.refreshContext(); window.syncMetaOptions && window.syncMetaOptions();")
}

// sourcesJS 生成把源路径写回界面的脚本。
// dataset.paths 里存的是“JSON 文本”，必须用 jsStr 做字符串字面量转义：
// 直接塞进单引号里会让 JS 把 JSON 中的 \\ 还原成 \，JSON.parse 随即报
// “Bad escaped character”，表现为重启/拖入后源路径看着有、实际却是空的。
func sourcesJS(sources []string) string {
	pathsJSON, _ := json.Marshal(sources)
	return fmt.Sprintf("var el=document.getElementById('srcPath'); if(el){ el.value=%s; el.dataset.paths=%s; }",
		jsStr(strings.Join(sources, "\n")), jsStr(string(pathsJSON)))
}

func setSourcesWebview(w webview.WebView, sources []string) {
	wvState.sources = sources
	script := sourcesJS(sources)
	w.Dispatch(func() {
		w.Eval(script)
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
	w.Eval(`(async function() {
		// 两个模式各有输出目录：整理模式永远用「整理输出」，
		// 压缩模式才认「输出到源文件夹」。
		var compressMode = document.getElementById('app').dataset.mode === 'compress';
		var toSource = compressMode && document.getElementById('chkOutputToSource').checked;
		var dir = '';
		// getSrcDir 是 Go 绑定，返回 Promise，必须 await 才有值。
		if (toSource) {
			dir = await window.getSrcDir();
		}
		if (!dir) {
			dir = (compressMode ? document.getElementById('compressDst') : document.getElementById('sorterDst')).value;
		}
		if (dir) {
			window.openOutDir(dir);
		} else {
			appendLog('还没有选择' + (compressMode ? '压缩输出' : '整理输出') + '目录', 'warn');
		}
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

// configWire 是前端配置 JSON 的传输结构。Config.CustomExtKind 的键名与前端
// 不同且值类型不同（前端传 "image" 等字符串，Go 侧是 mediaKind 整数），
// 因此在此处显式转换，避免自定义扩展名静默失效。
type configWire struct {
	Config
	CustomKind map[string]string `json:"customKind"`
}

// toConfig 把传输结构转换为内部配置：前端用字符串表示媒体类型，
// 内部用 mediaKind 整数，必须显式映射。
func (w configWire) toConfig() Config {
	cfg := w.Config
	if len(w.CustomKind) > 0 {
		cfg.CustomExtKind = make(map[string]mediaKind, len(w.CustomKind))
		for ext, kindName := range w.CustomKind {
			if k := mediaKindFromKey(kindName); k != kindUnknown {
				cfg.CustomExtKind[strings.ToLower(ext)] = k
			}
		}
	}
	return cfg
}

// cancelCurrentTask 取消当前正在跑的压缩或整理任务。
// 压缩与整理共用 wvState.cancel（同一时刻只可能有一个任务，见 running 判断）。
func cancelCurrentTask(w webview.WebView) {
	if !wvState.running.Load() {
		return
	}
	if wvState.cancel != nil {
		wvState.cancel()
	}
}

func startWithConfigWebview(w webview.WebView, cfgJSON string) {
	if wvState.running.Load() {
		if wvState.cancel != nil {
			wvState.cancel()
		}
		return
	}
	var wire configWire
	if err := json.Unmarshal([]byte(cfgJSON), &wire); err != nil {
		w.Eval(fmt.Sprintf("appendLog('配置解析失败: %s', 'error'); alert('配置解析失败: %s');", jsEscape(err.Error()), jsEscape(err.Error())))
		return
	}
	cfg := wire.toConfig()
	if err := cfg.validate(); err != nil {
		w.Eval(fmt.Sprintf("appendLog('参数错误: %s', 'error'); alert('参数错误: %s');", jsEscape(err.Error()), jsEscape(err.Error())))
		return
	}

	// 用户确认开始处理：先把当前界面设置持久化，即使随后取消也不丢失。
	w.Eval("if (window.buildSettingsIni) window.saveSettings(window.buildSettingsIni());")

	wvState.running.Store(true)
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
		wvState.running.Store(false)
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
	if wvState.running.Load() || len(paths) == 0 {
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
	DupGroup    int    `json:"dupGroup"` // 重复组号（0 表示不属于重复组；保留项也有组号）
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
	// 整理/压缩进行中不允许重扫：后台正在读 wvState.sortItems，
	// 这时替换整份列表会让报告与界面错位（也可能踩到并发读写）。
	if wvState.running.Load() {
		w.Eval("appendLog('任务进行中，暂时不能重新扫描', 'warn')")
		return "" // 空串＝“本次没有结果”，前端保持现有列表不动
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
	ComputeHashes(items, func(done, total int) {
		if total > 0 {
			w.Eval(fmt.Sprintf("setProgress(%d, '计算哈希 %d/%d')", done*100/total, done, total))
		}
	})
	wvState.sortItems = items
	if abs, err := filepath.Abs(src); err == nil {
		wvState.srcRoot = filepath.Clean(abs)
	} else {
		wvState.srcRoot = filepath.Clean(src)
	}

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

// finishOrganizeUI 复位整理按钮，并通知前端移除已移动项。
// 复制模式下源文件仍在，保留列表项；移动模式下移除。
func finishOrganizeUI(w webview.WebView, movedPaths []string, copyMode bool, canceled bool) {
	b, _ := json.Marshal(movedPaths)
	w.Eval(fmt.Sprintf("window.onOrganizeDone && window.onOrganizeDone(%s,%t,%t)", string(b), copyMode, canceled))
}

// organizePhotosWebview 执行整理：移动/复制到 年/月 目录，重复/无日期分流。
func organizePhotosWebview(w webview.WebView, cfgJSON string) {
	if wvState.running.Load() {
		w.Eval("appendLog('已有任务进行中，请稍候', 'warn')")
		return
	}
	var cfg organizeCfg
	if err := json.Unmarshal([]byte(cfgJSON), &cfg); err != nil {
		w.Eval("appendLog('整理参数解析失败: " + jsEscape(err.Error()) + "', 'error')")
		finishOrganizeUI(w, nil, false, false)
		return
	}
	if cfg.Dest == "" {
		w.Eval("appendLog('未指定输出目录', 'error')")
		finishOrganizeUI(w, nil, false, false)
		return
	}
	// 目标不能位于源文件夹内部。使用扫描时记录的实际根目录，
	// 而不是第一张照片的父目录（递归扫描时后者可能只是某个子目录）。
	absDest, err := filepath.Abs(cfg.Dest)
	if err == nil && wvState.srcRoot != "" && pathsNested(wvState.srcRoot, absDest) {
		w.Eval("appendLog('输出目录不能在源文件夹内部', 'error')")
		finishOrganizeUI(w, nil, false, false)
		return
	}
	if _, err := os.Stat(cfg.Dest); err != nil {
		if err := os.MkdirAll(cfg.Dest, 0755); err != nil {
			w.Eval("appendLog('创建输出目录失败: " + jsEscape(err.Error()) + "', 'error')")
			finishOrganizeUI(w, nil, false, false)
			return
		}
	}

	// 按路径匹配回 PhotoItem（保留哈希/重复标记），并过滤重复提交的路径。
	// Windows 路径不区分大小写，用小写键查找。
	byPath := map[string]PhotoItem{}
	for _, it := range wvState.sortItems {
		byPath[strings.ToLower(it.Path)] = it
	}
	var items []PhotoItem
	seenPath := map[string]bool{}
	for _, p := range cfg.Paths {
		key := strings.ToLower(p)
		if seenPath[key] {
			continue
		}
		seenPath[key] = true
		if it, ok := byPath[key]; ok {
			items = append(items, it)
		}
	}
	if len(items) == 0 {
		w.Eval("appendLog('没有可整理的照片', 'warn')")
		finishOrganizeUI(w, nil, false, false)
		return
	}

	plan := PlanMoves(items, cfg.Dest, cfg.DateFmt, cfg.ByType)
	// 整理用的是另一组设置（日期目录、复制/移动、子文件夹）。这里同样落盘，
	// 否则只整理不压缩的用户重启后又回到默认值。
	w.Eval("if (window.buildSettingsIni) window.saveSettings(window.buildSettingsIni());")
	ctx, cancel := context.WithCancel(context.Background())
	wvState.cancel = cancel
	wvState.running.Store(true)
	// 批量移动几百张要花时间，按钮变成「取消整理」，随时可以停下。
	w.Eval("document.getElementById('btnOrganizeText').textContent = '取消整理';" +
		"document.getElementById('btnOrganize').dataset.running = 'true';" +
		"document.getElementById('btnOrganize').querySelector('use').setAttribute('href','#i-stop');")
	w.Eval("setProgress(0, '正在整理…');")

	go func() {
		// 先 cancel 再放开 running：反过来会让“刚结束就被新任务覆盖”的窗口出现。
		defer func() { cancel(); wvState.running.Store(false) }()
		results, failures, stopped := ExecuteMovesWithCancel(plan, cfg.Copy, func(done, total int) {
			w.Eval(fmt.Sprintf("setProgress(%d, '整理中 %d/%d')", done*100/max(1, total), done, total))
		}, func() bool { return ctx.Err() != nil })

		if len(results) > 0 {
			dupGroups := GroupDuplicates(wvState.sortItems)
			reportName := fmt.Sprintf("整理报告_%s.xlsx", time.Now().Format("20060102_150405"))
			reportPath := filepath.Join(cfg.Dest, reportName)
			if err := WriteReport(results, dupGroups, len(wvState.sortItems), reportPath); err != nil {
				w.Eval("appendLog('Excel 报告生成失败: " + jsEscape(err.Error()) + "', 'warn')")
			} else {
				w.Eval("appendLog('Excel 报告已生成: " + jsEscape(reportPath) + "', 'success')")
			}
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
		if stopped {
			remaining := len(plan) - len(results) - len(failures)
			w.Eval(fmt.Sprintf("appendLog('%s', 'warn')", jsEscape(fmt.Sprintf(
				"已取消整理：完成 %d 张（重复 %d，待修复日期 %d），%d 张未处理",
				len(results), dupMoved, noDateMoved, max(0, remaining)))))
		} else {
			w.Eval(fmt.Sprintf("appendLog('%s', 'success')", jsEscape(fmt.Sprintf(
				"整理完成: %d 张（重复 %d，待修复日期 %d）", len(results), dupMoved, noDateMoved))))
		}
		if len(failures) > 0 {
			detail := make([]string, 0, min(len(failures), 5))
			for _, f := range failures[:min(len(failures), 5)] {
				detail = append(detail, filepath.Base(f.Item.Path))
			}
			w.Eval(fmt.Sprintf("appendLog(%s, 'error')", jsStr(
				fmt.Sprintf("%d 张整理失败（未计入报告）：%s%s", len(failures), strings.Join(detail, "、"), map[bool]string{true: "…", false: ""}[len(failures) > 5]))))
		}
		if stopped {
			w.Eval(fmt.Sprintf("setProgress(%d, '已取消：完成 %d/%d 张')",
				len(results)*100/max(1, len(plan)), len(results), len(plan)))
		} else {
			w.Eval(fmt.Sprintf("setProgress(100, '完成: %d 张已整理%s')", len(results),
				map[bool]string{true: fmt.Sprintf("，%d 张失败", len(failures)), false: ""}[len(failures) > 0]))
		}

		moved := make([]string, 0, len(results))
		for _, r := range results {
			moved = append(moved, r.Item.Path)
		}
		// 移动模式下源文件已经不在原处：内部列表必须同步剔除，否则第二次整理时
		// “扫描总数 / 重复分组”仍是旧数据，还会把已经不存在的路径算进报告。
		if !cfg.Copy && len(moved) > 0 {
			gone := make(map[string]bool, len(moved))
			for _, p := range moved {
				gone[p] = true
			}
			kept := make([]PhotoItem, 0, len(wvState.sortItems))
			for _, it := range wvState.sortItems {
				if !gone[it.Path] {
					kept = append(kept, it)
				}
			}
			wvState.sortItems = kept
		}
		finishOrganizeUI(w, moved, cfg.Copy, stopped)
	}()
}

// deleteDuplicatesWebview 把传入的重复照片移入回收站。
// 只处理当前扫描结果里标记为 isDuplicate 的项：界面按勾选状态传路径，
// 这里再兜一层，避免误传把保留的那一张删掉。
func deleteDuplicatesWebview(w webview.WebView, pathsJSON string) string {
	if wvState.running.Load() {
		w.Eval("appendLog('整理进行中，暂不能删除重复项', 'warn')")
		return "[]"
	}
	var paths []string
	if err := json.Unmarshal([]byte(pathsJSON), &paths); err != nil {
		return "[]"
	}
	// 只允许删除当前扫描结果中确实标记为重复的项。
	dupSet := map[string]bool{}
	for _, it := range wvState.sortItems {
		if it.IsDuplicate {
			dupSet[it.Path] = true
		}
	}
	removed := map[string]bool{}
	// 先筛出确实标记为重复的路径，再统一送进回收站：删错了还能从回收站还原。
	candidates := make([]string, 0, len(paths))
	for _, p := range paths {
		if dupSet[p] {
			candidates = append(candidates, p)
		}
	}
	for _, p := range recycleFiles(candidates) {
		removed[p] = true
	}
	var kept []PhotoItem
	for _, it := range wvState.sortItems {
		if !removed[it.Path] {
			kept = append(kept, it)
		}
	}
	wvState.sortItems = kept

	// 只回报真正删掉的路径：前端按这个列表同步界面，删除失败的项还留在灯箱里。
	deleted := make([]string, 0, len(removed))
	for _, p := range paths {
		if removed[p] {
			deleted = append(deleted, p)
		}
	}
	b, _ := json.Marshal(deleted)
	return string(b)
}

// previewDateFmt 用一张照片的日期渲染日期目录格式，供界面实时回显。
// date 为 "YYYY-MM-DD"，空或非法时用今天；返回值与 BuildTarget 用的是同一套规则。
func previewDateFmt(pattern, date string) string {
	return inspectDateFmt(pattern, date).Dir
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
