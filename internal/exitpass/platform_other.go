//go:build !windows

package exitpass

import "os"

func isWindows() bool { return false }

// hardenPath is a no-op outside Windows; legacy user-level paths keep their
// existing permissions there.
func hardenPath(string, bool) error { return nil }

func replaceFile(src, dst string) error { return os.Rename(src, dst) }

func elevateSaveHash(string) (error, bool) { return nil, false }
func elevateClearPassword() (error, bool)  { return nil, false }
