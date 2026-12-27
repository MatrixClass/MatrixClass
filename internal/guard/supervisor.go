package guard

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// ErrGaveUp is returned by Run when the restart budget is exhausted and the
// configuration does not ask the guard to keep retrying.
var ErrGaveUp = errors.New("guard: student client keeps failing, giving up")

// Process is a supervised student process.
type Process interface {
	// Wait blocks until the process exits and returns its exit code.
	Wait() (int, error)
	// Kill terminates the process.
	Kill() error
}

// Launcher starts the student executable.
type Launcher func(path string, args []string) (Process, error)

// Config controls the supervisor. Zero values pick the defaults documented
// next to each field.
type Config struct {
	// StudentPath is the student client executable.
	StudentPath string
	// StudentArgs are passed to every launch.
	StudentArgs []string
	// Autostart adds -autostart to the first launch (logon start).
	Autostart bool
	// DataDir is the MatrixClass data directory. The heartbeat, event log and
	// configuration live under <DataDir>/guard.
	DataDir string
	// HeartbeatPath overrides <DataDir>/guard/student.heartbeat.
	HeartbeatPath string
	// ConfigPath is the guard config file re-read when the restart budget is
	// spent, so a classroom policy pushed after the guard started takes
	// effect. Defaults to <DataDir>/guard/config.json.
	ConfigPath string

	// PollInterval is the supervision tick. Default 2s.
	PollInterval time.Duration
	// StaleAfter is how old the student heartbeat may get before the client
	// counts as hung and gets relaunched. Default 20s.
	StaleAfter time.Duration
	// MaxRestarts is the restart budget per RestartWindow. Default 5.
	MaxRestarts int
	// RestartWindow is the budget window. Default 5m.
	RestartWindow time.Duration
	// BaseBackoff and MaxBackoff shape the exponential delay between
	// restarts. Defaults 1s and 30s.
	BaseBackoff time.Duration
	MaxBackoff  time.Duration
	// StableAfter is how long a client must stay alive before the backoff
	// resets to BaseBackoff. Default 60s.
	StableAfter time.Duration
	// MinExitLifetime is the minimum runtime for a clean exit (code 0) to be
	// treated as an authorized exit (exit password). A process that exits 0
	// almost immediately is treated as a crash/duplicate instance instead.
	// Default 3s.
	MinExitLifetime time.Duration
	// RestartOnGiveUp keeps retrying at MaxBackoff after the budget is spent
	// instead of returning ErrGaveUp. Default false.
	RestartOnGiveUp bool
	// RebootOnGiveUp invokes Reboot once when the budget is spent. Default
	// false.
	RebootOnGiveUp bool
	// BeforeLaunch runs right before each launch. The embedded watchdog uses
	// it to kill a hung client that still holds the single-instance lock.
	BeforeLaunch func()

	// Clock, Launcher and Reboot are injectable for tests.
	Now    func() time.Time
	Launch Launcher
	Reboot func() error
	// Events receives every event. Nil discards events.
	Events *EventLog
}

// Supervisor watches the student client and restarts it when needed.
type Supervisor struct {
	cfg Config
}

