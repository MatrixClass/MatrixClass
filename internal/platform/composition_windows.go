//go:build windows

package platform

import (
	"sync"
	"syscall"

	"golang.org/x/sys/windows"
)

var procDwmEnableComposition = syscall.NewLazyDLL("dwmapi.dll").NewProc("DwmEnableComposition")

const (
	dwmEcDisableComposition = 0
	dwmEcEnableComposition  = 1
)

// basicTheme counts the captures that run with DWM composition off. Windows 7
// shows the "change colour scheme for performance?" prompt while the screen is
// captured, and Basic stops it; composition comes back once the last capture
// stops, as Mythware's capture library does.
type basicTheme struct {
	mu   sync.Mutex
	refs int
	set  func(off bool)
}

func (b *basicTheme) acquire() func() {
	b.mu.Lock()
	b.refs++
	if b.refs == 1 {
		b.set(true)
	}
	b.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			b.mu.Lock()
			b.refs--
			if b.refs == 0 {
				b.set(false)
			}
			b.mu.Unlock()
		})
	}
}

var captureTheme = &basicTheme{set: func(off bool) {
	if err := procDwmEnableComposition.Find(); err != nil {
		return
	}
	if off {
		_, _, _ = procDwmEnableComposition.Call(dwmEcDisableComposition)
	} else {
		_, _, _ = procDwmEnableComposition.Call(dwmEcEnableComposition)
	}
}}

// AcquireBasicTheme switches Windows 7 to the Basic colour scheme while the
// screen is being captured (monitoring, remote control, screen demo, teacher
// broadcast) and returns the func that restores Aero. Composition is always
// on since Windows 8, so the call does nothing there.
func AcquireBasicTheme() func() {
	if major, _, _ := windows.RtlGetNtVersionNumbers(); major >= 10 {
		return func() {}
	}
	return captureTheme.acquire()
}
