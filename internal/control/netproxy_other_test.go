//go:build !windows

package control

import (
	"errors"
	"testing"
)

func TestSetBlockProxyUnsupportedOutsideWindows(t *testing.T) {
	dir := t.TempDir()
	if err := SetBlockProxy(dir, "127.0.0.1:39104"); !errors.Is(err, ErrProxyControlUnsupported) {
		t.Fatalf("SetBlockProxy error = %v, want ErrProxyControlUnsupported", err)
	}
	if BlockProxyActive(dir) {
		t.Fatal("unsupported platform must not report an active block proxy")
	}
	if err := RestoreBlockProxy(dir); err != nil {
		t.Fatalf("RestoreBlockProxy must be a no-op: %v", err)
	}
	if err := RestoreBlockProxy(""); err != nil {
		t.Fatalf("RestoreBlockProxy with empty data dir must be a no-op: %v", err)
	}
}