// New normalizes cfg and returns a supervisor.
func New(cfg Config) *Supervisor {
	if cfg.PollInterval <= 0 {
		cfg.PollInterval = 2 * time.Second
	}
	if cfg.StaleAfter <= 0 {
		cfg.StaleAfter = DefaultStaleAfter
	}
	if cfg.MaxRestarts <= 0 {
		cfg.MaxRestarts = 5
	}
	if cfg.RestartWindow <= 0 {
		cfg.RestartWindow = 5 * time.Minute
	}
	if cfg.BaseBackoff <= 0 {
		cfg.BaseBackoff = time.Second
	}
	if cfg.MaxBackoff <= 0 {
		cfg.MaxBackoff = 30 * time.Second
	}
	if cfg.MaxBackoff < cfg.BaseBackoff {
		cfg.MaxBackoff = cfg.BaseBackoff
	}
	if cfg.StableAfter <= 0 {
		cfg.StableAfter = 60 * time.Second
	}
	if cfg.MinExitLifetime <= 0 {
		cfg.MinExitLifetime = 3 * time.Second
	}
	if cfg.HeartbeatPath == "" && cfg.DataDir != "" {
		cfg.HeartbeatPath = DefaultHeartbeatPath(cfg.DataDir)
	}
	if cfg.ConfigPath == "" && cfg.DataDir != "" {
		cfg.ConfigPath = DefaultConfigPath(cfg.DataDir)
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Launch == nil {
		cfg.Launch = launchExec
	}
	if cfg.Reboot == nil {
		cfg.Reboot = defaultReboot
	}
	return &Supervisor{cfg: cfg}
}

func (s *Supervisor) log(ev Event) {
	if s.cfg.Events == nil {
		return
	}
	_ = s.cfg.Events.Append(ev)
}

type exitResult struct {
	code int
	err  error
}

// Run supervises the student client until ctx is cancelled (returns nil), the
// client exits cleanly after an authorized exit (returns nil), or the restart
// budget is exhausted (returns ErrGaveUp).
func (s *Supervisor) Run(ctx context.Context) error {
	cfg := s.cfg
	now := cfg.Now
	heartbeatPath := cfg.HeartbeatPath
	s.log(Event{Event: EventGuardStart, Message: cfg.StudentPath})

	var (
		child        Process
		exitCh       chan exitResult
		startedAt    time.Time
		attempts     int
		backoff      = cfg.BaseBackoff
		nextAttempt  time.Time
		restarts     []time.Time
		killing      bool
		gaveUpLogged bool
	)

	ticker := time.NewTicker(cfg.PollInterval)
	defer ticker.Stop()

	for {
		nowT := now()

		// Reap a finished child without blocking the tick.
		if exitCh != nil {
			select {
			case res := <-exitCh:
				life := nowT.Sub(startedAt)
				reason := "exited"
				if killing {
					reason = "killed"
				}
				child, exitCh, killing = nil, nil, false
				code := res.code
				if res.err == nil && code == 0 && life >= cfg.MinExitLifetime {
					s.log(Event{Event: EventStudentExitAuthorized, ExitCode: &code, Message: "退出密码已确认，守护退出"})
					return nil
				}
				s.log(Event{Event: EventStudentExit, Reason: reason, ExitCode: &code, Message: errText(res.err)})
				nextAttempt = nowT.Add(backoff)
				backoff = nextBackoff(backoff, cfg.MaxBackoff)
			default:
			}
		}

		fresh := HeartbeatFresh(heartbeatPath, nowT, cfg.StaleAfter)

		switch {
		case exitCh != nil:
			// Supervised child is running: check its heartbeat.
			if !fresh && !killing && nowT.Sub(startedAt) >= cfg.StaleAfter {
				killing = true
				s.log(Event{Event: EventStudentKilled, Reason: "heartbeat_stale", Attempt: attempts})
				_ = child.Kill()
			} else if fresh && nowT.Sub(startedAt) >= cfg.StableAfter {
				backoff = cfg.BaseBackoff
			}
		case fresh:
			// A client is alive (for instance it was started before the guard
			// or outlived a killed guard). Nothing to launch.
			backoff = cfg.BaseBackoff
		case nowT.Before(nextAttempt):
			// Waiting for the backoff to elapse.
		default:
			restarts = pruneRestarts(restarts, nowT.Add(-cfg.RestartWindow))
			if len(restarts) >= cfg.MaxRestarts {
				restartOnGiveUp, rebootOnGiveUp := s.giveUpPolicy()
				if !restartOnGiveUp {
					s.log(Event{Event: EventGiveUp, Attempt: attempts, Message: fmt.Sprintf("窗口内已重启 %d 次，停止守望", len(restarts))})
					if rebootOnGiveUp {
						msg := "重启预算耗尽，按配置重启本机"
						if err := cfg.Reboot(); err != nil {
							msg = "重启命令失败: " + err.Error()
						}
						s.log(Event{Event: EventReboot, Message: msg})
					}
					return ErrGaveUp
				}
				if !gaveUpLogged {
					s.log(Event{Event: EventGiveUp, Attempt: attempts, Message: "重启预算耗尽，按配置慢速重试"})
					gaveUpLogged = true
				}
				// Slow retry: wait MaxBackoff and start a fresh budget so the
				// next attempt happens instead of spinning on the spent one.
				nextAttempt = nowT.Add(cfg.MaxBackoff)
				restarts = nil
				break
			}
			if attempts > 0 {
				restarts = append(restarts, nowT)
			}
			args := append([]string(nil), cfg.StudentArgs...)
			if cfg.Autostart && attempts == 0 {
				args = append(args, "-autostart")
			}
			attempts++
			if cfg.BeforeLaunch != nil {
				cfg.BeforeLaunch()
			}
			p, err := cfg.Launch(cfg.StudentPath, args)
			if err != nil {
				s.log(Event{Event: EventLaunchFailed, Attempt: attempts, Message: err.Error()})
				nextAttempt = nowT.Add(backoff)
				backoff = nextBackoff(backoff, cfg.MaxBackoff)
				break
			}
			child = p
			startedAt = nowT
			ch := make(chan exitResult, 1)
			exitCh = ch
			go func(p Process, ch chan exitResult) {
				code, err := p.Wait()
				ch <- exitResult{code: code, err: err}
			}(p, ch)
			s.log(Event{Event: EventStudentStarted, Attempt: attempts, Message: strings.Join(args, " ")})
		}

		select {
		case <-ctx.Done():
			s.log(Event{Event: EventGuardStop})
			return nil
		case <-ticker.C:
		}
	}
}

// giveUpPolicy resolves what to do when the restart budget is spent. The
// config file, when present, wins: it is what the teacher policy updates.
func (s *Supervisor) giveUpPolicy() (restartOnGiveUp, rebootOnGiveUp bool) {
	if s.cfg.ConfigPath != "" {
		if _, err := os.Stat(s.cfg.ConfigPath); err == nil {
			fc := LoadFileConfig(s.cfg.ConfigPath)
			return fc.RestartOnGiveUp, fc.RebootOnGiveUp
		}
	}
	return s.cfg.RestartOnGiveUp, s.cfg.RebootOnGiveUp
}

func pruneRestarts(restarts []time.Time, cutoff time.Time) []time.Time {
	kept := restarts[:0]
	for _, t := range restarts {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	return kept
}

func nextBackoff(current, max time.Duration) time.Duration {
	next := current * 2
	if next <= 0 || next > max {
		return max
	}
	return next
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// execProcess adapts *exec.Cmd to Process.
type execProcess struct {
	cmd *exec.Cmd
}

func (p *execProcess) Wait() (int, error) {
	err := p.cmd.Wait()
	if err == nil {
		return 0, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode(), nil
	}
	return -1, err
}

func (p *execProcess) Kill() error {
	if p.cmd.Process == nil {
		return nil
	}
	return p.cmd.Process.Kill()
}

func launchExec(path string, args []string) (Process, error) {
	cmd := exec.Command(path, args...)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &execProcess{cmd: cmd}, nil
}
