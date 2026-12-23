//go:build windows

package student

import (
	"syscall"

	"github.com/egoist/mygo"

	"nexlab/internal/updates"
)

var (
	procSetWindowRgn       = syscall.NewLazyDLL("user32.dll").NewProc("SetWindowRgn")
	procCreateRoundRectRgn = syscall.NewLazyDLL("gdi32.dll").NewProc("CreateRoundRectRgn")
)

// roundBarRegion clips the floating bar to a rounded rectangle on Windows
// 7/8.1: they have no DirectComposition, so the window has no per-pixel
// alpha and the corners the view leaves unpainted show black.
// shortcut: the window size is taken in DIPs as pixels (96 DPI).
func roundBarRegion(w *mygo.Window, width, height int, radius float64) {
	if w == nil || !updates.LegacyWindows() {
		return
	}
	hwnd := w.NativeHandle()
	if hwnd == 0 {
		return
	}
	var rgn uintptr
	if radius > 0 {
		d := uintptr(radius * 2)
		rgn, _, _ = procCreateRoundRectRgn.Call(0, 0, uintptr(width+1), uintptr(height+1), d, d)
	}
	procSetWindowRgn.Call(hwnd, rgn, 1) // the system owns rgn; 0 clears the region
}

func clearBarRegion(w *mygo.Window) { roundBarRegion(w, 0, 0, 0) }
