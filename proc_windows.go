//go:build windows

package main

import (
	"os/exec"
	"syscall"
)

// hideConsole 让从 GUI 进程启动的子进程不弹出控制台窗口。
func hideConsole(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.HideWindow = true
}
