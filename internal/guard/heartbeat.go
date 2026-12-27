// Package guard implements the MatrixClass student watchdog. There is no
// separate program: the student executable runs the watchdog itself (a hidden
// copy started with "-watchdog", or the Windows service "-service run").
//
// The student client refreshes a heartbeat file while it runs; the watchdog
// treats a fresh heartbeat as proof of life and relaunches the client when the
// heartbeat goes stale or the supervised process exits unexpectedly. The
// watchdog refreshes a second heartbeat of its own so the client can notice a
// killed watchdog and start a new copy.
package guard

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	// DefaultHeartbeatInterval is how often the student client refreshes its
	// heartbeat file.
	DefaultHeartbeatInterval = 2 * time.Second
	// DefaultStaleAfter is how old a heartbeat may get before the guard
	// considers the student client hung or dead.
	DefaultStaleAfter = 20 * time.Second

	heartbeatFileName         = "student.heartbeat"
	watchdogHeartbeatFileName = "watchdog.heartbeat"
	eventsFileName            = "events.jsonl"
	configFileName            = "config.json"
	lockFileName              = "guard.lock"
)

// DefaultHeartbeatPath returns the heartbeat file location for a data dir.
func DefaultHeartbeatPath(dataDir string) string {
	return filepath.Join(dataDir, "guard", heartbeatFileName)
}

// WatchdogHeartbeatPath returns the heartbeat file the watchdog itself
// refreshes. The client watches it and starts a new watchdog when it goes
// stale (the watchdog was killed).
func WatchdogHeartbeatPath(dataDir string) string {
	return filepath.Join(dataDir, "guard", watchdogHeartbeatFileName)
}

// DefaultEventsPath returns the guard event log for a data dir.
func DefaultEventsPath(dataDir string) string {
	return filepath.Join(dataDir, "guard", eventsFileName)
}

// DefaultConfigPath returns the optional guard configuration file.
func DefaultConfigPath(dataDir string) string {
	return filepath.Join(dataDir, "guard", configFileName)
}

// DefaultLockPath returns the guard single-instance lock file.
func DefaultLockPath(dataDir string) string {
	return filepath.Join(dataDir, "guard", lockFileName)
}

// WriteHeartbeat atomically records now in the heartbeat file.
func WriteHeartbeat(path string, now time.Time) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(strconv.FormatInt(now.UnixMilli(), 10)), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// HeartbeatAge reports how long ago the heartbeat file was written.
func HeartbeatAge(path string, now time.Time) (time.Duration, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	ms, err := strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 64)
	if err != nil {
		return 0, false
	}
	return now.Sub(time.UnixMilli(ms)), true
}

// HeartbeatFresh reports whether the heartbeat file is recent enough for the
// student client to count as alive. A small amount of clock skew is tolerated.
func HeartbeatFresh(path string, now time.Time, staleAfter time.Duration) bool {
	if staleAfter <= 0 {
		staleAfter = DefaultStaleAfter
	}
	age, ok := HeartbeatAge(path, now)
	if !ok {
		return false
	}
	if age < 0 {
		return true
	}
	return age <= staleAfter
}

// StartHeartbeat writes the heartbeat immediately and then every interval
// until ctx is cancelled. Failures are ignored: a missing heartbeat only makes
// the guard relaunch the client, which the single-instance lock turns into a
// harmless no-op.
func StartHeartbeat(ctx context.Context, path string, interval time.Duration) {
	StartHeartbeatWithProbe(ctx, path, interval, nil)
}

// StartHeartbeatWithProbe is StartHeartbeat for a client that must also be
// responsive: while alive reports false the heartbeat is not refreshed, so a
// frozen window goes stale and the watchdog restarts the client.
func StartHeartbeatWithProbe(ctx context.Context, path string, interval time.Duration, alive func() bool) {
	if interval <= 0 {
		interval = DefaultHeartbeatInterval
	}
	if alive == nil {
		alive = func() bool { return true }
	}
	if alive() {
		_ = WriteHeartbeat(path, time.Now())
	}
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if alive() {
					_ = WriteHeartbeat(path, time.Now())
				}
			}
		}
	}()
}
