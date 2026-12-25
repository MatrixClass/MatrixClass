//go:build windows

package control

import (
	"os"
	"path/filepath"
	"testing"
)

func TestVerifyExecutableAcceptsCatalogSignedSystemBinary(t *testing.T) {
	info, err := verifyExecutable(`C:\Windows\System32\cmd.exe`)
	if err != nil || !info.Valid {
		t.Fatalf("cmd.exe (catalog-signed) not accepted: %+v err=%v", info, err)
	}
}

func TestVerifyExecutableRejectsUnsignedCopy(t *testing.T) {
	dir := t.TempDir()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	// A copy under another name is not in any catalog and carries no embedded
	// signature, so it must not verify.
	dst := filepath.Join(dir, "cmd.exe")
	if err := os.WriteFile(dst, data[:4096], 0o644); err != nil {
		t.Fatal(err)
	}
	info, err := verifyExecutable(dst)
	if err != nil {
		t.Fatalf("verifyExecutable: %v", err)
	}
	if info.Valid {
		t.Fatalf("unsigned copy accepted: %+v", info)
	}
}
