package main

import (
	"os"
	"runtime"
)

const version = "1.0.0"

func main() {
	// Windows 互斥量的所有权属于线程，不属于进程。Go 协程会在系统线程之间
	// 迁移，不先锁住的话，持有互斥量的线程可能被运行时回收，锁变成
	// WAIT_ABANDONED，第二个实例就会误以为自己是第一个。
	runtime.LockOSThread()

	// 已有实例时只通知它显示窗口，不再开第二个进程/窗口。
	if !acquireSingleInstance() {
		return
	}
	if err := runWebviewGUI(); err != nil {
		os.Exit(1)
	}
}
