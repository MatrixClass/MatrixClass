//go:build !windows

package platform

// AcquireBasicTheme is a no-op outside Windows.
func AcquireBasicTheme() func() { return func() {} }
