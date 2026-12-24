package teacher

import (
	"time"

	"nexlab/internal/core"
	"nexlab/internal/protocol"
)

// BroadcastHealth returns the last known teacher-side broadcast health. It is
// updated on the UI thread by ReportBroadcastHealth.
func (a *App) BroadcastHealth() core.BroadcastHealth {
	if p := a.broadcastHealth.Load(); p != nil {
		return *p
	}
	return core.BroadcastHealth{}
}

func (a *App) setBroadcastHealth(h core.BroadcastHealth) {
	a.broadcastHealth.Store(&h)
}

// ReportBroadcastHealth records a snapshot from the broadcast sender and
// notifies students when the health state actually changes. It is safe to
// call from the media goroutine; all UI state changes go through runOnUI.
func (a *App) ReportBroadcastHealth(h core.BroadcastHealth) {
	if !h.Active {
		return
	}
	// Drop late reports from a sender iteration after the teacher stopped.
	if !a.Broadcasting() {
		return
	}
	if h.UpdatedAt == 0 {
		h.UpdatedAt = time.Now().UnixMilli()
	}
	if h.ConsecutiveFailures < 0 {
		h.ConsecutiveFailures = 0
	}
	a.runOnUI(func() {
		// The teacher may have stopped the broadcast while this report was queued.
		if !a.Broadcasting() && h.Active {
			return
		}
		prev := a.BroadcastHealth()
		changed := prev.Active != h.Active || prev.Healthy != h.Healthy || prev.Message != h.Message
		a.setBroadcastHealth(h)
		if !changed {
			return
		}
		switch {
		case h.Active && !h.Healthy:
			a.statusNote = "屏幕广播异常：" + h.Message
		case prev.Active && !prev.Healthy && h.Healthy:
			a.statusNote = "屏幕广播已恢复正常"
		}
		targets, _ := a.BroadcastTargets()
		a.sendControlEnvelope(protocol.MsgBroadcastStatus, h, targets)
		a.Invalidate()
	})
}
