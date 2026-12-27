//go:build !windows

package main

// shortcut: on Linux a hung client that still holds the single-instance lock
// is not killed before the embedded watchdog relaunches; only systemd's
// Restart=always path is covered. Add a /proc scan when a Linux hang is seen.
func killStaleClients() {}
