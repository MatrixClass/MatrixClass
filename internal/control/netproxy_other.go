//go:build !windows

package control

import "os"

// SetBlockProxy is a no-op outside Windows: other platforms have no single
// per-user system proxy switch that a student process may change, so
// "禁止上网" falls back to the local filter proxy only.
func SetBlockProxy(dataDir, addr string) error {
	return ErrProxyControlUnsupported
}

// RestoreBlockProxy is a no-op outside Windows.
func RestoreBlockProxy(dataDir string) error { return nil }

// BlockProxyActive reports whether a saved block-proxy state exists.
func BlockProxyActive(dataDir string) bool {
	path := blockProxyPath(dataDir)
	if path == "" {
		return false
	}
	_, err := os.Stat(path)
	return err == nil
}
