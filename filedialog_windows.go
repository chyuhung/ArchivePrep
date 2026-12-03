//go:build windows

package main

import (
	"errors"
	"fmt"
	"syscall"
	"unsafe"

	"github.com/lxn/win"
)

var (
	clsidFileOpenDialog = win.CLSID{Data1: 0xDC1C5A9C, Data2: 0xE88A, Data3: 0x4DDE, Data4: [8]byte{0xA5, 0xA1, 0x60, 0xF8, 0x2A, 0x20, 0xAE, 0xF7}}
	iidFileOpenDialog   = win.IID{Data1: 0xD57C7288, Data2: 0xD4AD, Data3: 0x4768, Data4: [8]byte{0xBE, 0x02, 0x9D, 0x96, 0x95, 0x32, 0xD9, 0x60}}
	iidShellItem        = win.IID{Data1: 0x43826D1E, Data2: 0xE718, Data3: 0x42EE, Data4: [8]byte{0xBC, 0x55, 0xA1, 0xE2, 0x61, 0xC3, 0x7B, 0xFE}}
)

const (
	clsctxInprocServer  = 0x1
	fosPickFolders      = 0x20
	fosForceFileSystem  = 0x40
	fosAllowMultiSelect = 0x200
	sigdnFileSysPath    = 0x80058000
	hresultCancelled    = 0x800704C7
)

var errPickerCancelled = errors.New("已取消")

const (
	mediaFilterName = "支持的媒体"
	mediaFilterSpec = "*.jpg;*.jpeg;*.png;*.gif;*.bmp;*.tif;*.tiff;*.webp;" +
		"*.arw;*.srf;*.sr2;*.cr2;*.cr3;*.crw;*.nef;*.nrw;*.dng;*.raf;*.orf;" +
		"*.rw2;*.pef;*.srw;*.rwl;*.3fr;*.erf;*.mef;*.iiq;*.x3f;*.gpr;" +
		"*.mp4;*.m4v;*.mov;*.avi;*.mkv;*.wmv;*.flv;*.webm;*.mpg;*.mpeg;*.ts;*.3gp;" +
		"*.mp3;*.m4a;*.aac;*.flac;*.wav;*.ogg;*.oga;*.opus;*.wma;*.aiff;*.aif;*.ape;*.mka"

	exeFilterName = "可执行文件"
	exeFilterSpec = "*.exe"
)

type iFileOpenDialogVtbl struct {
	QueryInterface      uintptr
	AddRef              uintptr
	Release             uintptr
	Show                uintptr
	SetFileTypes        uintptr
	SetFileTypeIndex    uintptr
	GetFileTypeIndex    uintptr
	Advise              uintptr
	Unadvise            uintptr
	SetOptions          uintptr
	GetOptions          uintptr
	SetDefaultFolder    uintptr
	SetFolder           uintptr
	GetFolder           uintptr
	GetCurrentSelection uintptr
	SetFileName         uintptr
	GetFileName         uintptr
	SetTitle            uintptr
	SetOkButtonLabel    uintptr
	SetFileNameLabel    uintptr
	GetResult           uintptr
	AddPlace            uintptr
	SetDefaultExtension uintptr
	Close               uintptr
	SetClientGuid       uintptr
	ClearClientData     uintptr
	SetFilter           uintptr
	GetResults          uintptr
	GetSelectedItems    uintptr
}

type iFileOpenDialog struct {
	vtbl *iFileOpenDialogVtbl
}

type iShellItemVtbl struct {
	QueryInterface uintptr
	AddRef         uintptr
	Release        uintptr
	BindToHandler  uintptr
	GetParent      uintptr
	GetDisplayName uintptr
	GetAttributes  uintptr
	Compare        uintptr
}

type iShellItem struct {
	vtbl *iShellItemVtbl
}

type iShellItemArrayVtbl struct {
	QueryInterface             uintptr
	AddRef                     uintptr
	Release                    uintptr
	BindToHandler              uintptr
	GetPropertyStore           uintptr
	GetPropertyDescriptionList uintptr
	GetAttributes              uintptr
	GetCount                   uintptr
	GetItemAt                  uintptr
}

type iShellItemArray struct {
	vtbl *iShellItemArrayVtbl
}

func comCall(method, this uintptr, args ...uintptr) uintptr {
	a := append([]uintptr{this}, args...)
	r1, _, _ := syscall.SyscallN(method, a...)
	return r1
}

