//go:build windows

package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"github.com/lxn/win"
	"golang.org/x/sys/windows"
)

// 删重复项要能反悔：一律走 Windows 回收站，不做 os.Remove 那种永久删除。
//
// 主路径用 IFileOperation + FOFX_RECYCLEONDELETE：这个标志的语义是"必须进回收站"，
// 放不进去（配额不够、卷不支持）就失败，不会悄悄改成永久删除。
// 只有 COM 不可用时才退回 SHFileOperationW（FOF_ALLOWUNDO），后者在回收站容量不足
// 时仍可能直接删掉，属于尽力而为的兜底。

var (
	clsidFileOperation = win.CLSID{Data1: 0x3AD05575, Data2: 0x8857, Data3: 0x4850, Data4: [8]byte{0x92, 0x77, 0x11, 0xB8, 0x5B, 0xDB, 0x8E, 0x09}}
	iidFileOperation   = win.IID{Data1: 0x947AAB5F, Data2: 0x0A5C, Data3: 0x4C13, Data4: [8]byte{0xB4, 0xD6, 0x4B, 0xF7, 0x83, 0x6F, 0xC9, 0xF8}}

	modshell32 = windows.NewLazySystemDLL("shell32.dll")
	modole32   = windows.NewLazySystemDLL("ole32.dll")

	procSHCreateItemFromParsingName = modshell32.NewProc("SHCreateItemFromParsingName")
	procSHFileOperationW            = modshell32.NewProc("SHFileOperationW")
	procCoInitializeEx              = modole32.NewProc("CoInitializeEx")
	procCoUninitialize              = modole32.NewProc("CoUninitialize")
)

const (
	coinitApartmentThreaded = 0x2
	rpcEChangedMode         = 0x80010106

	foDelete = 0x0003 // SHFileOperation: 删除

	fofSilent         = 0x0004
	fofNoConfirmation = 0x0010
	fofAllowUndo      = 0x0040
	fofNoErrorUI      = 0x0400

	fofxRecycleOnDelete = 0x00080000 // 没进回收站就算失败
	fofxAddUndoRecord   = 0x20000000
)

// iFileOperation 只列到用得上的方法；vtable 顺序必须与 shobjidl.h 一致。
type iFileOperationVtbl struct {
	QueryInterface          uintptr
	AddRef                  uintptr
	Release                 uintptr
	Advise                  uintptr
	Unadvise                uintptr
	SetOperationFlags       uintptr
	SetProgressMessage      uintptr
	SetProgressDialog       uintptr
	SetProperties           uintptr
	SetOwnerWindow          uintptr
	ApplyPropertiesToItem   uintptr
	ApplyPropertiesToItems  uintptr
	RenameItem              uintptr
	RenameItems             uintptr
	MoveItem                uintptr
	MoveItems               uintptr
	CopyItem                uintptr
	CopyItems               uintptr
	DeleteItem              uintptr
	DeleteItems             uintptr
	NewItem                 uintptr
	PerformOperations       uintptr
	GetAnyOperationsAborted uintptr
	GetProgressDialog       uintptr
}

type iFileOperation struct {
	vtbl *iFileOperationVtbl
}

func (op *iFileOperation) release() {
	if op != nil && op.vtbl != nil {
		comCall(op.vtbl.Release, uintptr(unsafe.Pointer(op)))
	}
}

// shFileOpStructW 对应 SHFILEOPSTRUCTW，字段顺序与对齐由 Go 自动补齐
// （pFrom 落在 16、fAnyOperationsAborted 落在 36、总长 56）。
type shFileOpStructW struct {
	hwnd                  uintptr
	wFunc                 uint32
	pFrom                 *uint16
	pTo                   *uint16
	fFlags                uint16
	fAnyOperationsAborted int32
	hNameMappings         uintptr
	lpszProgressTitle     *uint16
}

// recycleTarget 记住调用方传入的写法：内部一律用绝对路径操作，
// 回报时还原成原样，调用方才能用返回值去比对列表里的 path。
type recycleTarget struct {
	orig string
	abs  string
}

// recycleFiles 把 paths 移入回收站，返回真正移走的路径（文件已不存在的也算处理完）。
func recycleFiles(paths []string) []string {
	want := make([]recycleTarget, 0, len(paths))
	seen := make(map[string]bool, len(paths))
	for _, p := range paths {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		abs := p
		if a, err := filepath.Abs(p); err == nil {
			abs = a
		}
		// Windows 路径不区分大小写，同一文件只处理一次。
		key := strings.ToLower(abs)
		if seen[key] {
			continue
		}
		seen[key] = true
		want = append(want, recycleTarget{orig: p, abs: abs})
	}

	pending := make([]string, 0, len(want))
	missing := make(map[string]bool, len(want))
	for _, t := range want {
		if _, err := os.Stat(t.abs); err != nil {
			// 磁盘上已经没有了：当成处理完，界面别留幽灵项。
			missing[t.abs] = true
			continue
		}
		pending = append(pending, t.abs)
	}

	moved := make(map[string]bool, len(pending))
	if len(pending) > 0 {
		for _, p := range recycleBatch(pending) {
			moved[p] = true
		}
	}

	out := make([]string, 0, len(want))
	for _, t := range want {
		if moved[t.abs] || missing[t.abs] {
			out = append(out, t.orig)
		}
	}
	return out
}

