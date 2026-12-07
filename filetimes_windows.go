//go:build windows

package main

import (
	"os"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

// fileTimes 是输出文件要落的三类时间戳。
// 单独建模是因为「用拍摄时间校准」需要整体替换三个值，
// 而单纯复制时又要逐项取自源文件（相机直出照片的三者通常一致，
// 从网盘下来的则可能只改了创建时间）。
type fileTimes struct {
	Create time.Time
	Access time.Time
	Modify time.Time
}

// readFileTimes 读取源文件时间；Windows 下包含真正的创建时间。
func readFileTimes(path string) (fileTimes, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return fileTimes{}, err
	}
	ft := fileTimes{Create: fi.ModTime(), Access: fi.ModTime(), Modify: fi.ModTime()}
	if wd, ok := fi.Sys().(*syscall.Win32FileAttributeData); ok {
		ft.Create = time.Unix(0, wd.CreationTime.Nanoseconds())
		ft.Access = time.Unix(0, wd.LastAccessTime.Nanoseconds())
		ft.Modify = time.Unix(0, wd.LastWriteTime.Nanoseconds())
	}
	return ft, nil
}

// writeFileTimes 把三类时间写进 dst（SetFileTime 一次完成）。
// 输出文件刚创建时三者都是「现在」，不写回去的话，压缩后的照片会全部
// 变成“今天拍的”，按时间排序、按日期归档都会错位。
func writeFileTimes(dst string, ft fileTimes) error {
	p, err := windows.UTF16PtrFromString(dst)
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(p, windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)

	ctime := windows.NsecToFiletime(ft.Create.UnixNano())
	atime := windows.NsecToFiletime(ft.Access.UnixNano())
	mtime := windows.NsecToFiletime(ft.Modify.UnixNano())
	return windows.SetFileTime(h, &ctime, &atime, &mtime)
}

// copyFileTimes 把源文件的创建/修改/访问时间复制到目标文件。
func copyFileTimes(src, dst string) error {
	ft, err := readFileTimes(src)
	if err != nil {
		return err
	}
	return writeFileTimes(dst, ft)
}
