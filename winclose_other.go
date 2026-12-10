//go:build !windows

package main

// 本程序实际只在 Windows 上运行；这几个空实现是为了让其他平台的
// `go build ./...` 与测试仍能通过（关闭行为由窗口系统决定）。
func installCloseHook()                {}
func applyCloseTrayMode(on bool)       {}
func notifyBackgroundDone(t, b string) {}
func requestRealQuit()                 {}
