//go:build !windows

package main

// 非 Windows 平台没有 GUI（见 gui_other.go），单实例判重也没有意义。
func acquireSingleInstance() bool { return true }
