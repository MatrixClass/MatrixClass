package main

import (
	"testing"
	"time"
)

// A 15 ms loop tick must not quantise the configured frame rate: 15 fps used
// to fire every 75 ms (13.3 fps) and 30 fps every 45 ms (22.2 fps).
func TestFrameDueKeepsTheConfiguredFrameRate(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, fps := range []int{5, 10, 15, 20, 25, 30} {
		interval := time.Second / time.Duration(fps)
		var next time.Time
		frames := 0
		for now := start; now.Sub(start) < 10*time.Second; now = now.Add(broadcastTick) {
			if frameDue(&next, now, interval) {
				frames++
			}
		}
		if got := float64(frames) / 10; got < float64(fps)-0.6 || got > float64(fps)+0.6 {
			t.Fatalf("%d fps: got %.1f frames per second", fps, got)
		}
	}
}

func TestFrameDueDoesNotBurstAfterAStall(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	var next time.Time
	if !frameDue(&next, start, 50*time.Millisecond) {
		t.Fatal("first frame must be due")
	}
	if frameDue(&next, start.Add(time.Second), 50*time.Millisecond) != true {
		t.Fatal("frame after a 1 s stall must be due")
	}
	if frameDue(&next, start.Add(time.Second+10*time.Millisecond), 50*time.Millisecond) {
		t.Fatal("a stalled loop must not fire catch-up frames")
	}
}
