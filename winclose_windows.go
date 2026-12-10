//go:build windows

package main

import (
	"fmt"
	"os"
	"runtime"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"github.com/lxn/win"
	"github.com/moxcomic/go-webview"
	"golang.org/x/sys/windows"
)

// 点关闭按钮不等于结束程序。
//
// 压缩 GB 级视频要跑很久，用户把窗口收起来往往只是不想盯着看，
// 手滑点到 × 就把几十分钟的活儿砍掉，是最冤枉的一种失败。
// 这里把主窗口的窗口过程替换成自己的，在 WM_CLOSE 上做分流（见 decideClose）：
// 有任务就跑着、窗口缩起来；真要退出必须走托盘菜单或“空闲时关闭”。
const (
	trayCallbackMsg = win.WM_APP + 1
	trayIconUID     = 1

	trayMenuShow = 1
	trayMenuExit = 2

	// NOTIFYICONDATA 的气泡提示：UFlags 里的 NIF_INFO，以及信息级别的 NIIF_INFO。
	nifInfo  = 0x00000010
	niifInfo = 0x00000001

	// FlashWindowEx：闪任务栏按钮。ALL 闪标题栏与按钮，TIMERNOFG 一直闪到窗口回前台。
	flashwAll       = 0x00000003
	flashwTimerNoFG = 0x0000000C
)

// flashInfo 对应 Win32 的 FLASHWINFO。字段名大写是给 unsafe 用的，
// 顺序与大小必须和原生结构一致（x64 下 sizeof = 32）。
type flashInfo struct {
	Size    uint32
	Hwnd    win.HWND
	Flags   uint32
	Count   uint32
	Timeout uint32
}

var (
	shellUser32       = windows.NewLazySystemDLL("user32.dll")
	procAppendMenuW   = shellUser32.NewProc("AppendMenuW")
	procFlashWindowEx = shellUser32.NewProc("FlashWindowEx")
)

// windowShell 保存主窗口与托盘图标的状态。
// 除了 trayMode/quitting 两个原子量，其余字段都受 mu 保护：
// 窗口过程跑在 UI 线程，托盘菜单和后台通知可能来自别的 goroutine。
type windowShell struct {
	mu      sync.Mutex
	w       webview.WebView
	hwnd    win.HWND
	oldProc uintptr
	icon    win.HICON
	iconUp  bool // 图标当前是否已经加进通知区

	trayMode atomic.Bool // 「关闭时收到托盘」
	quitting atomic.Bool // 已确认退出，WM_CLOSE 放行

	taskbarCreated uint32 // explorer 重启后广播的消息号
}

var shell = &windowShell{}

// installCloseHook 在主窗口创建后替换它的窗口过程。必须在 Run 之前调用：
// 之后再替换也不会生效，原生消息循环已经拿着旧的窗口过程地址了。
func installCloseHook() {
	w := uiWindow
	if w == nil {
		return
	}
	hwnd := win.HWND(uintptr(w.Window()))
	if hwnd == 0 {
		return
	}
	s := shell
	s.mu.Lock()
	s.w, s.hwnd = w, hwnd
	s.mu.Unlock()

	// Explorer 重启会把通知区图标一起带走，它重建后会广播 TaskbarCreated，
	// 收到就把图标补回去，否则用户会以为程序自己退了。
	if p, err := windows.UTF16PtrFromString("TaskbarCreated"); err == nil {
		s.mu.Lock()
		s.taskbarCreated = win.RegisterWindowMessage(p)
		s.mu.Unlock()
	}

	proc := syscall.NewCallback(closeHookProc)
	old := win.SetWindowLongPtr(hwnd, win.GWLP_WNDPROC, proc)
	if old == 0 {
		// 替换失败就安静地退回原生行为（点 × 直接退出），
		// 而不是留一个点了没反应的窗口。
		return
	}
	s.mu.Lock()
	s.oldProc = old
	s.mu.Unlock()

	// 标题栏与任务栏的图标：不设的话窗口左上角是 WebView 的空白页图标。
	applyWindowIcon(hwnd)
}

