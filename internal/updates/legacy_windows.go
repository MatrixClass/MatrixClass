//go:build windows

package updates

import "golang.org/x/sys/windows"

// LegacyWindows reports Windows 7/8.1, whose builds need go-legacy-win7.
func LegacyWindows() bool {
	major, _, _ := windows.RtlGetNtVersionNumbers()
	return major < 10
}
