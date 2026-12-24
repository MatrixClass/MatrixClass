//go:build !windows

package exitpass

// SecurePath returns an empty path outside Windows; Legacy remains in use.
func SecurePath() string { return "" }
