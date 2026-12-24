package main

import (
	"fmt"
	"slices"
	"sync"
	"time"

	"nexlab/internal/core"
	"nexlab/internal/protocol"
)

// 多屏广播：每块被选中的教师机屏幕各编一路流，帧头带上屏幕序号。
// 只推一块屏时（默认）沿用旧格式，不加帧头，旧版学生端照旧能收。
const (
	broadcastMaxWidth  = 1920
	broadcastMaxHeight = 1080
)

type broadcastStreamState struct {
	seq         uint64
	active      bool
	lastSentAt  time.Time
	lastTargets []string
	forceKF     bool
}

// broadcastRunner keeps the per-display state of the broadcast loop so that
// adding or removing a screen doesn't reset the other displays' keyframes.
type broadcastRunner struct {
	rt *Runtime

	mu      sync.Mutex
	streams map[int]*broadcastStreamState
}

func newBroadcastRunner(rt *Runtime) *broadcastRunner {
	return &broadcastRunner{rt: rt, streams: make(map[int]*broadcastStreamState)}
}

func (b *broadcastRunner) stream(screen int) *broadcastStreamState {
	b.mu.Lock()
	defer b.mu.Unlock()
	st := b.streams[screen]
	if st == nil {
		st = &broadcastStreamState{}
		b.streams[screen] = st
	}
	return st
}

// markStopped clears the "was broadcasting" state so the next start sends a
// keyframe right away, and forgets displays that are no longer selected.
func (b *broadcastRunner) markStopped(keep []int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for screen, st := range b.streams {
		if slices.Contains(keep, screen) {
			st.active = false
			continue
		}
		delete(b.streams, screen)
	}
}

// requestKeyFrame asks every stream to send a keyframe on its next tick.
func (b *broadcastRunner) requestKeyFrame() {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, st := range b.streams {
		st.forceKF = true
	}
}

// pump captures, encodes and sends one frame per targeted display.
// It returns the first error together with the stage name for the health note.
func (b *broadcastRunner) pump(cfg core.BroadcastConfig, targets []string, now time.Time) (string, error) {
	screens := cfg.Screens
	if len(screens) == 0 {
		screens = []int{0}
	}
	multi := len(screens) > 1
	quality := cfg.Quality
	// One unhealthy display must not hide the others; keep the first error.
	var firstStage string
	var firstErr error
	for _, screen := range screens {
		stage, err := b.pumpScreen(screen, multi, quality, targets, now)
		if err != nil && firstErr == nil {
			firstStage, firstErr = stage, err
		}
	}
	b.pruneStreams(screens)
	return firstStage, firstErr
}

func (b *broadcastRunner) pumpScreen(screen int, multi bool, quality int, targets []string, now time.Time) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	st := b.streams[screen]
	if st == nil {
		st = &broadcastStreamState{}
		b.streams[screen] = st
	}
	frame, err := b.rt.Media.CaptureScreenIndexMax(screen, broadcastMaxWidth, broadcastMaxHeight)
	if err != nil {
		// A failed capture must surface as a visible broadcast fault. Never send
		// a generated test pattern in its place.
		st.forceKF = true
		return "capture", fmt.Errorf("屏%d采集失败：%w", screen+1, err)
	}
	changed := b.rt.Media.ScreenFrameChanged(screen)
	requested := st.forceKF
	st.forceKF = false
	forceKF := !st.active || requested || !slices.Equal(st.lastTargets, targets)
	if !forceKF && !changed && time.Since(st.lastSentAt) < 2500*time.Millisecond {
		return "", nil
	}
	st.seq++
	frame.Seq = st.seq
	frame.ScreenIndex = screen
	frame.KeyFrame = forceKF || !changed || frame.Seq%60 == 0
	encoded, err := b.rt.Media.EncodeScreenFrame(frame, quality)
	if err != nil {
		st.forceKF = true
		return "encode", fmt.Errorf("屏%d编码失败：%w", screen+1, err)
	}
	payload := encoded
	if multi {
		payload = protocol.EncodeScreenFrame(screen, encoded)
	}
	var sendErr error
	if len(targets) == 0 {
		sendErr = b.rt.Transport.BroadcastMulticast(payload)
	} else {
		sendErr = b.rt.Transport.SendTargetedFrame(payload, b.rt.broadcastSessionIDs(targets))
	}
	if sendErr != nil {
		st.forceKF = true
		return "send", fmt.Errorf("屏%d发送失败：%w", screen+1, sendErr)
	}
	st.active = true
	st.lastSentAt = time.Now()
	st.lastTargets = append([]string(nil), targets...)
	return "", nil
}

// pruneStreams drops capture resources for displays no longer selected.
func (b *broadcastRunner) pruneStreams(keep []int) {
	b.rt.Media.ReleaseScreens(keep)
}
