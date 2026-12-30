//go:build windows

package control

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

const wmClose = 0x0010

var (
	procEnumWindows              = user32DLL.NewProc("EnumWindows")
	procPostMessageW             = user32DLL.NewProc("PostMessageW")
	procGetWindowThreadProcessID = user32DLL.NewProc("GetWindowThreadProcessId")
	procIsWindowVisible          = user32DLL.NewProc("IsWindowVisible")
	procGetWindowTextLengthW     = user32DLL.NewProc("GetWindowTextLengthW")
	// One callback per job: windows.NewCallback allocates a slot, and a
	// close-all visits windows hundreds of times.
	enumCallback = windows.NewCallback(visitWindow)
	windowPIDs   map[uint32]bool
	closePID     uint32
)

// visitWindow records the owner of every visible, titled top-level window, or
// sends it WM_CLOSE when closePID is set.
func visitWindow(hwnd uintptr, _ uintptr) uintptr {
	if visible, _, _ := procIsWindowVisible.Call(hwnd); visible == 0 {
		return 1
	}
	if length, _, _ := procGetWindowTextLengthW.Call(hwnd); length == 0 {
		return 1
	}
	var owner uint32
	procGetWindowThreadProcessID.Call(hwnd, uintptr(unsafe.Pointer(&owner)))
	if owner == 0 {
		return 1
	}
	if closePID != 0 {
		if owner == closePID {
			procPostMessageW.Call(hwnd, wmClose, 0, 0)
		}
		return 1
	}
	windowPIDs[owner] = true
	return 1
}

// requestClose asks every top-level window of pid to close the way its X
// button does, so an app with unsaved work still gets to cancel.
func requestClose(pid uint32) {
	closePID, windowPIDs = pid, nil
	procEnumWindows.Call(enumCallback, 0)
	closePID = 0
}

// platformVisibleProgramPIDs returns the processes that own a visible top-level
// window: the programs a student is actually looking at. A close-all spares
// everything else (services, tray agents, input methods, VMware Tools), which
// 极域 gets for free by only ever closing windows. nil means "unknown", and the
// caller then treats every process as a program.
func platformVisibleProgramPIDs() map[uint32]bool {
	windowPIDs = make(map[uint32]bool, 64)
	procEnumWindows.Call(enumCallback, 0)
	pids := windowPIDs
	windowPIDs = nil
	if len(pids) == 0 {
		return nil
	}
	return pids
}
