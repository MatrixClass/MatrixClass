package guard_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"nexlab/internal/guard"
)

type exitProcess struct {
	code int
}

func (p *exitProcess) Wait() (int, error) { return p.code, nil }
func (p *exitProcess) Kill() error        { return nil }

type blockingProcess struct {
	exit chan struct{}
	once sync.Once
	code atomic.Int32
}

func newBlockingProcess(code int32) *blockingProcess {
	p := &blockingProcess{exit: make(chan struct{})}
	p.code.Store(code)
	return p
}

func (p *blockingProcess) Wait() (int, error) {
	<-p.exit
	return int(p.code.Load()), nil
}

func (p *blockingProcess) Kill() error {
	p.once.Do(func() {
		p.code.Store(1)
		close(p.exit)
	})
	return nil
}

type delayedExitProcess struct {
	delay time.Duration
	code  int
	exit  chan struct{}
}

func newDelayedExitProcess(delay time.Duration, code int) *delayedExitProcess {
	p := &delayedExitProcess{delay: delay, code: code, exit: make(chan struct{})}
	go func() {
		time.Sleep(delay)
		close(p.exit)
	}()
	return p
}

func (p *delayedExitProcess) Wait() (int, error) { <-p.exit; return p.code, nil }
func (p *delayedExitProcess) Kill() error        { return nil }

func readEvents(t *testing.T, path string) []guard.Event {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read events: %v", err)
	}
	var events []guard.Event
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var ev guard.Event
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			t.Fatalf("decode event %q: %v", line, err)
		}
		events = append(events, ev)
	}
	return events
}

func countEvents(events []guard.Event, kind string) int {
	n := 0
	for _, ev := range events {
		if ev.Event == kind {
			n++
		}
	}
	return n
}

func TestHeartbeatFreshness(t *testing.T) {
	path := filepath.Join(t.TempDir(), "guard", "student.heartbeat")
	now := time.Now()
	if guard.HeartbeatFresh(path, now, time.Second) {
		t.Fatal("missing heartbeat must not be fresh")
	}
	if err := guard.WriteHeartbeat(path, now.Add(-2*time.Second)); err != nil {
		t.Fatalf("write heartbeat: %v", err)
	}
	if guard.HeartbeatFresh(path, now, time.Second) {
		t.Fatal("stale heartbeat must not be fresh")
	}
	if err := guard.WriteHeartbeat(path, now); err != nil {
		t.Fatalf("write heartbeat: %v", err)
	}
	if !guard.HeartbeatFresh(path, now.Add(500*time.Millisecond), time.Second) {
		t.Fatal("recent heartbeat must be fresh")
	}
	age, ok := guard.HeartbeatAge(path, now.Add(time.Second))
	if !ok || age < 900*time.Millisecond {
		t.Fatalf("unexpected heartbeat age ok=%v age=%v", ok, age)
	}
}

func TestStartHeartbeatRefreshesUntilCancelled(t *testing.T) {
	path := filepath.Join(t.TempDir(), "guard", "student.heartbeat")
	ctx, cancel := context.WithCancel(context.Background())
	guard.StartHeartbeat(ctx, path, 10*time.Millisecond)
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if age, ok := guard.HeartbeatAge(path, time.Now()); ok && age < 5*time.Second {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if age, ok := guard.HeartbeatAge(path, time.Now()); !ok || age > 200*time.Millisecond {
		t.Fatalf("heartbeat not written: ok=%v age=%v", ok, age)
	}
	cancel()
}

func TestStartHeartbeatWithProbeSkipsWhenNotAlive(t *testing.T) {
	path := filepath.Join(t.TempDir(), "guard", "student.heartbeat")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	guard.StartHeartbeatWithProbe(ctx, path, 10*time.Millisecond, func() bool { return false })
	time.Sleep(80 * time.Millisecond)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("a frozen client must not refresh the heartbeat: stat err=%v", err)
	}
}

func TestAcquireLockSingleInstance(t *testing.T) {
	path := filepath.Join(t.TempDir(), "guard", "guard.lock")
	lock, err := guard.AcquireLock(path)
	if err != nil {
		t.Fatalf("first lock: %v", err)
	}
	if _, err := guard.AcquireLock(path); !errors.Is(err, guard.ErrAlreadyRunning) {
		t.Fatalf("second lock err=%v, want ErrAlreadyRunning", err)
	}
	lock.Release()
	again, err := guard.AcquireLock(path)
	if err != nil {
		t.Fatalf("lock after release: %v", err)
	}
	again.Release()

	// A lock left behind by a dead pid is taken over.
	if err := os.WriteFile(path, []byte("2147483646"), 0o644); err != nil {
		t.Fatal(err)
	}
	recovered, err := guard.AcquireLock(path)
	if err != nil {
		t.Fatalf("stale lock not recovered: %v", err)
	}
	recovered.Release()
}