// closeHookProc 是替换后的窗口过程：只接管少数几条消息，其余原样转发。
func closeHookProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	s := shell
	s.mu.Lock()
	old, taskbarCreated := s.oldProc, s.taskbarCreated
	s.mu.Unlock()

	if taskbarCreated != 0 && msg == taskbarCreated {
		s.mu.Lock()
		lost := s.iconUp
		s.iconUp = false
		s.mu.Unlock()
		if lost {
			s.showTrayIcon()
		}
		return win.CallWindowProc(old, win.HWND(hwnd), msg, wParam, lParam)
	}

	switch msg {
	case trayCallbackMsg:
		s.onTrayEvent(lParam)
		return 0
	case activateMsg:
		// 又有人双击了 exe：回到原窗口，别让第二个进程白开一场。
		activateExistingWindow(s)
		return 0
	case win.WM_CLOSE:
		if !s.quitting.Load() {
			// 无论这次是收起还是退出，都先记住窗口大小与最大化状态。
			s.rememberWindowGeometry()
			switch decideClose(wvState.running.Load(), s.trayMode.Load()) {
			case closeActionTray:
				s.hideToTray()
				return 0
			case closeActionMinimize:
				s.minimizeToTaskbar()
				return 0
			}
		}
	case win.WM_QUERYENDSESSION, win.WM_ENDSESSION:
		// 关机 / 注销：必须放行，否则系统会卡在“正在等待程序关闭”。
		// 两条消息都要接：QUERYENDSESSION 先到，之后系统才发 WM_CLOSE。
		s.quitting.Store(true)
	}
	return win.CallWindowProc(old, win.HWND(hwnd), msg, wParam, lParam)
}

// applyCloseTrayMode 切换「关闭时收到托盘」。只改行为，不动当前窗口状态：
// 用户正在看界面时勾选，没有必要立刻把窗口藏起来。
func applyCloseTrayMode(on bool) {
	shell.trayMode.Store(on)
}

func (s *windowShell) hideToTray() {
	// 图标没加成功就绝不能藏窗口：那样用户既看不到界面也找不到图标，
	// 只能去任务管理器里杀进程。退化成最小化，至少还留个入口。
	if !s.showTrayIcon() {
		s.minimizeToTaskbar()
		s.logUI("托盘图标创建失败，已改为最小化到任务栏", "warn")
		return
	}
	win.ShowWindow(s.hwnd, win.SW_HIDE)
	s.logUI("已收到系统托盘：任务在后台继续，右键右下角图标可退出程序", "info")
}

func (s *windowShell) minimizeToTaskbar() {
	win.ShowWindow(s.hwnd, win.SW_MINIMIZE)
	s.logUI("已最小化到任务栏：任务在后台继续，点任务栏按钮即可回到界面", "info")
}

// logUI 往界面运行记录里追加一行。窗口此时可能已经不可见，
// 而且本函数运行在原生窗口过程里，不能重入 WebView，所以走 Dispatch。
func (s *windowShell) logUI(text, level string) {
	s.mu.Lock()
	w := s.w
	s.mu.Unlock()
	if w == nil {
		return
	}
	w.Dispatch(func() {
		w.Eval(fmt.Sprintf("appendLog(%s, %s)", jsStr(text), jsStr(level)))
	})
}

// onTrayEvent 处理托盘图标的鼠标消息。没有设置 NOTIFYICON_VERSION 时，
// lParam 直接就是鼠标消息号，高 16 位不是图标 ID。
func (s *windowShell) onTrayEvent(lParam uintptr) {
	switch uint32(lParam) {
	case win.WM_LBUTTONUP, win.WM_LBUTTONDBLCLK:
		s.restoreWindow()
	case win.WM_RBUTTONUP:
		s.popupTrayMenu()
	}
}

func (s *windowShell) restoreWindow() {
	win.ShowWindow(s.hwnd, win.SW_RESTORE)
	win.SetForegroundWindow(s.hwnd)
	s.removeTrayIcon()
}

func (s *windowShell) popupTrayMenu() {
	menu := win.CreatePopupMenu()
	if menu == 0 {
		return
	}
	defer win.DestroyMenu(menu)
	appendMenu(menu, win.MF_STRING, trayMenuShow, "显示主窗口")
	appendMenu(menu, win.MF_SEPARATOR, 0, "")
	// 任务在跑时把后果写在菜单上：从这里退出是直接结束进程，
	// 正在压缩的文件会留下半成品，用户至少得知道自己按了什么。
	exitText := "退出程序"
	if wvState.running.Load() {
		exitText = "退出程序（会中断当前任务）"
	}
	appendMenu(menu, win.MF_STRING, trayMenuExit, exitText)

	var pt win.POINT
	win.GetCursorPos(&pt)
	// 不先把窗口抢到前台，菜单在别处点一下就会消失（托盘菜单的老毛病）。
	win.SetForegroundWindow(s.hwnd)
	cmd := win.TrackPopupMenu(menu, win.TPM_RETURNCMD|win.TPM_RIGHTBUTTON, pt.X, pt.Y, 0, s.hwnd, nil)
	// 菜单消退后补一条空消息，否则托盘图标会保持“按下”状态。
	win.PostMessage(s.hwnd, win.WM_NULL, 0, 0)

	switch cmd {
	case trayMenuShow:
		s.restoreWindow()
	case trayMenuExit:
		requestRealQuit()
	}
}

