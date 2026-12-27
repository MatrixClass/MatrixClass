//go:build windows

package main

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// killStaleClients terminates the other copies of this executable before the
// embedded watchdog launches a client. A hung client still holds the
// single-instance lock, so the new copy would exit at once and the frozen
// window would stay forever.
func killStaleClients() {
	self, err := os.Executable()
	if err != nil {
		return
	}
	image := filepath.Base(self)
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return
	}
	defer windows.CloseHandle(snap)
	me := uint32(os.Getpid())
	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	for err = windows.Process32First(snap, &entry); err == nil; err = windows.Process32Next(snap, &entry) {
		if entry.ProcessID == me || !strings.EqualFold(syscall.UTF16ToString(entry.ExeFile[:]), image) {
			continue
		}
		h, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, entry.ProcessID)
		if err != nil {
			continue
		}
		_ = windows.TerminateProcess(h, 1)
		windows.CloseHandle(h)
	}
}
