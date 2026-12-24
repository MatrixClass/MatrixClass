//go:build windows

package control

import (
	"errors"
	"fmt"
	"os"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const internetSettingsKey = `Software\Microsoft\Windows\CurrentVersion\Internet Settings`

const (
	internetOptionRefresh         = 37
	internetOptionSettingsChanged = 39
)

var (
	wininetDLL             = windows.NewLazySystemDLL("wininet.dll")
	procInternetSetOptionW = wininetDLL.NewProc("InternetSetOptionW")
)

// SetBlockProxy points the Windows per-user (WinINET) proxy at addr so that
// browsers and other system-proxy clients route through the classroom filter
// proxy, which then refuses every request. The previous settings are saved
// once to <dataDir>/netblock-proxy.json for RestoreBlockProxy. It only opens
// the current user's registry key, so no administrator rights are needed.
func SetBlockProxy(dataDir, addr string) error {
	path := blockProxyPath(dataDir)
	if path == "" {
		return ErrProxyStateDirMissing
	}
	key, err := registry.OpenKey(registry.CURRENT_USER, internetSettingsKey, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf("control: open internet settings: %w", err)
	}
	defer key.Close()

	if _, statErr := os.Stat(path); errors.Is(statErr, os.ErrNotExist) {
		backup := readCurrentProxy(key)
		if err := saveProxyBackup(path, backup); err != nil {
			return fmt.Errorf("control: save system proxy backup: %w", err)
		}
	} else if statErr != nil {
		return fmt.Errorf("control: stat system proxy backup: %w", statErr)
	}

	if err := key.SetDWordValue("ProxyEnable", 1); err != nil {
		return fmt.Errorf("control: enable system proxy: %w", err)
	}
	if err := key.SetStringValue("ProxyServer", addr); err != nil {
		return fmt.Errorf("control: set system proxy: %w", err)
	}
	// Bypass only the local machine: every other host (including intranet
	// names) must pass through the filter proxy while the block is active.
	if err := key.SetStringValue("ProxyOverride", "localhost;127.0.0.1"); err != nil {
		return fmt.Errorf("control: set proxy override: %w", err)
	}
	notifyProxyChanged()
	return nil
}

// RestoreBlockProxy puts back the WinINET proxy values saved by SetBlockProxy
// and removes the backup. Without a saved backup it does nothing.
func RestoreBlockProxy(dataDir string) error {
	path := blockProxyPath(dataDir)
	if path == "" {
		return nil
	}
	backup, err := loadProxyBackup(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("control: read system proxy backup: %w", err)
	}
	key, err := registry.OpenKey(registry.CURRENT_USER, internetSettingsKey, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf("control: open internet settings: %w", err)
	}
	defer key.Close()

	enable := uint32(0)
	if backup.ProxyEnable {
		enable = 1
	}
	if err := key.SetDWordValue("ProxyEnable", enable); err != nil {
		return fmt.Errorf("control: restore ProxyEnable: %w", err)
	}
	if backup.ProxyServerSet {
		if err := key.SetStringValue("ProxyServer", backup.ProxyServer); err != nil {
			return fmt.Errorf("control: restore ProxyServer: %w", err)
		}
	} else if err := key.DeleteValue("ProxyServer"); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return fmt.Errorf("control: delete ProxyServer: %w", err)
	}
	if backup.ProxyOverrideSet {
		if err := key.SetStringValue("ProxyOverride", backup.ProxyOverride); err != nil {
			return fmt.Errorf("control: restore ProxyOverride: %w", err)
		}
	} else if err := key.DeleteValue("ProxyOverride"); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return fmt.Errorf("control: delete ProxyOverride: %w", err)
	}
	notifyProxyChanged()
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("control: remove system proxy backup: %w", err)
	}
	return nil
}

// BlockProxyActive reports whether a saved block-proxy state exists.
func BlockProxyActive(dataDir string) bool {
	path := blockProxyPath(dataDir)
	if path == "" {
		return false
	}
	_, err := os.Stat(path)
	return err == nil
}

func readCurrentProxy(key registry.Key) proxyBackup {
	var backup proxyBackup
	if v, _, err := key.GetIntegerValue("ProxyEnable"); err == nil {
		backup.ProxyEnable = v != 0
	}
	if s, _, err := key.GetStringValue("ProxyServer"); err == nil {
		backup.ProxyServer, backup.ProxyServerSet = s, true
	}
	if s, _, err := key.GetStringValue("ProxyOverride"); err == nil {
		backup.ProxyOverride, backup.ProxyOverrideSet = s, true
	}
	return backup
}

// notifyProxyChanged tells running WinINET clients to reload the proxy
// configuration immediately instead of on their next restart.
func notifyProxyChanged() {
	_, _, _ = procInternetSetOptionW.Call(0, internetOptionSettingsChanged, 0, 0)
	_, _, _ = procInternetSetOptionW.Call(0, internetOptionRefresh, 0, 0)
}
