//go:build !windows

package main

// diskFree 在非 Windows 上不做猜测：返回 0 表示“未知”，预检单里不显示磁盘余量。
func diskFree(path string) int64 { return 0 }