func TestSupervisorAutostartOnlyOnFirstLaunchAndPassesArgs(t *testing.T) {
	dir := t.TempDir()
	eventsPath := guard.DefaultEventsPath(dir)
	events, err := guard.NewEventLog(eventsPath, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var mu sync.Mutex
	var launches [][]string
	sup := guard.New(guard.Config{
		StudentPath:  "matrixclass-student",
		StudentArgs:  []string{"-channel", "2"},
		Autostart:    true,
		DataDir:      dir,
		PollInterval: 5 * time.Millisecond,
		StaleAfter:   200 * time.Millisecond,
		Events:       events,
		Launch: func(path string, args []string) (guard.Process, error) {
			mu.Lock()
			launches = append(launches, append([]string(nil), args...))
			mu.Unlock()
			_ = guard.WriteHeartbeat(guard.DefaultHeartbeatPath(dir), time.Now())
			return newBlockingProcess(0), nil
		},
	})
	done := make(chan error, 1)
	go func() { done <- sup.Run(ctx) }()

	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(launches)
		mu.Unlock()
		if n > 0 && guard.HeartbeatFresh(guard.DefaultHeartbeatPath(dir), time.Now(), time.Second) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("run: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(launches) != 1 {
		t.Fatalf("expected one launch, got %v", launches)
	}
	if got := strings.Join(launches[0], " "); got != "-channel 2 -autostart" {
		t.Fatalf("unexpected first launch args: %q", got)
	}
}

func TestSupervisorRestartsCrashingClientUntilGiveUp(t *testing.T) {
	dir := t.TempDir()
	eventsPath := guard.DefaultEventsPath(dir)
	events, err := guard.NewEventLog(eventsPath, nil)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var launches [][]string
	sup := guard.New(guard.Config{
		StudentPath:     "matrixclass-student",
		StudentArgs:     []string{"-channel", "2"},
		Autostart:       true,
		DataDir:         dir,
		PollInterval:    5 * time.Millisecond,
		StaleAfter:      80 * time.Millisecond,
		MaxRestarts:     2,
		RestartWindow:   time.Minute,
		BaseBackoff:     5 * time.Millisecond,
		MaxBackoff:      10 * time.Millisecond,
		MinExitLifetime: 50 * time.Millisecond,
		Events:          events,
		Launch: func(path string, args []string) (guard.Process, error) {
			mu.Lock()
			launches = append(launches, append([]string(nil), args...))
			mu.Unlock()
			return &exitProcess{code: 1}, nil
		},
	})
	if err := sup.Run(context.Background()); !errors.Is(err, guard.ErrGaveUp) {
		t.Fatalf("run err=%v, want ErrGaveUp", err)
	}
	if len(launches) != 3 {
		t.Fatalf("expected initial launch plus 2 restarts, got %d", len(launches))
	}
	if got := strings.Join(launches[0], " "); got != "-channel 2 -autostart" {
		t.Fatalf("first launch args=%q", got)
	}
	if got := strings.Join(launches[1], " "); got != "-channel 2" {
		t.Fatalf("restart args must not repeat -autostart: %q", got)
	}
	evs := readEvents(t, eventsPath)
	if got := countEvents(evs, guard.EventStudentExit); got != 3 {
		t.Fatalf("student_exit events=%d, want 3", got)
	}
	if got := countEvents(evs, guard.EventGiveUp); got != 1 {
		t.Fatalf("give_up events=%d, want 1", got)
	}
	for _, ev := range evs {
		if ev.Event == guard.EventStudentExit && (ev.ExitCode == nil || *ev.ExitCode != 1) {
			t.Fatalf("student_exit must carry exit code 1: %+v", ev)
		}
	}
}

func TestSupervisorTreatsQuickCleanExitAsCrash(t *testing.T) {
	dir := t.TempDir()
	var launches int
	sup := guard.New(guard.Config{
		StudentPath:     "matrixclass-student",
		DataDir:         dir,
		PollInterval:    5 * time.Millisecond,
		StaleAfter:      80 * time.Millisecond,
		MaxRestarts:     1,
		BaseBackoff:     5 * time.Millisecond,
		MaxBackoff:      5 * time.Millisecond,
		MinExitLifetime: time.Second, // exit 0 right away is a duplicate instance / crash, not a password exit
		Launch: func(path string, args []string) (guard.Process, error) {
			launches++
			return &exitProcess{code: 0}, nil
		},
	})
	if err := sup.Run(context.Background()); !errors.Is(err, guard.ErrGaveUp) {
		t.Fatalf("run err=%v, want ErrGaveUp", err)
	}
	if launches != 2 {
		t.Fatalf("launches=%d, want 2", launches)
	}
}

func TestSupervisorAuthorizedExitStopsGuard(t *testing.T) {
	dir := t.TempDir()
	eventsPath := guard.DefaultEventsPath(dir)
	events, _ := guard.NewEventLog(eventsPath, nil)
	var launches int
	sup := guard.New(guard.Config{
		StudentPath:     "matrixclass-student",
		DataDir:         dir,
		PollInterval:    5 * time.Millisecond,
		StaleAfter:      500 * time.Millisecond,
		MinExitLifetime: 20 * time.Millisecond,
		MaxRestarts:     3,
		Events:          events,
		Launch: func(path string, args []string) (guard.Process, error) {
			launches++
			_ = guard.WriteHeartbeat(guard.DefaultHeartbeatPath(dir), time.Now())
			return newDelayedExitProcess(50*time.Millisecond, 0), nil
		},
	})
	if err := sup.Run(context.Background()); err != nil {
		t.Fatalf("run: %v", err)
	}
	if launches != 1 {
		t.Fatalf("authorized exit must not relaunch, launches=%d", launches)
	}
	evs := readEvents(t, eventsPath)
	if got := countEvents(evs, guard.EventStudentExitAuthorized); got != 1 {
		t.Fatalf("authorized exit events=%d, want 1", got)
	}
}

func TestSupervisorRelaunchesHungClientWithStaleHeartbeat(t *testing.T) {
	dir := t.TempDir()
	eventsPath := guard.DefaultEventsPath(dir)
	events, _ := guard.NewEventLog(eventsPath, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var launches atomic.Int32
	var mu sync.Mutex
	var procs []*blockingProcess
	sup := guard.New(guard.Config{
		StudentPath:   "matrixclass-student",
		DataDir:       dir,
		PollInterval:  5 * time.Millisecond,
		StaleAfter:    60 * time.Millisecond,
		MaxRestarts:   5,
		RestartWindow: time.Minute,
		BaseBackoff:   5 * time.Millisecond,
		MaxBackoff:    10 * time.Millisecond,
		Events:        events,
		Launch: func(path string, args []string) (guard.Process, error) {
			launches.Add(1)
			// The client starts fine (fresh heartbeat once) and then hangs:
			// no further refreshes.
			_ = guard.WriteHeartbeat(guard.DefaultHeartbeatPath(dir), time.Now())
			p := newBlockingProcess(0)
			mu.Lock()
			procs = append(procs, p)
			mu.Unlock()
			return p, nil
		},
	})
	done := make(chan error, 1)
	go func() { done <- sup.Run(ctx) }()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && launches.Load() < 2 {
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("run: %v", err)
	}
	if launches.Load() < 2 {
		t.Fatalf("hung client was not relaunched, launches=%d", launches.Load())
	}
	evs := readEvents(t, eventsPath)
	killed := 0
	for _, ev := range evs {
		if ev.Event == guard.EventStudentKilled && ev.Reason == "heartbeat_stale" {
			killed++
		}
	}
	if killed == 0 {
		t.Fatalf("expected a student_killed heartbeat_stale event, got %+v", evs)
	}
	// Release leftover fake processes.
	mu.Lock()
	for _, p := range procs {
		_ = p.Kill()
	}
	mu.Unlock()
}

func TestSupervisorRunsBeforeLaunchHookBeforeEveryLaunch(t *testing.T) {
	dir := t.TempDir()
	events, _ := guard.NewEventLog(guard.DefaultEventsPath(dir), nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var mu sync.Mutex
	var order []string
	var procs []*blockingProcess
	sup := guard.New(guard.Config{
		StudentPath:   "matrixclass-student",
		DataDir:       dir,
		PollInterval:  5 * time.Millisecond,
		StaleAfter:    40 * time.Millisecond,
		MaxRestarts:   5,
		RestartWindow: time.Minute,
		BaseBackoff:   5 * time.Millisecond,
		MaxBackoff:    10 * time.Millisecond,
		Events:        events,
		BeforeLaunch: func() {
			mu.Lock()
			order = append(order, "before")
			mu.Unlock()
		},
		Launch: func(string, []string) (guard.Process, error) {
			mu.Lock()
			order = append(order, "launch")
			p := newBlockingProcess(0)
			procs = append(procs, p)
			mu.Unlock()
			// A hung client started outside the watchdog never refreshes the
			// heartbeat; the hook is what lets the watchdog kill it first.
			return p, nil
		},
	})
	done := make(chan error, 1)
	go func() { done <- sup.Run(ctx) }()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(order)
		mu.Unlock()
		if n >= 4 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("run: %v", err)
	}
	mu.Lock()
	got := append([]string(nil), order...)
	leftover := append([]*blockingProcess(nil), procs...)
	mu.Unlock()
	for _, p := range leftover {
		_ = p.Kill()
	}
	if len(got) < 4 || got[0] != "before" || got[1] != "launch" || got[2] != "before" || got[3] != "launch" {
		t.Fatalf("hook order = %v, want before/launch before/launch", got)
	}
}

func TestSupervisorSkipsLaunchWhenClientAlreadyAlive(t *testing.T) {
	dir := t.TempDir()
	if err := guard.WriteHeartbeat(guard.DefaultHeartbeatPath(dir), time.Now()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
	defer cancel()
	sup := guard.New(guard.Config{
		StudentPath:  "matrixclass-student",
		DataDir:      dir,
		PollInterval: 5 * time.Millisecond,
		StaleAfter:   time.Second,
		Launch: func(path string, args []string) (guard.Process, error) {
			t.Error("guard must not launch a second student while one is alive")
			return &exitProcess{code: 1}, nil
		},
	})
	if err := sup.Run(ctx); err != nil {
		t.Fatalf("run: %v", err)
	}
}

func TestSupervisorRestartOnGiveUpKeepsRetryingSlowly(t *testing.T) {
	dir := t.TempDir()
	eventsPath := guard.DefaultEventsPath(dir)
	events, _ := guard.NewEventLog(eventsPath, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var launches atomic.Int32
	sup := guard.New(guard.Config{
		StudentPath:     "matrixclass-student",
		DataDir:         dir,
		PollInterval:    5 * time.Millisecond,
		StaleAfter:      50 * time.Millisecond,
		MaxRestarts:     1,
		BaseBackoff:     5 * time.Millisecond,
		MaxBackoff:      15 * time.Millisecond,
		MinExitLifetime: 20 * time.Millisecond,
		RestartOnGiveUp: true,
		Events:          events,
		Launch: func(path string, args []string) (guard.Process, error) {
			launches.Add(1)
			return &exitProcess{code: 1}, nil
		},
	})
	done := make(chan error, 1)
	go func() { done <- sup.Run(ctx) }()
	time.Sleep(150 * time.Millisecond)
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("run: %v", err)
	}
	if launches.Load() < 3 {
		t.Fatalf("expected slow retries after give-up, launches=%d", launches.Load())
	}
	evs := readEvents(t, eventsPath)
	if got := countEvents(evs, guard.EventGiveUp); got != 1 {
		t.Fatalf("give_up must be logged once, got %d", got)
	}
}

func TestSupervisorRebootOnGiveUp(t *testing.T) {
	dir := t.TempDir()
	eventsPath := guard.DefaultEventsPath(dir)
	events, _ := guard.NewEventLog(eventsPath, nil)
	reboots := 0
	sup := guard.New(guard.Config{
		StudentPath:     "matrixclass-student",
		DataDir:         dir,
		PollInterval:    5 * time.Millisecond,
		StaleAfter:      50 * time.Millisecond,
		MaxRestarts:     1,
		BaseBackoff:     5 * time.Millisecond,
		MaxBackoff:      5 * time.Millisecond,
		MinExitLifetime: 20 * time.Millisecond,
		RebootOnGiveUp:  true,
		Reboot: func() error {
			reboots++
			return nil
		},
		Events: events,
		Launch: func(path string, args []string) (guard.Process, error) {
			return &exitProcess{code: 1}, nil
		},
	})
	if err := sup.Run(context.Background()); !errors.Is(err, guard.ErrGaveUp) {
		t.Fatalf("run err=%v, want ErrGaveUp", err)
	}
	if reboots != 1 {
		t.Fatalf("reboots=%d, want 1", reboots)
	}
	evs := readEvents(t, eventsPath)
	if got := countEvents(evs, guard.EventReboot); got != 1 {
		t.Fatalf("reboot events=%d, want 1", got)
	}
}

func TestRebootDisabledByDefault(t *testing.T) {
	dir := t.TempDir()
	rebooted := false
	sup := guard.New(guard.Config{
		StudentPath:     "matrixclass-student",
		DataDir:         dir,
		PollInterval:    5 * time.Millisecond,
		StaleAfter:      50 * time.Millisecond,
		MaxRestarts:     1,
		BaseBackoff:     5 * time.Millisecond,
		MaxBackoff:      5 * time.Millisecond,
		MinExitLifetime: 20 * time.Millisecond,
		Reboot: func() error {
			rebooted = true
			return nil
		},
		Launch: func(path string, args []string) (guard.Process, error) {
			return &exitProcess{code: 1}, nil
		},
	})
	if err := sup.Run(context.Background()); !errors.Is(err, guard.ErrGaveUp) {
		t.Fatalf("run err=%v, want ErrGaveUp", err)
	}
	if rebooted {
		t.Fatal("reboot must stay off unless reboot_on_give_up is enabled")
	}
}

func TestFileConfigRoundTripAndDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "guard", "config.json")
	if cfg := guard.LoadFileConfig(path); cfg.RestartOnGiveUp || cfg.RebootOnGiveUp || cfg.MaxRestarts != 0 {
		t.Fatalf("missing config must default to safe values: %+v", cfg)
	}
	want := guard.FileConfig{RestartOnGiveUp: true, RebootOnGiveUp: false, MaxRestarts: 3}
	if err := guard.SaveFileConfig(path, want); err != nil {
		t.Fatal(err)
	}
	if got := guard.LoadFileConfig(path); got != want {
		t.Fatalf("config round trip got %+v want %+v", got, want)
	}
	if err := os.WriteFile(path, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if cfg := guard.LoadFileConfig(path); cfg.RestartOnGiveUp || cfg.RebootOnGiveUp {
		t.Fatalf("malformed config must fall back to safe defaults: %+v", cfg)
	}
}

func TestSupervisorHonoursPolicyFileAtGiveUp(t *testing.T) {
	dir := t.TempDir()
	cfgPath := guard.DefaultConfigPath(dir)
	if err := guard.SaveFileConfig(cfgPath, guard.FileConfig{RestartOnGiveUp: true, RebootOnGiveUp: false, MaxRestarts: 1}); err != nil {
		t.Fatal(err)
	}
	eventsPath := guard.DefaultEventsPath(dir)
	events, err := guard.NewEventLog(eventsPath, nil)
	if err != nil {
		t.Fatal(err)
	}
	var launches atomic.Int32
	sup := guard.New(guard.Config{
		StudentPath:     "matrixclass-student",
		DataDir:         dir,
		PollInterval:    5 * time.Millisecond,
		StaleAfter:      50 * time.Millisecond,
		MaxRestarts:     1,
		BaseBackoff:     5 * time.Millisecond,
		MaxBackoff:      15 * time.Millisecond,
		MinExitLifetime: 20 * time.Millisecond,
		Events:          events,
		Launch: func(path string, args []string) (guard.Process, error) {
			launches.Add(1)
			return &exitProcess{code: 1}, nil
		},
	})
	// The policy file alone (no RestartOnGiveUp in Config) must keep the guard
	// retrying once the budget is spent; it is re-read at give-up time.
	done := make(chan error, 1)
	go func() { done <- sup.Run(context.Background()) }()
	time.Sleep(200 * time.Millisecond)
	select {
	case err := <-done:
		t.Fatalf("guard returned early with %v; policy file restart_on_give_up was ignored", err)
	default:
	}
	if launches.Load() < 3 {
		t.Fatalf("policy file restart_on_give_up should keep retrying, launches=%d", launches.Load())
	}
	evs := readEvents(t, eventsPath)
	if got := countEvents(evs, guard.EventGiveUp); got != 1 {
		t.Fatalf("give_up must be logged once, got %d", got)
	}
	if got := countEvents(evs, guard.EventStudentStarted); got < 2 {
		t.Fatalf("expected relaunches after give-up, starts=%d", got)
	}
}
