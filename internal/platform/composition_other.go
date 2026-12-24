//go:build !windows

package platform

// PreferBasicTheme is a no-op outside Windows.
func PreferBasicTheme() func() { return nil }
