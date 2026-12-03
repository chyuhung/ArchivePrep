//go:build windows

package main

import (
	"os"
	"syscall"

	"golang.org/x/sys/windows"
)

// copyFileTimes 把源文件的创建/修改/访问时间复制到目标文件。
func copyFileTimes(src, dst string) error {
	fi, err := os.Stat(src)
	if err != nil {
		return err
	}
	wd, ok := fi.Sys().(*syscall.Win32FileAttributeData)
	if !ok {
		return os.Chtimes(dst, fi.ModTime(), fi.ModTime())
	}
	ctime := windows.NsecToFiletime(wd.CreationTime.Nanoseconds())
	atime := windows.NsecToFiletime(wd.LastAccessTime.Nanoseconds())
	mtime := windows.NsecToFiletime(wd.LastWriteTime.Nanoseconds())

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
	return windows.SetFileTime(h, &ctime, &atime, &mtime)
}
