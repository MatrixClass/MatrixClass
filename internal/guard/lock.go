package guard

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// ErrAlreadyRunning is returned when another live guard holds the lock.
var ErrAlreadyRunning = errors.New("guard: another guard instance is already running")

// Lock is a pid-file single-instance lock. A lock left behind by a dead
// process is taken over on the next start.
type Lock struct {
	path string
}

// AcquireLock creates the lock file or reports ErrAlreadyRunning when its
// recorded pid is still alive.
func AcquireLock(path string) (*Lock, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	for attempt := 0; attempt < 2; attempt++ {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err == nil {
			_, _ = f.WriteString(strconv.Itoa(os.Getpid()))
			_ = f.Close()
			return &Lock{path: path}, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, err
		}
		raw, readErr := os.ReadFile(path)
		if readErr == nil {
			pid, convErr := strconv.Atoi(strings.TrimSpace(string(raw)))
			if convErr == nil && pid > 0 && processAlive(pid) {
				return nil, ErrAlreadyRunning
			}
		}
		_ = os.Remove(path)
	}
	return nil, ErrAlreadyRunning
}

// Release removes the lock file.
func (l *Lock) Release() {
	if l == nil || l.path == "" {
		return
	}
	_ = os.Remove(l.path)
	l.path = ""
}