// recycleBatch 先整批交给 IFileOperation，失败项再逐个走 SHFileOperation 兜底。
func recycleBatch(paths []string) []string {
	moved := make(map[string]bool, len(paths))
	if !recycleViaFileOperation(paths, moved) {
		for _, p := range paths {
			if moved[p] {
				continue
			}
			if recycleViaSHFileOperation(p) {
				moved[p] = true
			}
		}
	}
	out := make([]string, 0, len(moved))
	for _, p := range paths {
		if moved[p] {
			out = append(out, p)
		}
	}
	return out
}

// recycleViaFileOperation 用 IFileOperation 批量删除，返回 COM 是否可用。
// 返回值只表示"这条路走通了"，具体哪几个文件进了回收站由 moved 记录（按磁盘状态核对）。
func recycleViaFileOperation(paths []string, moved map[string]bool) bool {
	// IFileOperation 是套间线程对象：先锁一个线程并初始化为 STA，
	// 避免调用方线程已经是 MTA 时创建失败。
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	hr, _, _ := procCoInitializeEx.Call(0, coinitApartmentThreaded)
	if int32(hr) < 0 && uint32(hr) != rpcEChangedMode {
		return false
	}
	if int32(hr) >= 0 {
		defer procCoUninitialize.Call()
	}

	var op *iFileOperation
	createHR := win.CoCreateInstance(&clsidFileOperation, nil, clsctxInprocServer, &iidFileOperation, (*unsafe.Pointer)(unsafe.Pointer(&op)))
	if op == nil || hrFailed(uintptr(createHR)) {
		return false
	}
	defer op.release()

	flags := uint32(fofSilent | fofNoConfirmation | fofNoErrorUI | fofxRecycleOnDelete | fofxAddUndoRecord)
	if hrFailed(comCall(op.vtbl.SetOperationFlags, uintptr(unsafe.Pointer(op)), uintptr(flags))) {
		return false
	}

	items := make([]*iShellItem, 0, len(paths))
	defer func() {
		for _, it := range items {
			it.release()
		}
	}()
	queued := make([]string, 0, len(paths))
	for _, p := range paths {
		p16, err := syscall.UTF16PtrFromString(p)
		if err != nil {
			continue
		}
		var item *iShellItem
		hr, _, _ := procSHCreateItemFromParsingName.Call(
			uintptr(unsafe.Pointer(p16)), 0,
			uintptr(unsafe.Pointer(&iidShellItem)),
			uintptr(unsafe.Pointer(&item)),
		)
		if hrFailed(hr) || item == nil {
			continue
		}
		items = append(items, item)
		if hrFailed(comCall(op.vtbl.DeleteItem, uintptr(unsafe.Pointer(op)), uintptr(unsafe.Pointer(item)), 0)) {
			continue
		}
		queued = append(queued, p)
	}
	if len(queued) == 0 {
		return true
	}
	// PerformOperations 的返回值不能当成逐项结果：一个文件被占用也会整体返回失败，
	// 而其余文件其实已经进了回收站。以调用后的磁盘状态为准。
	comCall(op.vtbl.PerformOperations, uintptr(unsafe.Pointer(op)))
	for _, p := range queued {
		if _, err := os.Stat(p); os.IsNotExist(err) {
			moved[p] = true
		}
	}
	return true
}

// recycleViaSHFileOperation 是 COM 不可用时的兜底，一次只能处理一个文件。
func recycleViaSHFileOperation(path string) bool {
	p16, err := syscall.UTF16FromString(path)
	if err != nil {
		return false
	}
	// pFrom 必须是双 NUL 结尾的路径列表。
	from := append(p16, 0)
	op := shFileOpStructW{
		wFunc:  foDelete,
		pFrom:  &from[0],
		fFlags: fofSilent | fofNoConfirmation | fofNoErrorUI | fofAllowUndo,
	}
	// 返回值为 Win32 错误码（不是 HRESULT），0 表示成功。
	ret, _, _ := procSHFileOperationW.Call(uintptr(unsafe.Pointer(&op)))
	if ret != 0 || op.fAnyOperationsAborted != 0 {
		return false
	}
	_, err = os.Stat(path)
	return os.IsNotExist(err)
}
