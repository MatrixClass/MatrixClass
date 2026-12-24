package control

// FocusGuard blocks the shortcuts a student would use to switch away from a
// forced full-screen broadcast (Alt+Tab, Win, Alt+F4, Alt+Esc, Ctrl+Esc).
//
// It is intentionally best-effort: a low-level keyboard hook covers the usual
// escape hatches, and the window is also kept always-on-top and unclosable, so
// one bypassed shortcut is not enough to hide the class. Non-Windows platforms
// return a no-op guard.
type FocusGuard interface {
	// Enable starts blocking window-switching shortcuts. Repeated calls are
	// cheap and idempotent.
	Enable() error
	// Disable stops blocking and releases the hook.
	Disable() error
	// Active reports whether the guard is currently blocking.
	Active() bool
}

// NewFocusGuard returns the platform focus guard.
func NewFocusGuard() FocusGuard {
	return newPlatformFocusGuard()
}
