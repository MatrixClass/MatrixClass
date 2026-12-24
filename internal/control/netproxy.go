package control

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

// netBlockProxyFile is the file (under the student's data directory) that
// remembers the system proxy settings from before "禁止上网" switched them to
// the local classroom filter proxy. Restoring reads it back.
const netBlockProxyFile = "netblock-proxy.json"

// ErrProxyControlUnsupported reports that this platform has no automatic
// system proxy switch, so "禁止上网" only enforces the local filter proxy.
var ErrProxyControlUnsupported = errors.New("control: automatic system proxy switching is only supported on Windows")

// ErrProxyStateDirMissing reports a missing data directory for the proxy backup.
var ErrProxyStateDirMissing = errors.New("control: data directory required to save system proxy state")

// proxyBackup stores the WinINET proxy values that were in effect before the
// classroom block. *Set records whether the value existed so restore can
// delete values that were absent instead of writing empty strings.
type proxyBackup struct {
	ProxyEnable      bool   `json:"proxy_enable"`
	ProxyServer      string `json:"proxy_server"`
	ProxyServerSet   bool   `json:"proxy_server_set"`
	ProxyOverride    string `json:"proxy_override"`
	ProxyOverrideSet bool   `json:"proxy_override_set"`
}

// blockProxyPath returns the backup file path under dataDir, or "" when the
// data directory is unknown.
func blockProxyPath(dataDir string) string {
	if dataDir == "" {
		return ""
	}
	return filepath.Join(dataDir, netBlockProxyFile)
}

// saveProxyBackup writes the backup atomically so a crash never leaves a
// truncated file (a lost backup would strand the original proxy settings).
func saveProxyBackup(path string, b proxyBackup) error {
	raw, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func loadProxyBackup(path string) (proxyBackup, error) {
	var b proxyBackup
	raw, err := os.ReadFile(path)
	if err != nil {
		return b, err
	}
	err = json.Unmarshal(raw, &b)
	return b, err
}
