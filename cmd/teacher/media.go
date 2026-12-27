package main

import (
	"context"
	"encoding/binary"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"time"

	"nexlab/internal/core"
	"nexlab/internal/media"
	"nexlab/internal/platform"
	"nexlab/internal/protocol"
)

func (rt *Runtime) resetStudentDecoder(key string) {
	rt.decMu.Lock()
	if dec, ok := rt.studentDecoders[key]; ok {
		if dec != nil {
			_ = dec.Close()
		}
		delete(rt.studentDecoders, key)
	}
	rt.decMu.Unlock()
}

func (rt *Runtime) decodeStudentFrame(studentID string, data []byte) (*core.VideoFrame, error) {
	rt.decMu.Lock()
	dec, ok := rt.studentDecoders[studentID]
	if !ok {
		var err error
		dec, err = media.NewHybridVideoCodec(false)
		if err != nil {
			rt.decMu.Unlock()
			return nil, err
		}
		rt.studentDecoders[studentID] = dec
	}
	rt.decMu.Unlock()
	return dec.Decode(data)
}

func (rt *Runtime) serveTheatreStream(w http.ResponseWriter, req *http.Request) {
	path := rt.App.TheatreMediaPath()
	if path == "" {
		http.Error(w, "network theatre is idle", http.StatusNotFound)
		return
	}
	f, err := os.Open(path)
	if err != nil {
		http.Error(w, "media unavailable", http.StatusNotFound)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		http.Error(w, "media unavailable", http.StatusNotFound)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, req, filepath.Base(path), info.ModTime(), f)
}

func localLANIPv4() string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return ""
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			var ip net.IP
			switch v := addr.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if ip4 := ip.To4(); ip4 != nil && !ip4.IsLoopback() {
				return ip4.String()
			}
		}
	}
	return ""
}

func (rt *Runtime) broadcastLoop(ctx context.Context) {
	// 15ms tick so 屏幕广播帧速率 can go up to 30 fps; audio and multicast
	// maintenance keep the old ~66ms cadence.
	ticker := time.NewTicker(broadcastTick)
	defer ticker.Stop()
	// The teacher's screen is captured only while broadcasting: Windows 7
	// goes to Basic for that time and back to Aero once it stops.
	var themeRelease func()
	defer func() {
		if themeRelease != nil {
			themeRelease()
		}
	}()
	var lastMaint time.Time
	var nextFrame time.Time

	frameTrigger := make(chan struct{}, 1)
	var broadcastActive atomic.Bool
	runner := newBroadcastRunner(rt)
	go func() {
		var health core.BroadcastHealth
		nextAttempt := time.Time{}
		clip := func(err error) string {
			r := []rune(err.Error())
			if len(r) > 120 {
				return string(r[:120]) + "…"
			}
			return string(r)
		}
		reportUnhealthy := func(message string) {
			if health.Active && !health.Healthy && health.Message == message {
				health.ConsecutiveFailures++
				return
			}
			health = core.BroadcastHealth{
				Active:              true,
				Healthy:             false,
				Message:             message,
				UpdatedAt:           time.Now().UnixMilli(),
				ConsecutiveFailures: health.ConsecutiveFailures + 1,
			}
			rt.App.ReportBroadcastHealth(health)
		}
		reportHealthy := func() {
			if health.Active && health.Healthy && health.Message == "屏幕广播正常" {
				return
			}
			health = core.BroadcastHealth{
				Active:    true,
				Healthy:   true,
				Message:   "屏幕广播正常",
				UpdatedAt: time.Now().UnixMilli(),
			}
			rt.App.ReportBroadcastHealth(health)
		}
		for {
			select {
			case <-ctx.Done():
				return
			case <-frameTrigger:
				targets, active := rt.App.BroadcastTargets()
				if !active {
					broadcastActive.Store(false)
					runner.markStopped(nil)
					health = core.BroadcastHealth{}
					nextAttempt = time.Time{}
					continue
				}
				useMulticast := rt.App.UseMulticast()
				if !useMulticast && len(rt.Transport.Sessions()) == 0 {
					broadcastActive.Store(false)
					continue
				}
				now := time.Now()
				if now.Before(nextAttempt) {
					continue
				}
				cfg := rt.App.CurrentBroadcastConfig()
				if rt.forceKeyFrame.Swap(false) {
					runner.requestKeyFrame()
				}
				stage, sendErr := runner.pump(cfg, targets, now)
				if sendErr != nil {
					// A failed capture or send must surface as a visible broadcast
					// fault. Never send a generated test pattern in its place.
					reportUnhealthy(clip(sendErr))
					switch stage {
					case "capture", "encode":
						nextAttempt = now.Add(500 * time.Millisecond)
					default:
						nextAttempt = now.Add(250 * time.Millisecond)
					}
					continue
				}
				if current, active := rt.App.BroadcastTargets(); !active || !slices.Equal(targets, current) {
					runner.requestKeyFrame()
					continue
				}
				nextAttempt = time.Time{}
				broadcastActive.Store(true)
				reportHealthy()
			}
		}
	}()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			now := time.Now()
			if now.Sub(lastMaint) >= 66*time.Millisecond {
				lastMaint = now
				rt.syncAudioCapture()
				rt.Transport.SetMulticastEnabled(rt.App.UseMulticast())
				rt.Transport.SetMulticastRateLimit(rt.App.MaxRateKBps() * 1000 / 8)
				rt.Transport.SetMulticastChunkSize(rt.App.McastChunkSize())
			}
			if rt.App.Broadcasting() {
				if themeRelease == nil {
					themeRelease = platform.AcquireBasicTheme()
				}
				fps := rt.App.BroadcastFPS()
				if fps < 1 {
					fps = 15
				}
				if frameDue(&nextFrame, now, time.Second/time.Duration(fps)) {
					select {
					case frameTrigger <- struct{}{}:
					default:
					}
				}
			} else {
				if themeRelease != nil {
					themeRelease()
					themeRelease = nil
				}
				nextFrame = time.Time{}
				broadcastActive.Store(false)
				runner.markStopped(nil)
			}
		}
	}
}

