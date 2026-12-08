//go:build windows

package main

import "golang.org/x/sys/windows"

// diskFree 返回 path 所在卷对当前用户可用的字节数（失败返回 0，界面据此不显示）。
func diskFree(path string) int64 {
	if path == "" {
		return 0
	}
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0
	}
	var free, total, avail uint64
	if err := windows.GetDiskFreeSpaceEx(p, &free, &total, &avail); err != nil {
		return 0
	}
	if free > uint64(^uint64(0)>>1) {
		return 0
	}
	return int64(free)
}
