//go:build !windows

package main

import (
	"path/filepath"
	"testing"

	"nexlab/internal/apppaths"
)

func TestServiceFlagUnsupportedOnNonWindows(t *testing.T) {
	paths := apppaths.Paths{DataDir: t.TempDir(), LogDir: filepath.Join(t.TempDir(), "logs")}
	if code := runServiceCommand("run", paths); code != 2 {
		t.Fatalf("runServiceCommand on non-Windows = %d, want 2", code)
	}
}
