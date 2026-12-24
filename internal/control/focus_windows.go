//go:build windows

package control

import (
	"fmt"
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	focusVKEscape  = 0x1B
	focusVKTab     = 0x09
	focusVKControl = 0x11
	focusVKLWin    = 0x5B
	focusVKRWin    = 0x5C
	focusVKF4      = 0x73
)

// WindowsFocusGuard is a low-level keyboard hook that swallows the shortcuts
// used to leave a forced full-screen broadcast. It coexists with the lock hook:
// both are WH_KEYBOARD_LL hooks on their own threads.
type WindowsFocusGuard struct {
	mu       sync.Mutex
	active   bool
	hook     uintptr
	threadID uint32
	doneCh   chan struct{}
}

func newPlatformFocusGuard() FocusGuard {
	return &WindowsFocusGuard{}
}

// NewWindowsFocusGuard exposes the guard for callers that need the concrete type.
func NewWindowsFocusGuard() *WindowsFocusGuard {
	return &WindowsFocusGuard{}
}

func (g *WindowsFocusGuard) Enable() error {
	g.mu.Lock()
	if g.active {
		g.mu.Unlock()
		return nil
	}
	doneCh := make(chan struct{})
	g.doneCh = doneCh
	g.active = true
	g.mu.Unlock()

	readyCh := make(chan error, 1)
	go g.runHookLoop(readyCh, doneCh)
	if err := <-readyCh; err != nil {
		g.mu.Lock()
		if g.doneCh == doneCh {
			g.active = false
			g.doneCh = nil
		}
		g.mu.Unlock()
		return err
	}
	return nil
}

func (g *WindowsFocusGuard) Disable() error {
	g.mu.Lock()
	if !g.active {
		g.mu.Unlock()
		return nil
	}
	tid := g.threadID
	doneCh := g.doneCh
	g.active = false
	g.doneCh = nil
	g.mu.Unlock()

	if tid != 0 {
		_, _, _ = procPostThreadMessageW.Call(uintptr(tid), wmQuit, 0, 0)
	}
	if doneCh != nil {
		<-doneCh
	}
	return nil
}

func (g *WindowsFocusGuard) Active() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.active
}

func (g *WindowsFocusGuard) runHookLoop(readyCh chan<- error, doneCh chan struct{}) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(doneCh)

	tid := windows.GetCurrentThreadId()
	cb := syscall.NewCallback(func(nCode int32, wParam uintptr, lParam *kbdllHookStruct) uintptr {
		if nCode >= 0 && shouldBlockBroadcastKey(wParam, lParam) {
			return 1
		}
		ret, _, _ := procCallNextHookEx.Call(0, uintptr(nCode), wParam, uintptr(unsafe.Pointer(lParam)))
		return ret
	})

	// Force this thread's message queue into existence so a WM_QUIT posted as
	// soon as threadID is published cannot be dropped.
	var peek win32Msg
	_, _, _ = procPeekMessageW.Call(uintptr(unsafe.Pointer(&peek)), 0, wmUser, wmUser, pmNoRemove)

	hook, _, err := procSetWindowsHookExW.Call(whKeyboardLL, cb, 0, 0)
	if hook == 0 {
		readyCh <- fmt.Errorf("control: SetWindowsHookExW failed: %w", err)
		return
	}

	g.mu.Lock()
	if g.doneCh != doneCh {
		g.mu.Unlock()
		_, _, _ = procUnhookWindowsHookEx.Call(hook)
		readyCh <- nil
		return
	}
	g.hook = hook
	g.threadID = tid
	g.mu.Unlock()

	readyCh <- nil

	var msg win32Msg
	for {
		ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(ret) <= 0 {
			break
		}
	}

	_, _, _ = procUnhookWindowsHookEx.Call(hook)
	g.mu.Lock()
	if g.threadID == tid {
		g.hook = 0
		g.threadID = 0
	}
	g.mu.Unlock()
}

// shouldBlockBroadcastKey reports whether a key event is a window-switching
// shortcut that must be swallowed while a forced full-screen broadcast runs.
// Plain typing, Ctrl+C and friends pass through untouched.
func shouldBlockBroadcastKey(wParam uintptr, kb *kbdllHookStruct) bool {
	if kb == nil {
		return false
	}
	if wParam != wmKeyDown && wParam != wmSysKeyDown {
		return false
	}
	altDown := (kb.flags & llkhfAltDown) != 0
	switch kb.vkCode {
	case focusVKLWin, focusVKRWin:
		return true
	case focusVKTab:
		return altDown
	case focusVKEscape:
		if altDown {
			return true
		}
		// Ctrl+Esc opens the Start menu, the second half of Alt+Tab's escape.
		ctrlState, _, _ := procGetKeyState.Call(focusVKControl)
		return (int16(ctrlState) & -32768) != 0
	case focusVKF4:
		return altDown
	default:
		return false
	}
}
