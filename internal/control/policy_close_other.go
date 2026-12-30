//go:build !windows

package control

// requestClose has nothing to ask without Windows messages: non-Windows
// programs are just terminated after the grace period.
func requestClose(uint32) {}

// platformVisibleProgramPIDs has no window concept off Windows: every process
// counts as a program, so only the protected and kept ones survive.
func platformVisibleProgramPIDs() map[uint32]bool { return nil }
