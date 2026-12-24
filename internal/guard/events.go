package guard

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Event kinds written to the guard event log (events.jsonl).
const (
	EventGuardStart            = "guard_start"
	EventGuardStop             = "guard_stop"
	EventStudentStarted        = "student_started"
	EventStudentExit           = "student_exit"
	EventStudentExitAuthorized = "student_exit_authorized"
	EventStudentKilled         = "student_killed"
	EventLaunchFailed          = "launch_failed"
	EventGiveUp                = "give_up"
	EventReboot                = "reboot_requested"
)

// Event is one line of the guard event log. The log is an append-only JSONL
// file so teachers can see when a student client was killed or crashed.
type Event struct {
	Time     time.Time `json:"time"`
	Event    string    `json:"event"`
	Reason   string    `json:"reason,omitempty"`
	ExitCode *int      `json:"exit_code,omitempty"`
	Attempt  int       `json:"attempt,omitempty"`
	Message  string    `json:"message,omitempty"`
}

// EventLog appends events to a JSONL file. A nil *EventLog discards events.
type EventLog struct {
	mu   sync.Mutex
	path string
	now  func() time.Time
}

// NewEventLog creates an event log writing to path.
func NewEventLog(path string, now func() time.Time) (*EventLog, error) {
	if now == nil {
		now = time.Now
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	return &EventLog{path: path, now: now}, nil
}

// Append writes one JSON line to the log.
func (l *EventLog) Append(ev Event) error {
	if l == nil {
		return nil
	}
	if ev.Time.IsZero() {
		ev.Time = l.now()
	}
	line, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	f, err := os.OpenFile(l.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(append(line, '\n'))
	return err
}

// FileConfig is the optional administrator configuration stored in
// <DataDir>/guard/config.json (also written by the teacher policy when the
// classroom enables "连续失败后重启").
type FileConfig struct {
	// RestartOnGiveUp keeps retrying slowly after the restart budget is
	// exhausted instead of exiting the guard. Off by default.
	RestartOnGiveUp bool `json:"restart_on_give_up"`
	// RebootOnGiveUp reboots the machine when the restart budget is exhausted.
	// Off by default: it is disruptive in a shared classroom.
	RebootOnGiveUp bool `json:"reboot_on_give_up"`
	// MaxRestarts overrides the default restart budget (5 per 5 minutes).
	MaxRestarts int `json:"max_restarts,omitempty"`
}

// LoadFileConfig reads the guard configuration, returning zero defaults when
// the file is missing or malformed.
func LoadFileConfig(path string) FileConfig {
	var cfg FileConfig
	raw, err := os.ReadFile(path)
	if err != nil {
		return cfg
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return FileConfig{}
	}
	return cfg
}

// SaveFileConfig writes the guard configuration atomically.
func SaveFileConfig(path string, cfg FileConfig) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
