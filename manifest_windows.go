//go:build windows

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"
)

const appManifest = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<assembly xmlns="urn:schemas-microsoft-com:asm.v1" manifestVersion="1.0">
	<assemblyIdentity version="1.0.0.0" processorArchitecture="*" name="CompressImage" type="win32"/>
	<dependency>
		<dependentAssembly>
			<assemblyIdentity type="win32" name="Microsoft.Windows.Common-Controls" version="6.0.0.0" processorArchitecture="*" publicKeyToken="6595b64144ccf1df" language="*"/>
		</dependentAssembly>
	</dependency>
	<application xmlns="urn:schemas-microsoft-com:asm.v3">
		<windowsSettings>
			<dpiAwareness xmlns="http://schemas.microsoft.com/SMI/2016/WindowsSettings">PerMonitorV2, PerMonitor</dpiAwareness>
			<dpiAware xmlns="http://schemas.microsoft.com/SMI/2005/WindowsSettings">True</dpiAware>
		</windowsSettings>
	</application>
</assembly>`

type actCtxW struct {
	cbSize              uint32
	dwFlags             uint32
	lpSource            *uint16
	wProcessorArch      uint16
	wLangID             uint16
	lpAssemblyDirectory *uint16
	lpResourceName      *uint16
	lpApplicationName   *uint16
	hModule             uintptr
}

var (
	kernel32             = syscall.NewLazyDLL("kernel32.dll")
	procCreateActCtx     = kernel32.NewProc("CreateActCtxW")
	procActivateActCtx   = kernel32.NewProc("ActivateActCtx")
	procDeactivateActCtx = kernel32.NewProc("DeactivateActCtx")
	procReleaseActCtx    = kernel32.NewProc("ReleaseActCtx")
)

func activateManifest() (func(), error) {
	dir, err := os.MkdirTemp("", "CompressImage-actctx")
	if err != nil {
		return func() {}, err
	}
	path := filepath.Join(dir, "CompressImage.manifest")
	if err := os.WriteFile(path, []byte(appManifest), 0644); err != nil {
		os.RemoveAll(dir)
		return func() {}, err
	}

	src, _ := syscall.UTF16PtrFromString(path)
	ac := actCtxW{lpSource: src}
	ac.cbSize = uint32(unsafe.Sizeof(ac))

	h, _, _ := procCreateActCtx.Call(uintptr(unsafe.Pointer(&ac)))
	if h == uintptr(syscall.InvalidHandle) {
		os.RemoveAll(dir)
		return func() {}, fmt.Errorf("CreateActCtx 失败")
	}

	var cookie uintptr
	r, _, e := procActivateActCtx.Call(h, uintptr(unsafe.Pointer(&cookie)))
	if r == 0 {
		procReleaseActCtx.Call(h)
		os.RemoveAll(dir)
		return func() {}, fmt.Errorf("ActivateActCtx 失败: %v", e)
	}

	cleanup := func() {
		procDeactivateActCtx.Call(0, cookie)
		procReleaseActCtx.Call(h)
		os.RemoveAll(dir)
	}
	return cleanup, nil
}
