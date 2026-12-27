//go:build windows

package main

import (
	"sync/atomic"
	"syscall"
	"unsafe"

	"github.com/egoist/mygo"
)

// uiWindow is the main window handle once it exists; 0 during startup.
var uiWindow atomic.Uintptr

var procSendMessageTimeout = syscall.NewLazyDLL("user32.dll").NewProc("SendMessageTimeoutW")

func setUIWindow(w *mygo.Window) {
	if w != nil {
		uiWindow.Store(w.NativeHandle())
	}
}

// uiResponsive reports whether the UI thread is still pumping messages. A
// frozen window stops the heartbeat, so the service or embedded watchdog
// restarts the client instead of leaving it "未响应" forever.
func uiResponsive() bool {
	h := uiWindow.Load()
	if h == 0 {
		return true
	}
	var res uintptr
	const smtoAbortIfHung = 0x0002
	r, _, _ := procSendMessageTimeout.Call(h, 0, 0, 0, smtoAbortIfHung, 1000, uintptr(unsafe.Pointer(&res)))
	return r != 0
}
