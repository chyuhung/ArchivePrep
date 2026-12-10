//go:build windows

package main

import (
	"errors"
	"time"

	"github.com/lxn/win"
	"golang.org/x/sys/windows"
)

// 单实例：同一用户会话里只跑一个 ArchivePrep。
//
// 两个内核对象配合，缺一不可：
//   - 命名互斥量只负责判重，谁拿到谁继续启动；
//   - 命名事件负责把「又打开了一次」这件事告诉已经跑着的那个进程，
//     让它把窗口（包括藏在托盘里的）还原并抢到前台。只用互斥量的话，
//     第二个进程虽然退出了，用户却看不到任何反馈，会以为程序没反应。
//
// 名字都带 Local\ 前缀：按会话隔离，不会跨远程桌面/多用户互相干扰。
const (
	singleInstanceMutexName  = `Local\ArchivePrep.SingleInstance`
	singleInstanceNotifyName = `Local\ArchivePrep.Activate`

	// 和托盘回调消息错开；trayCallbackMsg = WM_APP + 1。
	activateMsg = win.WM_APP + 2
)

var (
	instanceMutex  windows.Handle // 进程活着期间一直持有，不主动 Close
	instanceNotify windows.Handle
)

// acquireSingleInstance 判断本进程是否应该继续启动。
// 返回 false 表示已有实例在运行，本进程已经通知过它，调用方直接 return 即可。
func acquireSingleInstance() bool {
	// 先建通知事件、再抢互斥量。顺序很重要：如果另一个进程刚抢到互斥量、
	// 还没来得及建事件，我们先建好并置位，它随后等待时也会立刻收到通知。
	// 注意：x/sys/windows 的 CreateEvent/CreateMutex 在对象已存在时仍返回有效
	// 句柄，但把 ERROR_ALREADY_EXISTS 当作 error 返回。那正是我们要的“复用”，
	// 不能当成创建失败放行，否则每次都能开新实例。
	exists := func(e error) bool { return errors.Is(e, windows.ERROR_ALREADY_EXISTS) }

	name, err := windows.UTF16PtrFromString(singleInstanceNotifyName)
	if err == nil {
		h, e := windows.CreateEvent(nil, 1, 0, name) // 手动重置，初始未置位
		if h != 0 && (e == nil || exists(e)) {
			instanceNotify = h
		}
	}

	mname, err := windows.UTF16PtrFromString(singleInstanceMutexName)
	if err != nil {
		return true // 名字都转不出来就别拦着用户启动
	}
	mutex, e := windows.CreateMutex(nil, true, mname)
	if mutex == 0 || (e != nil && !exists(e)) {
		return true // 内核对象创建失败：宁可多开，也不能让程序打不开
	}
	instanceMutex = mutex

	// 第二个参数 0：立刻返回，不等待。WAIT_ABANDONED 是上一个进程崩溃留下的，
	// 互斥量已经归本进程，和 WAIT_OBJECT_0 一样可以继续启动。
	got, err := windows.WaitForSingleObject(mutex, 0)
	if err != nil || (got != windows.WAIT_OBJECT_0 && got != windows.WAIT_ABANDONED) {
		notifyRunningInstance()
		return false
	}

	// 事件可能已经被刚才那个进程置位（它比我们先建好互斥量的极端竞态），
	// 启动监听后会立即处理，不会丢消息。
	go watchActivation()
	return true
}

// notifyRunningInstance 告诉已运行的实例「有人又打开了一次」。
func notifyRunningInstance() {
	// 新进程刚被用户启动，通常还保有前台权限；趁退出前直接把老窗口叫到前面。
	// 老进程自己 SetForegroundWindow 会被 Windows 的前台锁拦住，这里补上。
	title, err := windows.UTF16PtrFromString("ArchivePrep v" + version)
	if err == nil {
		if hwnd := win.FindWindow(nil, title); hwnd != 0 {
			win.ShowWindow(hwnd, win.SW_RESTORE)
			win.BringWindowToTop(hwnd)
			win.SetForegroundWindow(hwnd)
		}
	}

	if instanceNotify == 0 {
		return
	}
	_ = windows.SetEvent(instanceNotify)
	_ = windows.CloseHandle(instanceNotify)
	instanceNotify = 0
}

// watchActivation 在第一实例里等通知。收到后不直接操作 UI：
// PostMessage 是线程安全的，窗口过程会回到 UI 线程执行还原与抢前台。
func watchActivation() {
	if instanceNotify == 0 {
		return
	}
	for {
		r, err := windows.WaitForSingleObject(instanceNotify, windows.INFINITE)
		if err != nil || r != windows.WAIT_OBJECT_0 {
			return
		}
		_ = windows.ResetEvent(instanceNotify)

		// 通知可能来得比窗口还早（双击 exe 的瞬间）。最多等 5 秒，
		// 让 installCloseHook 先把 shell.hwnd 填好；期间不阻塞 UI 线程。
		for i := 0; i < 100; i++ {
			shell.mu.Lock()
			hwnd := shell.hwnd
			shell.mu.Unlock()
			if hwnd != 0 {
				win.PostMessage(hwnd, activateMsg, 0, 0)
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
}

// activateExistingWindow 由窗口过程在 UI 线程调用：还原窗口并尽量拿到前台。
func activateExistingWindow(s *windowShell) {
	s.restoreWindow()

	s.mu.Lock()
	hwnd := s.hwnd
	s.mu.Unlock()
	if hwnd == 0 || win.GetForegroundWindow() == hwnd {
		return
	}
	// 后台进程直接 SetForegroundWindow 常被系统拒绝。先 TOPMOST 再 NOTOPMOST
	// 是通用的补救办法，任务栏按钮也会随之亮起来。
	const flags = win.SWP_NOMOVE | win.SWP_NOSIZE | win.SWP_SHOWWINDOW
	win.SetWindowPos(hwnd, win.HWND_TOPMOST, 0, 0, 0, 0, flags)
	win.SetWindowPos(hwnd, win.HWND_NOTOPMOST, 0, 0, 0, 0, flags)
	win.SetForegroundWindow(hwnd)
	win.BringWindowToTop(hwnd)
}