func hrFailed(hr uintptr) bool {
	return int32(hr) < 0
}

func (d *iFileOpenDialog) release() {
	if d != nil && d.vtbl != nil {
		comCall(d.vtbl.Release, uintptr(unsafe.Pointer(d)))
	}
}

func (d *iFileOpenDialog) show(hwnd uintptr) uintptr {
	return comCall(d.vtbl.Show, uintptr(unsafe.Pointer(d)), hwnd)
}

func (s *iShellItem) release() {
	if s != nil && s.vtbl != nil {
		comCall(s.vtbl.Release, uintptr(unsafe.Pointer(s)))
	}
}

func (s *iShellItem) displayName(sigdn uint32) (string, bool) {
	var p *uint16
	hr := comCall(s.vtbl.GetDisplayName, uintptr(unsafe.Pointer(s)), uintptr(sigdn), uintptr(unsafe.Pointer(&p)))
	if hrFailed(hr) || p == nil {
		return "", false
	}
	str := utf16PtrToString(p)
	win.CoTaskMemFree(uintptr(unsafe.Pointer(p)))
	return str, true
}

func (a *iShellItemArray) release() {
	if a != nil && a.vtbl != nil {
		comCall(a.vtbl.Release, uintptr(unsafe.Pointer(a)))
	}
}

func (a *iShellItemArray) count() int {
	var n uint32
	if hrFailed(comCall(a.vtbl.GetCount, uintptr(unsafe.Pointer(a)), uintptr(unsafe.Pointer(&n)))) {
		return 0
	}
	return int(n)
}

func (a *iShellItemArray) item(i int) *iShellItem {
	var it *iShellItem
	if hrFailed(comCall(a.vtbl.GetItemAt, uintptr(unsafe.Pointer(a)), uintptr(i), uintptr(unsafe.Pointer(&it)))) {
		return nil
	}
	return it
}

func utf16PtrToString(p *uint16) string {
	if p == nil {
		return ""
	}
	var s []uint16
	for i := 0; ; i++ {
		v := *(*uint16)(unsafe.Pointer(uintptr(unsafe.Pointer(p)) + uintptr(i)*2))
		if v == 0 {
			break
		}
		s = append(s, v)
	}
	return syscall.UTF16ToString(s)
}

type comDlgFilterSpec struct {
	pszName *uint16
	pszSpec *uint16
}

func pickerModern(ownerHwnd uintptr, title string, pickFolder bool, filterName, filterSpec string) (string, error) {
	hr := win.OleInitialize()
	if hr != win.S_OK && hr != win.S_FALSE {
		return "", fmt.Errorf("OleInitialize 失败: 0x%x", uint32(hr))
	}
	defer win.OleUninitialize()

	var dialog *iFileOpenDialog
	hres := win.CoCreateInstance(&clsidFileOpenDialog, nil, clsctxInprocServer, &iidFileOpenDialog, (*unsafe.Pointer)(unsafe.Pointer(&dialog)))
	if dialog == nil || hrFailed(uintptr(hres)) {
		return "", fmt.Errorf("创建文件选择对话框失败: 0x%x", uint32(hres))
	}
	defer dialog.release()

	var opts uint32
	if hrFailed(comCall(dialog.vtbl.GetOptions, uintptr(unsafe.Pointer(dialog)), uintptr(unsafe.Pointer(&opts)))) {
		return "", errors.New("获取对话框选项失败")
	}
	opts |= fosForceFileSystem
	if pickFolder {
		opts |= fosPickFolders
	}
	if hrFailed(comCall(dialog.vtbl.SetOptions, uintptr(unsafe.Pointer(dialog)), uintptr(opts))) {
		return "", errors.New("设置对话框选项失败")
	}

	if !pickFolder && filterSpec != "" {
		namePtr, _ := syscall.UTF16PtrFromString(filterName)
		specPtr, _ := syscall.UTF16PtrFromString(filterSpec)
		spec := comDlgFilterSpec{pszName: namePtr, pszSpec: specPtr}
		comCall(dialog.vtbl.SetFileTypes, uintptr(unsafe.Pointer(dialog)), 1, uintptr(unsafe.Pointer(&spec)))
	}

	if titlePtr, err := syscall.UTF16PtrFromString(title); err == nil {
		comCall(dialog.vtbl.SetTitle, uintptr(unsafe.Pointer(dialog)), uintptr(unsafe.Pointer(titlePtr)))
	}

	showHR := dialog.show(ownerHwnd)
	if uint32(showHR) == hresultCancelled {
		return "", errPickerCancelled
	}
	if hrFailed(showHR) {
		return "", fmt.Errorf("显示对话框失败: 0x%x", uint32(showHR))
	}

	var item *iShellItem
	if hrFailed(comCall(dialog.vtbl.GetResult, uintptr(unsafe.Pointer(dialog)), uintptr(unsafe.Pointer(&item)))) || item == nil {
		return "", errors.New("获取选择结果失败")
	}
	defer item.release()

	path, ok := item.displayName(sigdnFileSysPath)
	if !ok || path == "" {
		return "", errors.New("获取文件夹路径失败")
	}
	return path, nil
}

