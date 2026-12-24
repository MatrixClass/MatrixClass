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
	ticker := time.NewTicker(66 * time.Millisecond)
	defer ticker.Stop()

	frameTrigger := make(chan struct{}, 1)
	var broadcastActive atomic.Bool
	go func() {
		var bcastSeq uint64
		var lastSentAt time.Time
		var lastTargets []string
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
				frame, err := rt.Media.CaptureScreenMax(1920, 1080)
				if err != nil {
					// A failed capture must surface as a visible broadcast fault.
					// Never send a generated test pattern in its place.
					rt.forceKeyFrame.Store(true)
					reportUnhealthy("屏幕采集失败：" + clip(err))
					nextAttempt = now.Add(500 * time.Millisecond)
					continue
				}
				changed := rt.Media.LastFrameChanged()
				requested := rt.forceKeyFrame.Swap(false)
				forceKF := !broadcastActive.Swap(true) || requested || !slices.Equal(lastTargets, targets)
				if !forceKF && !changed && time.Since(lastSentAt) < 2500*time.Millisecond {
					continue
				}
				frame.Seq = bcastSeq + 1
				frame.KeyFrame = forceKF || !changed || frame.Seq%60 == 0
				encoded, err := rt.Media.EncodeFrame(frame, rt.App.CurrentBroadcastConfig().Quality)
				if err != nil {
					rt.forceKeyFrame.Store(true)
					reportUnhealthy("屏幕编码失败：" + clip(err))
					nextAttempt = now.Add(500 * time.Millisecond)
					continue
				}
				if current, active := rt.App.BroadcastTargets(); !active || !slices.Equal(targets, current) {
					rt.forceKeyFrame.Store(true)
					continue
				}
				var sendErr error
				if len(targets) == 0 {
					sendErr = rt.Transport.BroadcastMulticast(encoded)
				} else {
					sendErr = rt.Transport.SendTargetedFrame(encoded, rt.broadcastSessionIDs(targets))
				}
				if sendErr != nil {
					rt.forceKeyFrame.Store(true)
					reportUnhealthy("广播发送失败：" + clip(sendErr))
					nextAttempt = now.Add(250 * time.Millisecond)
					continue
				}
				nextAttempt = time.Time{}
				reportHealthy()
				bcastSeq = frame.Seq
				lastSentAt = time.Now()
				lastTargets = targets
			}
		}
	}()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			rt.syncAudioCapture()
			rt.Transport.SetMulticastEnabled(rt.App.UseMulticast())
			if rt.App.Broadcasting() {
				select {
				case frameTrigger <- struct{}{}:
				default:
				}
			} else {
				broadcastActive.Store(false)
			}
		}
	}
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
