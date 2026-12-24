//go:build !windows

package guard

import (
	"os/exec"
	"runtime"
)

// defaultReboot restarts the machine on give-up. Only invoked when the
// administrator enabled reboot_on_give_up in guard/config.json.
func defaultReboot() error {
	if runtime.GOOS != "darwin" {
		if path, err := exec.LookPath("systemctl"); err == nil {
			if err := exec.Command(path, "reboot").Run(); err == nil {
				return nil
			}
		}
	}
	path, err := exec.LookPath("shutdown")
	if err != nil {
		return err
	}
	return exec.Command(path, "-r", "now").Run()
}