func pickFolder(ownerHwnd uintptr, title string) (string, error) {
	return pickerModern(ownerHwnd, title, true, "", "")
}

func pickExecutable(ownerHwnd uintptr, title string) (string, error) {
	return pickerModern(ownerHwnd, title, false, exeFilterName, exeFilterSpec)
}

// pickFiles 打开支持多选的媒体文件选择对话框（图片 / RAW / 视频）。
func pickFiles(ownerHwnd uintptr, title string) ([]string, error) {
	return pickerModernFiles(ownerHwnd, title, mediaFilterName, mediaFilterSpec)
}

func pickerModernFiles(ownerHwnd uintptr, title, filterName, filterSpec string) ([]string, error) {
	hr := win.OleInitialize()
	if hr != win.S_OK && hr != win.S_FALSE {
		return nil, fmt.Errorf("OleInitialize 失败: 0x%x", uint32(hr))
	}
	defer win.OleUninitialize()

	var dialog *iFileOpenDialog
	hres := win.CoCreateInstance(&clsidFileOpenDialog, nil, clsctxInprocServer, &iidFileOpenDialog, (*unsafe.Pointer)(unsafe.Pointer(&dialog)))
	if dialog == nil || hrFailed(uintptr(hres)) {
		return nil, fmt.Errorf("创建文件选择对话框失败: 0x%x", uint32(hres))
	}
	defer dialog.release()

	var opts uint32
	if hrFailed(comCall(dialog.vtbl.GetOptions, uintptr(unsafe.Pointer(dialog)), uintptr(unsafe.Pointer(&opts)))) {
		return nil, errors.New("获取对话框选项失败")
	}
	opts |= fosForceFileSystem | fosAllowMultiSelect
	if hrFailed(comCall(dialog.vtbl.SetOptions, uintptr(unsafe.Pointer(dialog)), uintptr(opts))) {
		return nil, errors.New("设置对话框选项失败")
	}

	filterNamePtr, _ := syscall.UTF16PtrFromString(filterName)
	filterSpecPtr, _ := syscall.UTF16PtrFromString(filterSpec)
	spec := comDlgFilterSpec{pszName: filterNamePtr, pszSpec: filterSpecPtr}
	comCall(dialog.vtbl.SetFileTypes, uintptr(unsafe.Pointer(dialog)), 1, uintptr(unsafe.Pointer(&spec)))

	if titlePtr, err := syscall.UTF16PtrFromString(title); err == nil {
		comCall(dialog.vtbl.SetTitle, uintptr(unsafe.Pointer(dialog)), uintptr(unsafe.Pointer(titlePtr)))
	}

	showHR := dialog.show(ownerHwnd)
	if uint32(showHR) == hresultCancelled {
		return nil, errPickerCancelled
	}
	if hrFailed(showHR) {
		return nil, fmt.Errorf("显示对话框失败: 0x%x", uint32(showHR))
	}

	var arr *iShellItemArray
	if hrFailed(comCall(dialog.vtbl.GetResults, uintptr(unsafe.Pointer(dialog)), uintptr(unsafe.Pointer(&arr)))) || arr == nil {
		return nil, errors.New("获取选择结果失败")
	}
	defer arr.release()

	var paths []string
	for i := 0; i < arr.count(); i++ {
		item := arr.item(i)
		if item == nil {
			continue
		}
		if p, ok := item.displayName(sigdnFileSysPath); ok && p != "" {
			paths = append(paths, p)
		}
		item.release()
	}
	if len(paths) == 0 {
		return nil, errors.New("未获取到任何文件")
	}
	return paths, nil
}
