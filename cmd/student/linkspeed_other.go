//go:build !windows

package main

// shortcut: only Windows reports the NIC link speed; Linux cards show no speed.
func linkSpeedMbps(string, string) int { return 0 }
