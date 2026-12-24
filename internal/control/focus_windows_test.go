//go:build windows

package control

import "testing"

func TestWindowsBroadcastKeyGuardBlocksSwitchers(t *testing.T) {
	cases := []struct {
		name string
		msg  uintptr
		key  kbdllHookStruct
		want bool
	}{
		{"alt+tab", wmSysKeyDown, kbdllHookStruct{vkCode: focusVKTab, flags: llkhfAltDown}, true},
		{"plain tab", wmKeyDown, kbdllHookStruct{vkCode: focusVKTab}, false},
		{"win key", wmKeyDown, kbdllHookStruct{vkCode: focusVKLWin}, true},
		{"right win key", wmKeyDown, kbdllHookStruct{vkCode: focusVKRWin}, true},
		{"alt+f4", wmSysKeyDown, kbdllHookStruct{vkCode: focusVKF4, flags: llkhfAltDown}, true},
		{"alt+escape", wmSysKeyDown, kbdllHookStruct{vkCode: focusVKEscape, flags: llkhfAltDown}, true},
		{"plain escape", wmSysKeyDown, kbdllHookStruct{vkCode: focusVKEscape}, false},
		{"typing", wmKeyDown, kbdllHookStruct{vkCode: 'A'}, false},
		{"key release", 0x0101, kbdllHookStruct{vkCode: focusVKTab, flags: llkhfAltDown}, false},
	}
	for _, tc := range cases {
		if got := shouldBlockBroadcastKey(tc.msg, &tc.key); got != tc.want {
			t.Fatalf("%s: shouldBlockBroadcastKey = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestWindowsBroadcastKeyGuardRejectsNullHookData(t *testing.T) {
	if shouldBlockBroadcastKey(wmKeyDown, nil) {
		t.Fatal("nil low-level keyboard hook data must not be blocked")
	}
}
