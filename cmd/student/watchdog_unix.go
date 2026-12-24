//go:build !windows

package main

import (
	"log"
	"syscall"

	"nexlab/internal/apppaths"
)

// detachProcessAttr starts the hidden watchdog in its own session so it
// survives the client exiting or being killed from the desktop session.
func detachProcessAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setsid: true}
}

// runServiceCommand is Windows only. On Linux the supervisor is systemd (see
// packaging/linux) and the embedded watchdog; keep the flag harmless.
func runServiceCommand(cmd string, _ apppaths.Paths) int {
	log.Printf("service: -service %q 仅在 Windows 上可用；Linux 由 systemd 服务或内嵌守护负责", cmd)
	return 2
}
