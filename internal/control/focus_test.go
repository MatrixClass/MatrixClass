//go:build !windows

package control

import "testing"

func TestFocusGuardToggle(t *testing.T) {
	guard := NewFocusGuard()
	if guard.Active() {
		t.Fatal("a fresh focus guard must be idle")
	}
	if err := guard.Enable(); err != nil {
		t.Fatalf("enable: %v", err)
	}
	if !guard.Active() {
		t.Fatal("guard should be active after Enable")
	}
	if err := guard.Enable(); err != nil {
		t.Fatalf("second enable: %v", err)
	}
	if err := guard.Disable(); err != nil {
		t.Fatalf("disable: %v", err)
	}
	if guard.Active() {
		t.Fatal("guard should be idle after Disable")
	}
	if err := guard.Disable(); err != nil {
		t.Fatalf("second disable: %v", err)
	}
}
