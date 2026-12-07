//go:build !windows

package main

import (
	"os"
	"time"
)

// fileTimes 是输出文件要落的三类时间戳。非 Windows 平台没有可移植的
// “创建时间”接口，用修改时间近似（仅用于测试与交叉编译）。
type fileTimes struct {
	Create time.Time
	Access time.Time
	Modify time.Time
}

func readFileTimes(path string) (fileTimes, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return fileTimes{}, err
	}
	return fileTimes{Create: fi.ModTime(), Access: fi.ModTime(), Modify: fi.ModTime()}, nil
}

func writeFileTimes(dst string, ft fileTimes) error {
	return os.Chtimes(dst, ft.Access, ft.Modify)
}

func copyFileTimes(src, dst string) error {
	ft, err := readFileTimes(src)
	if err != nil {
		return err
	}
	return writeFileTimes(dst, ft)
}
