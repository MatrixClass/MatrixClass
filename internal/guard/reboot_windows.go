//go:build windows

package guard

import "os/exec"

// defaultReboot schedules a forced restart shortly after give-up. Only invoked
// when the administrator enabled reboot_on_give_up in guard/config.json.
func defaultReboot() error {
	return exec.Command("shutdown.exe", "/r", "/t", "5", "/f", "/c", "MatrixClass guard: student client failed to stay running").Run()
}
