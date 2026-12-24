// Command guard is the MatrixClass student watchdog (matrixclass-guard). It
// keeps matrixclass-student running: when the client is killed, crashes or
// stops refreshing its heartbeat, the guard relaunches it and records the
// event in <DataDir>/guard/events.jsonl.
package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"

	"nexlab/internal/apppaths"
	"nexlab/internal/guard"
	"nexlab/internal/logging"
)

func main() {
	student := flag.String("student", "", "student client executable (default: matrixclass-student next to the guard)")
	autostart := flag.Bool("autostart", false, "pass -autostart to the first student launch (logon start)")
	flag.Parse()

	paths := apppaths.Resolve("")

	if logger, err := logging.New(logging.Config{Dir: paths.LogDir, Role: "guard"}); err == nil {
		defer logger.Close()
		log.SetOutput(logger)
		log.SetFlags(0)
	}

	lock, err := guard.AcquireLock(guard.DefaultLockPath(paths.DataDir))
	switch {
	case errors.Is(err, guard.ErrAlreadyRunning):
		return
	case err != nil:
		// A broken lock file (for example a read-only data dir) should not
		// stop the watchdog from supervising the student.
		log.Printf("guard: lock unavailable: %v", err)
	default:
		defer lock.Release()
	}

	studentPath := *student
	if studentPath == "" {
		name := "matrixclass-student"
		if runtime.GOOS == "windows" {
			name += ".exe"
		}
		if exe, err := os.Executable(); err == nil {
			studentPath = filepath.Join(filepath.Dir(exe), name)
		} else {
			studentPath = name
		}
	}

	fileCfg := guard.LoadFileConfig(guard.DefaultConfigPath(paths.DataDir))
	events, err := guard.NewEventLog(guard.DefaultEventsPath(paths.DataDir), nil)
	if err != nil {
		log.Printf("guard: event log unavailable: %v", err)
		events = nil
	}

	sup := guard.New(guard.Config{
		StudentPath:     studentPath,
		StudentArgs:     flag.Args(),
		Autostart:       *autostart,
		DataDir:         paths.DataDir,
		RestartOnGiveUp: fileCfg.RestartOnGiveUp,
		RebootOnGiveUp:  fileCfg.RebootOnGiveUp,
		MaxRestarts:     fileCfg.MaxRestarts,
		Events:          events,
	})

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	log.Printf("guard: starting student=%s autostart=%v", studentPath, *autostart)
	if err := sup.Run(ctx); err != nil {
		log.Printf("guard: %v", err)
		os.Exit(1)
	}
}
