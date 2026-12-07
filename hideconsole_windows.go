//go:build windows

package main

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

var (
	user32                    = syscall.NewLazyDLL("user32.dll")
	procGetConsoleWindow      = kernel32.NewProc("GetConsoleWindow")
	procGetConsoleProcessList = kernel32.NewProc("GetConsoleProcessList")
	procShowWindow            = user32.NewProc("ShowWindow")
	procFreeConsole           = kernel32.NewProc("FreeConsole")
)

const swHide = 0

func init() {
	hideOwnConsole()
}

// hideOwnConsole 是构建方式的一道兜底。
//
// 正常发布用 `build.ps1`，它带 `-H windowsgui`，进程本身没有控制台，
// 这里的 GetConsoleWindow 返回 0，什么都不做。
// 但如果有人直接 `go build` / `go run`（IDE 的运行按钮、临时排查），
// 得到的是 Console 子系统程序，双击或启动时会挂一个黑框。
// 此时在 init 阶段把控制台隐藏并释放，界面就不会被黑框压住。
//
// 需要看 stdout / panic 输出时，设置环境变量 ARCHIVEPREP_CONSOLE=1 可保留控制台。
func hideOwnConsole() {
	if os.Getenv("ARCHIVEPREP_CONSOLE") != "" {
		return
	}
	// go test 生成的测试程序也会执行 init，不能把测试输出吞掉。
	if strings.Contains(strings.ToLower(filepath.Base(os.Args[0])), ".test") {
		return
	}

	h, _, _ := procGetConsoleWindow.Call()
	if h == 0 {
		return
	}
	// 控制台若是和 cmd / PowerShell 共用的，隐藏它会把用户自己的终端一起藏掉，
	// 而且那种场景本来就该保留输出，直接不动。
	// GetConsoleProcessList 返回附着在该控制台上的进程数，只有 1 个（本进程）才说明
	// 这个控制台是双启动时为程序单独建的。
	var pids [8]uint32
	n, _, _ := procGetConsoleProcessList.Call(
		uintptr(unsafe.Pointer(&pids[0])), uintptr(len(pids)))
	if n != 1 {
		return
	}

	// 先隐藏再释放，避免释放瞬间闪一下。
	procShowWindow.Call(h, swHide)
	procFreeConsole.Call()
}