func appendMenu(menu win.HMENU, flags, id uintptr, text string) {
	var buf []uint16
	var p uintptr
	if text != "" {
		buf, _ = windows.UTF16FromString(text)
		p = uintptr(unsafe.Pointer(&buf[0]))
	}
	procAppendMenuW.Call(uintptr(menu), flags, id, p)
	runtime.KeepAlive(buf)
}

func (s *windowShell) showTrayIcon() bool {
	s.mu.Lock()
	if s.iconUp {
		s.mu.Unlock()
		return true
	}
	if s.icon == 0 {
		s.icon = loadAppIcon()
	}
	icon, hwnd := s.icon, s.hwnd
	s.mu.Unlock()
	if hwnd == 0 {
		return false
	}

	nid := win.NOTIFYICONDATA{
		HWnd:             hwnd,
		UID:              trayIconUID,
		UFlags:           win.NIF_MESSAGE | win.NIF_ICON | win.NIF_TIP,
		UCallbackMessage: trayCallbackMsg,
		HIcon:            icon,
	}
	nid.CbSize = uint32(unsafe.Sizeof(nid))
	setUTF16(nid.SzTip[:], "ArchivePrep · 后台运行中")
	if !win.Shell_NotifyIcon(win.NIM_ADD, &nid) {
		return false
	}
	s.mu.Lock()
	s.iconUp = true
	s.mu.Unlock()
	return true
}

func (s *windowShell) removeTrayIcon() {
	s.mu.Lock()
	up, hwnd := s.iconUp, s.hwnd
	s.iconUp = false
	s.mu.Unlock()
	if !up || hwnd == 0 {
		return
	}
	nid := win.NOTIFYICONDATA{HWnd: hwnd, UID: trayIconUID}
	nid.CbSize = uint32(unsafe.Sizeof(nid))
	win.Shell_NotifyIcon(win.NIM_DELETE, &nid)
}

// notifyBackgroundDone 在任务跑完时提醒用户：窗口可能是最小化或藏在托盘里的，
// 不提醒的话用户会一直等着。托盘用气泡，任务栏用闪烁按钮。
func notifyBackgroundDone(title, body string) {
	s := shell
	s.mu.Lock()
	up, hwnd := s.iconUp, s.hwnd
	s.mu.Unlock()
	if hwnd == 0 {
		return
	}
	if up {
		nid := win.NOTIFYICONDATA{
			HWnd:        hwnd,
			UID:         trayIconUID,
			UFlags:      nifInfo,
			DwInfoFlags: niifInfo,
		}
		nid.CbSize = uint32(unsafe.Sizeof(nid))
		setUTF16(nid.SzInfoTitle[:], title)
		setUTF16(nid.SzInfo[:], body)
		win.Shell_NotifyIcon(win.NIM_MODIFY, &nid)
		return
	}
	// 已经在最前面看着界面，就不必再闪了。
	if win.GetForegroundWindow() == hwnd {
		return
	}
	fi := flashInfo{
		Size:  uint32(unsafe.Sizeof(flashInfo{})),
		Hwnd:  hwnd,
		Flags: flashwAll | flashwTimerNoFG,
	}
	procFlashWindowEx.Call(uintptr(unsafe.Pointer(&fi)))
}

// requestRealQuit 是唯一的退出路径：先立“正在退出”的旗标，再发 WM_CLOSE，
// 让窗口照原生流程销毁，Run() 返回，main 正常收尾。
func requestRealQuit() {
	s := shell
	s.mu.Lock()
	hwnd := s.hwnd
	s.mu.Unlock()
	s.rememberWindowGeometry()
	s.quitting.Store(true)
	s.removeTrayIcon()
	if hwnd == 0 {
		os.Exit(0)
		return
	}
	win.PostMessage(hwnd, win.WM_CLOSE, 0, 0)
}

// loadAppIcon 取托盘图标：按系统小图标尺寸现做一枚，16px 下也是清晰的；
// 失败时退回 exe 自带图标，再退回系统默认图标（否则托盘里会出现一块空白）。
func loadAppIcon() win.HICON {
	return loadAppIconSized(win.GetSystemMetrics(win.SM_CXSMICON))
}

// savedWindowGeometry 读出上次的窗口尺寸与最大化状态。
// 尺寸超出合理范围（换过显示器、手改了 ini）就当作没有记录，用默认大小。
func savedWindowGeometry() (w, h int, maxed bool) {
	maxed = settingValue("window_max") == "1"
	w, _ = strconv.Atoi(settingValue("window_w"))
	h, _ = strconv.Atoi(settingValue("window_h"))
	if w < 720 || h < 520 || w > 12000 || h > 12000 {
		w, h = 0, 0
	}
	return w, h, maxed
}

