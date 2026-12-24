package control

import (
	"os"
	"path/filepath"
	"testing"
)

func TestProxyBackupRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), netBlockProxyFile)
	want := proxyBackup{
		ProxyEnable:      true,
		ProxyServer:      "10.0.0.1:8080",
		ProxyServerSet:   true,
		ProxyOverride:    "*.intra.local",
		ProxyOverrideSet: true,
	}
	if err := saveProxyBackup(path, want); err != nil {
		t.Fatalf("saveProxyBackup: %v", err)
	}
	got, err := loadProxyBackup(path)
	if err != nil {
		t.Fatalf("loadProxyBackup: %v", err)
	}
	if got != want {
		t.Fatalf("round trip mismatch: got %+v want %+v", got, want)
	}
	if raw, err := os.ReadFile(path); err != nil || len(raw) == 0 {
		t.Fatalf("backup file missing or empty: %v", err)
	}
}

func TestBlockProxyPathNeedsDataDir(t *testing.T) {
	if got := blockProxyPath(""); got != "" {
		t.Fatalf("blockProxyPath(\"\") = %q", got)
	}
	if got := blockProxyPath("/tmp/mc-data"); got != filepath.Join("/tmp/mc-data", netBlockProxyFile) {
		t.Fatalf("unexpected path %q", got)
	}
}
