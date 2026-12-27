package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"nexlab/internal/apppaths"
	"nexlab/internal/guard"
	"nexlab/internal/logging"
)

// The student executable carries its own watchdog. There is no separate
// matrixclass-guard program to install: the client launches a hidden copy of
// itself with "-watchdog", and that copy keeps the client running through
// guard.Supervisor (heartbeat staleness, crash restarts with backoff, exit
// password clean exit, give-up policy from <DataDir>/guard/config.json and the
// event log <DataDir>/guard/events.jsonl).
//
// On Windows the same executable is also the service host
// (matrixclass-student.exe -service run): the service starts the client in the
// active console session at boot and brings it back when it is killed.
// On Linux it is packaged as a systemd service (helper supervise on a Linux
// session, Restart=...) plus the XDG autostart entry.

// watchdogKeeperInterval is how often the client checks the watchdog
// heartbeat, and watchdogRespawnGap the minimum time between two spawns.
const (
	watchdogKeeperInterval = 5 * time.Second
	watchdogRespawnGap     = 15 * time.Second
)

// studentExecutable returns this executable's path. The watchdog supervises the
// same binary it runs from.
func studentExecutable() (string, error) {
	return os.Executable()
}

// watchdogCommandLine builds the argv of the hidden watchdog: "-watchdog --"
// followed by the client's own arguments, so the watchdog can relaunch the
// client with the same channel, id and options.
func watchdogCommandLine(clientArgs []string) []string {
	return append([]string{"-watchdog", "--"}, clientArgs...)
}

// supervisedArgs builds the arguments the watchdog passes to the client it
// launches: the original client arguments plus "-no-watchdog", so the
// relaunched client does not start a second watchdog.
func supervisedArgs(clientArgs []string) []string {
	args := append([]string(nil), clientArgs...)
	for _, a := range args {
		if a == "--" {
			break
		}
		if a == "-no-watchdog" || a == "--no-watchdog" || strings.HasPrefix(a, "-no-watchdog=") {
			return args
		}
	}
	return append(args, "-no-watchdog")
}

// startEmbeddedWatchdog launches the hidden "-watchdog" copy of the student
// executable and reports whether the spawn succeeded.
func startEmbeddedWatchdog(clientArgs []string) bool {
	self, err := studentExecutable()
	if err != nil {
		log.Printf("watchdog: 无法定位学生端可执行文件: %v", err)
		return false
	}
	cmd := exec.Command(self, watchdogCommandLine(clientArgs)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, nil, nil
	cmd.SysProcAttr = detachProcessAttr()
	if err := cmd.Start(); err != nil {
		log.Printf("watchdog: 启动内嵌守护失败: %v", err)
		return false
	}
	log.Printf("watchdog: 已启动内嵌守护 pid=%d", cmd.Process.Pid)
	_ = cmd.Process.Release()
	return true
}

// keepWatchdog runs in the client after the embedded watchdog was started. If
// the watchdog process is killed (students sometimes end every
// matrixclass-student.exe they see), its heartbeat goes stale and the client
// starts a fresh copy.
func keepWatchdog(ctx context.Context, dataDir string, now func() time.Time) {
	hb := guard.WatchdogHeartbeatPath(dataDir)
	lastSpawn := now()
	ticker := time.NewTicker(watchdogKeeperInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			t := now()
			if t.Sub(lastSpawn) < watchdogRespawnGap {
				continue
			}
			if !watchdogNeedsRespawn(hb, t, guard.DefaultStaleAfter) {
				continue
			}
			log.Printf("watchdog: 守护心跳已失效，重新拉起内嵌守护")
			startEmbeddedWatchdog(os.Args[1:])
			lastSpawn = t
		}
	}
}

// watchdogNeedsRespawn reports whether the watchdog heartbeat is stale.
func watchdogNeedsRespawn(hbPath string, now time.Time, staleAfter time.Duration) bool {
	return !guard.HeartbeatFresh(hbPath, now, staleAfter)
}

// runWatchdog is the "-watchdog" entry point. It returns the process exit code:
// 0 after the client exited cleanly with the exit password, or another copy of
// the watchdog already owns the lock.
func runWatchdog(paths apppaths.Paths) int {
	if logger, err := logging.New(logging.Config{Dir: paths.LogDir, Role: "guard"}); err == nil {
		defer logger.Close()
		log.SetOutput(logger)
		log.SetFlags(0)
	}

	lock, err := guard.AcquireLock(guard.DefaultLockPath(paths.DataDir))
	switch {
	case errors.Is(err, guard.ErrAlreadyRunning):
		return 0
	case err != nil:
		// A broken lock file (for example a read-only data dir) should not
		// stop the watchdog from supervising the client.
		log.Printf("watchdog: 锁文件不可用: %v", err)
	default:
		defer lock.Release()
	}

	self, err := studentExecutable()
	if err != nil {
		log.Printf("watchdog: 无法定位学生端可执行文件: %v", err)
		return 1
	}

	fileCfg := guard.LoadFileConfig(guard.DefaultConfigPath(paths.DataDir))
	events, err := guard.NewEventLog(guard.DefaultEventsPath(paths.DataDir), nil)
	if err != nil {
		log.Printf("watchdog: 事件日志不可用: %v", err)
		events = nil
	}

	// The watchdog refreshes its own heartbeat; the client watches it and
	// starts a new watchdog when it goes stale.
	wdCtx, wdCancel := context.WithCancel(context.Background())
	defer wdCancel()
	guard.StartHeartbeat(wdCtx, guard.WatchdogHeartbeatPath(paths.DataDir), guard.DefaultHeartbeatInterval)

	// The relaunched client must not start another watchdog: this one is the
	// supervisor.
	args := supervisedArgs(flag.Args())
	sup := guard.New(guard.Config{
		StudentPath:     self,
		StudentArgs:     args,
		DataDir:         paths.DataDir,
		RestartOnGiveUp: fileCfg.RestartOnGiveUp,
		RebootOnGiveUp:  fileCfg.RebootOnGiveUp,
		MaxRestarts:     fileCfg.MaxRestarts,
		Events:          events,
		BeforeLaunch:    killStaleClients,
	})

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	log.Printf("watchdog: 开始守护学生端=%s args=%v", self, args)
	if err := sup.Run(ctx); err != nil {
		log.Printf("watchdog: %v", err)
		return 1
	}
	return 0
}