// broadcastTick is the broadcast loop's tick; it must be shorter than the
// shortest frame interval (30 fps = 33 ms).
const broadcastTick = 15 * time.Millisecond

// frameDue reports whether a frame is due and advances next by one interval.
// The deadline is accumulated instead of reset to now, so a 15 ms tick does
// not quantise 15/30 fps down to 13/22 fps. A late tick (stall) restarts the
// schedule instead of firing a burst of catch-up frames.
func frameDue(next *time.Time, now time.Time, interval time.Duration) bool {
	if next.IsZero() || now.Sub(*next) > interval {
		*next = now
	}
	if now.Before(*next) {
		return false
	}
	*next = next.Add(interval)
	return true
}

func (rt *Runtime) syncAudioCapture() {
	wantMode := ""
	if rt.App.VoiceActive() {
		wantMode = "voice"
	} else if rt.App.Broadcasting() {
		wantMode = "loopback"
	}

	rt.audioMu.Lock()
	curMode := rt.audioMode
	if curMode == wantMode {
		rt.audioMu.Unlock()
		return
	}
	rt.audioMode = wantMode
	rt.audioMu.Unlock()

	if wantMode == "" {
		_ = rt.Media.StopAudioCapture()
		return
	}
	loopback := wantMode == "loopback"
	_ = rt.Media.StartAudioCapture(loopback, func(af *core.AudioFrame) {
		if wantMode == "voice" {
			gain := rt.App.EffectiveMicGain()
			if gain <= 0 {
				return
			}
			if gain != 1.0 && len(af.Data) >= 2 {
				for i := 0; i+1 < len(af.Data); i += 2 {
					s := int16(binary.LittleEndian.Uint16(af.Data[i : i+2]))
					v := float32(s) * gain
					if v > 32767 {
						v = 32767
					} else if v < -32768 {
						v = -32768
					}
					binary.LittleEndian.PutUint16(af.Data[i:i+2], uint16(int16(v)))
				}
			}
		}
		encoded, err := rt.Media.EncodeAudioFrame(af)
		if err != nil || len(encoded) == 0 {
			return
		}
		env, err := protocol.NewEnvelope(protocol.MsgAudioFrame, rt.teacherID, encoded)
		if err != nil {
			return
		}
		env.Channel = rt.channel
		env.Timestamp = time.Now().UnixMilli()
		var targets []string
		if loopback {
			var active bool
			targets, active = rt.App.BroadcastTargets()
			if !active {
				return
			}
			if len(targets) > 0 {
				targets = rt.broadcastSessionIDs(targets)
				if len(targets) == 0 {
					return
				}
			}
		}
		_ = rt.Transport.BroadcastControl(env, targets)
	})
}

func (rt *Runtime) broadcastSessionIDs(students []string) []string {
	rt.sessMu.RLock()
	defer rt.sessMu.RUnlock()
	var targets []string
	for sessionID, studentID := range rt.sessionStudents {
		if slices.Contains(students, studentID) {
			targets = append(targets, sessionID)
		}
	}
	return targets
}
