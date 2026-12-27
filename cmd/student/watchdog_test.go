package main

import (
	"context"
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"nexlab/internal/apppaths"
	"nexlab/internal/guard"
)

// TestMain lets the test binary play the roles of the "-watchdog" copy and of
// the client it supervises, so the embedded watchdog can be exercised end to
// end without building the real GUI binary.
//
//	MC_WATCHDOG_TEST_DIR set + MC_WATCHDOG_TEST_STUDENT=1 -> fake client
//	MC_WATCHDOG_TEST_DIR set                              -> watchdog role
func TestMain(m *testing.M) {
	if dir := os.Getenv("MC_WATCHDOG_TEST_DIR"); dir != "" {
		paths := apppaths.Paths{DataDir: dir, LogDir: filepath.Join(dir, "logs")}
		// The watchdog relaunches the client with "-no-watchdog"; the env var
		// is inherited by both roles, the argument tells them apart.
		if os.Getenv("MC_WATCHDOG_TEST_STUDENT") == "1" && hasArg(os.Args[1:], "-no-watchdog") {
			os.Exit(fakeClientForTest(dir))
		}
		// Same arguments runWatchdog sees after main parsed "-watchdog --".
		os.Args = []string{os.Args[0], "--", "-channel", "7"}
		flag.CommandLine = flag.NewFlagSet(os.Args[0], flag.ExitOnError)
		flag.Parse()
		os.Exit(runWatchdog(paths))
	}
	os.Exit(m.Run())
}

// fakeClientForTest emulates a client: the first launch "crashes" (exit 7,
// heartbeat gone), the second stays up long enough to count as a real run and
// exits 0 like the exit password does.
func hasArg(args []string, want string) bool {
	for _, a := range args {
		if a == want {
			return true
		}
	}
	return false
}

func fakeClientForTest(dataDir string) int {
	runsPath := filepath.Join(dataDir, "runs")
	f, err := os.OpenFile(runsPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return 1
	}
	_, _ = f.WriteString("run\n")
	f.Close()
	raw, _ := os.ReadFile(runsPath)
	runs := strings.Count(string(raw), "run\n")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	guard.StartHeartbeat(ctx, guard.DefaultHeartbeatPath(dataDir), 100*time.Millisecond)
	if runs == 1 {
		time.Sleep(300 * time.Millisecond)
		cancel()
		_ = os.Remove(guard.DefaultHeartbeatPath(dataDir))
		return 7
	}
	time.Sleep(3500 * time.Millisecond)
	cancel()
	return 0
}

func TestWatchdogCommandLine(t *testing.T) {
	got := watchdogCommandLine([]string{"-channel", "3", "-id", "stu-9"})
	want := []string{"-watchdog", "--", "-channel", "3", "-id", "stu-9"}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("watchdogCommandLine = %v, want %v", got, want)
	}
}

func TestSupervisedArgsAddsNoWatchdogOnce(t *testing.T) {
	got := supervisedArgs([]string{"-channel", "3"})
	if strings.Join(got, " ") != "-channel 3 -no-watchdog" {
		t.Fatalf("supervisedArgs = %v", got)
	}
	again := supervisedArgs(got)
	if strings.Join(again, " ") != "-channel 3 -no-watchdog" {
		t.Fatalf("supervisedArgs not idempotent: %v", again)
	}
}

func TestWatchdogNeedsRespawn(t *testing.T) {
	dir := t.TempDir()
	hb := guard.WatchdogHeartbeatPath(dir)
	now := time.Now()
	if !watchdogNeedsRespawn(hb, now, 20*time.Second) {
		t.Fatal("missing watchdog heartbeat must count as stale")
	}
	if err := guard.WriteHeartbeat(hb, now); err != nil {
		t.Fatal(err)
	}
	if watchdogNeedsRespawn(hb, now.Add(5*time.Second), 20*time.Second) {
		t.Fatal("fresh watchdog heartbeat must not trigger a respawn")
	}
	if !watchdogNeedsRespawn(hb, now.Add(25*time.Second), 20*time.Second) {
		t.Fatal("stale watchdog heartbeat must trigger a respawn")
	}
}

// TestEmbeddedWatchdogRelaunchesClient runs the "-watchdog" role end to end:
// the fake client crashes once, the watchdog relaunches it, then the client
// exits 0 after a real run and the watchdog stops.
func TestEmbeddedWatchdogRelaunchesClient(t *testing.T) {
	if testing.Short() {
		t.Skip("end-to-end watchdog test takes about ten seconds")
	}
	dir := t.TempDir()
	// The watchdog kills other copies of its own image before launching a
	// client (a hung client holds the single-instance lock), so it must not
	// run under the test binary's name.
	self, err := os.Executable()
	if err != nil {
		t.Fatalf("locate test binary: %v", err)
	}
	watchdog := filepath.Join(dir, "matrixclass-watchdog-test.exe")
	raw, err := os.ReadFile(self)
	if err != nil {
		t.Fatalf("read test binary: %v", err)
	}
	if err := os.WriteFile(watchdog, raw, 0o755); err != nil {
		t.Fatalf("copy test binary: %v", err)
	}
	cmd := exec.Command(watchdog)
	cmd.Env = append(os.Environ(), "MC_WATCHDOG_TEST_DIR="+dir, "MC_WATCHDOG_TEST_STUDENT=1")
	if err := cmd.Start(); err != nil {
		t.Fatalf("start watchdog: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("watchdog exit: %v", err)
		}
	case <-time.After(40 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatal("watchdog did not exit after the authorized client exit")
	}

	runs, err := os.ReadFile(filepath.Join(dir, "runs"))
	if err != nil {
		t.Fatalf("read runs: %v", err)
	}
	if got := strings.Count(string(runs), "run\n"); got != 2 {
		t.Fatalf("client launched %d times, want 2 (crash then authorized exit)", got)
	}
	events, err := os.ReadFile(guard.DefaultEventsPath(dir))
	if err != nil {
		t.Fatalf("read events: %v", err)
	}
	for _, want := range []string{`"student_started"`, `"student_exit"`, `"student_exit_authorized"`} {
		if !strings.Contains(string(events), want) {
			t.Fatalf("events log missing %s:\n%s", want, events)
		}
	}
}
