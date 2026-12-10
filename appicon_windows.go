//go:build windows

package main

import (
	_ "embed"
	"encoding/binary"
	"os"
	"syscall"
	"unsafe"

	"github.com/lxn/win"
	"golang.org/x/sys/windows"
)

// 程序图标。
//
// 托盘图标只有 16~20px，任务栏和 Alt+Tab 是 32px，资源管理器里还有 48/256px。
// 让系统从 exe 里缩一张大图去凑 16px，边缘全是糊的——所以这里把同一份 .ico
// 直接嵌进程序，按目标边长挑最接近的那一档，用系统 API 现场生成 HICON。
//
// app.ico 与 rsrc_windows_amd64.syso 同源：syso 让资源管理器/任务栏认出图标，
// 嵌入的 ico 负责按尺寸取图。换图标时两者一起重生成（见 tools/make_icon.py）。

//go:embed app.ico
var appIconICO []byte

const (
	iconSmall = 0 // ICON_SMALL
	iconBig   = 1 // ICON_BIG
)

var (
	iconUser32                   = syscall.NewLazyDLL("user32.dll")
	procCreateIconFromResourceEx = iconUser32.NewProc("CreateIconFromResourceEx")
)

// icoBestImage 从 ICO 里挑一张最适合 target 边长的图（返回裸 PNG/BMP payload）。
// ICO 目录项的宽高各占 1 字节，0 表示 256。
func icoBestImage(data []byte, target int) []byte {
	const dirLen = 6
	if len(data) < dirLen+16 || target <= 0 {
		return nil
	}
	if binary.LittleEndian.Uint16(data[0:2]) != 0 || binary.LittleEndian.Uint16(data[2:4]) != 1 {
		return nil
	}
	count := int(binary.LittleEndian.Uint16(data[4:6]))
	bestScore := 1 << 30
	var best []byte
	for i := 0; i < count; i++ {
		off := dirLen + i*16
		if off+16 > len(data) {
			break
		}
		w := int(data[off])
		if w == 0 {
			w = 256
		}
		size := int(binary.LittleEndian.Uint32(data[off+8 : off+12]))
		start := int(binary.LittleEndian.Uint32(data[off+12 : off+16]))
		if size <= 0 || start < 0 || start+size > len(data) {
			continue
		}
		// 比目标小的要放大（更糊），惩罚加重；比目标大的让系统缩，代价小。
		score := w - target
		if score < 0 {
			score = -score * 4
		}
		if score < bestScore {
			bestScore, best = score, data[start:start+size]
		}
	}
	return best
}

// makeIconFromICO 用 ICO 里的一张图生成指定边长的 HICON。
func makeIconFromICO(data []byte, size int32) win.HICON {
	img := icoBestImage(data, int(size))
	if len(img) == 0 {
		return 0
	}
	h, _, _ := procCreateIconFromResourceEx.Call(
		uintptr(unsafe.Pointer(&img[0])), uintptr(len(img)),
		1,          // fIcon
		0x00030000, // dwVer
		uintptr(size), uintptr(size),
		0, // LR_DEFAULTCOLOR
	)
	return win.HICON(h)
}

// loadAppIconSized 取指定边长的程序图标；嵌入资源不可用时退回 exe 自带图标，
// 最后退回系统默认图标（宁可难看，也不要托盘上一块空白）。
func loadAppIconSized(size int32) win.HICON {
	if size <= 0 {
		size = 16
	}
	if h := makeIconFromICO(appIconICO, size); h != 0 {
		return h
	}
	if exe, err := os.Executable(); err == nil {
		if p, err := windows.UTF16PtrFromString(exe); err == nil {
			if h := win.ExtractIcon(win.GetModuleHandle(nil), p, 0); h != 0 && h != 1 {
				return h
			}
		}
	}
	return win.LoadIcon(0, win.MAKEINTRESOURCE(win.IDI_APPLICATION))
}

// applyWindowIcon 给主窗口挂上大/小两枚图标：任务栏、Alt+Tab 用大图标，
// 标题栏左上角用小图标。不设的话窗口左上角是 WebView 的空白页图标。
func applyWindowIcon(hwnd win.HWND) {
	if hwnd == 0 {
		return
	}
	small := loadAppIconSized(win.GetSystemMetrics(win.SM_CXSMICON))
	big := loadAppIconSized(win.GetSystemMetrics(win.SM_CXICON))
	if big == 0 {
		big = small
	}
	if big != 0 {
		win.SendMessage(hwnd, win.WM_SETICON, iconBig, uintptr(big))
	}
	if small != 0 {
		win.SendMessage(hwnd, win.WM_SETICON, iconSmall, uintptr(small))
	}
}