// restoreSavedGeometry 在窗口刚创建时套用上次的尺寸。
// 记住的是物理像素，所以用 SetWindowPos 原样还原；不能走 SetSize——那个按 DIP 换算，
// 在 175% 缩放下会把 1774px 的窗口再放大 1.75 倍。
// 最大化要等窗口真正显示出来再发（WebView 自己也会 ShowWindow），
// 否则可能被随后的“正常显示”盖掉。
func restoreSavedGeometry() {
	cw, ch, maxed := savedWindowGeometry()
	s := shell
	s.mu.Lock()
	hwnd := s.hwnd
	s.mu.Unlock()
	if hwnd != 0 && cw > 0 && ch > 0 {
		x, y := int32(0), int32(0)
		var wa win.RECT
		if win.SystemParametersInfo(spiGetWorkArea, 0, unsafe.Pointer(&wa), 0) {
			x = wa.Left + (wa.Right-wa.Left-int32(cw))/2
			y = wa.Top + (wa.Bottom-wa.Top-int32(ch))/2
			if x < wa.Left {
				x = wa.Left
			}
			if y < wa.Top {
				y = wa.Top
			}
		}
		win.SetWindowPos(hwnd, 0, x, y, int32(cw), int32(ch), win.SWP_NOZORDER|win.SWP_NOACTIVATE)
	}
	if !maxed {
		// 普通窗口：把过大的默认尺寸收进工作区（见 fitToWorkArea）。
		fitToWorkArea()
		return
	}
	if hwnd == 0 {
		return
	}
	go func() {
		time.Sleep(700 * time.Millisecond)
		win.PostMessage(hwnd, win.WM_SYSCOMMAND, win.SC_MAXIMIZE, 0)
	}()
}

// spiGetWorkArea 是 SPI_GETWORKAREA；lxn/win 没有导出这个常量。
const spiGetWorkArea = 0x0030

// fitToWorkArea 把普通窗口收进桌面可用区域（不含任务栏）。
// 默认 1000×780 在 175% 缩放下会变成 1750×1365 的可视尺寸，加上标题栏就压到任务栏下面，
// 表现是界面底边被截掉一截。超出时按比例收进工作区并居中。
func fitToWorkArea() bool {
	s := shell
	s.mu.Lock()
	hwnd := s.hwnd
	s.mu.Unlock()
	if hwnd == 0 {
		return false
	}
	var wa win.RECT
	if !win.SystemParametersInfo(spiGetWorkArea, 0, unsafe.Pointer(&wa), 0) {
		return false
	}
	var r win.RECT
	if !win.GetWindowRect(hwnd, &r) {
		return false
	}
	w, h := int(r.Right-r.Left), int(r.Bottom-r.Top)
	aw, ah := int(wa.Right-wa.Left), int(wa.Bottom-wa.Top)
	if aw <= 0 || ah <= 0 || (w <= aw && h <= ah) {
		return false
	}
	nw, nh := w, h
	if nw > aw {
		nw = aw
	}
	if nh > ah {
		nh = ah
	}
	x := int(wa.Left) + (aw-nw)/2
	y := int(wa.Top) + (ah-nh)/2
	win.SetWindowPos(hwnd, 0, int32(x), int32(y), int32(nw), int32(nh),
		win.SWP_NOZORDER|win.SWP_NOACTIVATE)
	return true
}

// rememberWindowGeometry 记住窗口尺寸：最大化时只记“最大化”，
// 尺寸沿用上一次的普通窗口大小，取消最大化后回到那个大小而不是铺满屏。
// 最小化状态下的 GetWindowRect 是 -32000 之类的占位值，不能记。
func (s *windowShell) rememberWindowGeometry() {
	s.mu.Lock()
	hwnd := s.hwnd
	s.mu.Unlock()
	if hwnd == 0 {
		return
	}
	if win.IsZoomed(hwnd) {
		setSettingValue("window_max", "1")
		return
	}
	setSettingValue("window_max", "0")
	if win.IsIconic(hwnd) {
		return
	}
	var r win.RECT
	if !win.GetWindowRect(hwnd, &r) {
		return
	}
	if w, h := int(r.Right-r.Left), int(r.Bottom-r.Top); w > 320 && h > 260 {
		setSettingValue("window_w", strconv.Itoa(w))
		setSettingValue("window_h", strconv.Itoa(h))
	}
}

// setUTF16 把字符串写进固定长度的 UTF-16 缓冲区，按 Win32 约定补 0 结尾，
// 超长直接截断（提示文字不需要撑满整个缓冲）。
func setUTF16(dst []uint16, s string) {
	if len(dst) == 0 {
		return
	}
	u, err := windows.UTF16FromString(s)
	if err != nil || u == nil {
		return
	}
	if len(u) > len(dst) {
		u = u[:len(dst)]
		u[len(u)-1] = 0
	}
	copy(dst, u)
}
