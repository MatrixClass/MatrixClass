//go:build windows

package platform

import (
	"syscall"

	"golang.org/x/sys/windows"
)

var procDwmEnableComposition = syscall.NewLazyDLL("dwmapi.dll").NewProc("DwmEnableComposition")

const (
	dwmEcDisableComposition = 0
	dwmEcEnableComposition  = 1
)

// PreferBasicTheme disables DWM composition, forcing the Windows 7 Basic colour
// scheme, so Windows 7 no longer shows the "change colour scheme for
// performance?" prompt while the classroom client runs. Composition is always
// on since Windows 8 and the call is a no-op there. The returned func restores
// composition; it is nil when nothing was changed.
func PreferBasicTheme() func() {
	if major, _, _ := windows.RtlGetNtVersionNumbers(); major >= 10 {
		return nil
	}
	if err := procDwmEnableComposition.Find(); err != nil {
		return nil
	}
	if hr, _, _ := procDwmEnableComposition.Call(dwmEcDisableComposition); int32(hr) < 0 {
		return nil
	}
	return func() {
		_, _, _ = procDwmEnableComposition.Call(dwmEcEnableComposition)
	}
}
