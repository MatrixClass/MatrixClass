//go:build !windows

package control

// noopFocusGuard is used where no low-level keyboard hook is available. The
// forced full-screen window still stays on top and unclosable, so the class
// keeps running even though shortcuts are not swallowed.
type noopFocusGuard struct{ active bool }

func newPlatformFocusGuard() FocusGuard { return &noopFocusGuard{} }

func (g *noopFocusGuard) Enable() error  { g.active = true; return nil }
func (g *noopFocusGuard) Disable() error { g.active = false; return nil }
func (g *noopFocusGuard) Active() bool   { return g.active }
