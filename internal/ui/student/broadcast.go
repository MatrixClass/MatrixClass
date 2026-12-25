package student

import (
	"image"
	"log"
	"math"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/video"

	"nexlab/internal/core"
	"nexlab/internal/ui/theme"
)

// UpdateVideoFrame uploads an incoming RGBA or NV12 frame onto the GPU bitmap.
func (a *App) UpdateVideoFrame(frame *core.VideoFrame) {
	if frame == nil {
		return
	}
	a.mu.Lock()
	w := a.win
	if w == nil {
		a.applyVideoFrameLocked(frame)
		a.lastFrameAt = time.Now()
		a.mu.Unlock()
		return
	}
	a.pendingFrame = frame
	a.mu.Unlock()

	if a.frameScheduled.CompareAndSwap(false, true) {
		w.Update(func() {
			a.frameScheduled.Store(false)
			a.mu.Lock()
			f := a.pendingFrame
			a.pendingFrame = nil
			if f != nil {
				a.applyVideoFrameLocked(f)
				a.lastFrameAt = time.Now()
			}
			a.mu.Unlock()
		})
	}
}

func (a *App) applyVideoFrameLocked(frame *core.VideoFrame) {
	// screenIndex 缺省为 0：旧版教师端只发一个流，画面照旧落在主窗口。
	idx := normalizeScreenIndex(frame.ScreenIndex)
	if len(frame.NV12Y) > 0 && len(frame.NV12UV) > 0 {
		bmp := a.screenBitmapLocked(idx, frame.Width, frame.Height)
		bmp.UpdateYUV(&ui.YUVImage{
			Format:  ui.NV12,
			Width:   frame.Width,
			Height:  frame.Height,
			Planes:  [3][]byte{frame.NV12Y, frame.NV12UV},
			Strides: [3]int{frame.StrideY, frame.StrideUV},
			Matrix:  ui.BT709,
		})
	} else if len(frame.Data) >= frame.Width*frame.Height*4 && frame.Width > 0 && frame.Height > 0 {
		rgba := &image.RGBA{
			Pix:    frame.Data,
			Stride: frame.Width * 4,
			Rect:   image.Rect(0, 0, frame.Width, frame.Height),
		}
		a.screenBitmapLocked(idx, frame.Width, frame.Height).Update(rgba)
	}
}

// StopBroadcast ends the teacher broadcast and returns to the floating bar.
func (a *App) StopBroadcast() {
	a.mu.Lock()
	a.broadcastActive = false
	a.broadcastWatchSeq++
	a.broadcastHealth = core.BroadcastHealth{}
	a.mu.Unlock()
	a.clearBroadcastDisplays()
	a.ShowFloatingBar()
}

// StartBroadcast starts the viewer for a legacy single-screen broadcast.
func (a *App) StartBroadcast(windowed bool) {
	a.mu.Lock()
	a.broadcastScreens = nil
	a.broadcastForce = false
	a.mu.Unlock()
	a.startBroadcastView(windowed)
}

// startBroadcastView switches the student into the broadcast viewer. Multi
// display windows and forced full screen are handled by the caller.
func (a *App) startBroadcastView(windowed bool) {
	a.mu.Lock()
	a.broadcastWindow = windowed
	a.broadcastActive = true
	a.broadcastHealth = core.BroadcastHealth{}
	a.lastFrameAt = time.Now()
	a.broadcastWatchSeq++
	watchSeq := a.broadcastWatchSeq
	a.mode = ModeBroadcast
	if a.broadcastForce {
		a.statusNote = "正在接收教师端屏幕广播（强制全屏，教师端结束前无法退出）"
	} else {
		a.statusNote = "正在接收教师端屏幕广播"
	}
	w := a.win
	a.mu.Unlock()
	go a.watchBroadcastStaleness(watchSeq)
	if w != nil {
		w.Update(func() {
			a.syncWindowOnMain(w, true, true)
		})
	}
}

// broadcastStaleAfter is how long the student may go without a decoded
// broadcast frame before showing a local "signal stalled" warning.
const broadcastStaleAfter = 3 * time.Second

func (a *App) watchBroadcastStaleness(seq uint64) {
	ticker := time.NewTicker(broadcastStaleAfter / 3)
	defer ticker.Stop()
	wasStale := false
	for range ticker.C {
		a.mu.Lock()
		if !a.broadcastActive || a.broadcastWatchSeq != seq || a.mode != ModeBroadcast {
			a.mu.Unlock()
			return
		}
		last := a.lastFrameAt
		a.mu.Unlock()
		stale := !last.IsZero() && time.Since(last) > broadcastStaleAfter
		if stale != wasStale {
			wasStale = stale
			a.Invalidate()
		}
	}
}

// SetBroadcastHealth records the teacher's broadcast health snapshot.
func (a *App) SetBroadcastHealth(h core.BroadcastHealth) {
	a.mu.Lock()
	if !h.Active {
		a.broadcastHealth = core.BroadcastHealth{}
	} else {
		a.broadcastHealth = h
	}
	a.mu.Unlock()
	a.Invalidate()
}

// StartTheatre switches the student viewer to the teacher's synchronized video.
// The underlying video stream is shared with screen broadcast, but the UI mode
// remains distinct so a network theatre session is not presented as a broadcast.
func (a *App) StartTheatre(windowed bool) {
	a.clearBroadcastDisplays()
	a.mu.Lock()
	a.broadcastWindow = windowed
	a.broadcastActive = false
	a.broadcastWatchSeq++
	a.broadcastHealth = core.BroadcastHealth{}
	a.mode = ModeTheatre
	a.statusNote = "正在接收网络影院视频"
	w := a.win
	a.mu.Unlock()
	if w != nil {
		w.Update(func() {
			a.syncWindowOnMain(w, true, true)
		})
	}
}

func (a *App) SetTheatreState(state core.TheatreState) {
	a.mu.Lock()
	streamChanged := strings.TrimSpace(state.StreamURL) != a.theatreStreamURL || filepath.Base(strings.TrimSpace(state.Media)) != a.theatreMedia
	a.theatreMedia = filepath.Base(strings.TrimSpace(state.Media))
	a.theatreStreamURL = strings.TrimSpace(state.StreamURL)
	a.theatrePlaying = state.Playing
	a.statusNote = "网络影院同步播放: " + state.Media
	if !state.Playing && !state.Stopped {
		a.statusNote = "网络影院已暂停"
	}
	w := a.win
	wasTheatre := a.mode == ModeTheatre
	active := !state.Stopped && (state.Playing || state.StreamURL != "")
	if active {
		a.mode = ModeTheatre
		if !wasTheatre {
			a.broadcastWindow = true
		}
	} else if state.Stopped && wasTheatre {
		a.mode = ModeBar
	}
	a.mu.Unlock()
	if w == nil {
		// The registration push can arrive before the window exists.
		a.mu.Lock()
		a.theatrePending = &state
		a.mu.Unlock()
		return
	}
	w.Update(func() {
		a.syncWindowOnMain(w, active || wasTheatre, active && !wasTheatre)
		if a.theatrePlayer != nil && (state.Stopped || streamChanged || a.theatrePlayer.Err() != nil) {
			a.theatrePlayer.Close()
			a.theatrePlayer = nil
		}
		if !active {
			return
		}
		if a.theatrePlayer == nil {
			a.theatreError = ""
			a.theatreStarted = time.Now()
			if state.StreamURL == "" {
				return
			}
			player, err := video.OpenURL(state.StreamURL)
			if err != nil {
				a.theatreError = "视频流打开失败，请检查连接及系统解码器"
				log.Printf("theatre open failed: %v", err)
				a.SetStatusNote(a.theatreError)
				return
			}
			a.theatrePlayer = player.SetLoop(false)
		}
		if math.Abs(a.theatrePlayer.Position().Seconds()-state.Position) > 0.25 {
			a.theatrePlayer.Seek(time.Duration(state.Position * float64(time.Second)))
		}
		if state.Playing {
			a.theatrePlayer.Play()
		} else {
			a.theatrePlayer.Pause()
		}
		a.Invalidate()
	})
}

func (a *App) SetBroadcastWindowed(windowed bool) {
	a.mu.Lock()
	if a.broadcastForce {
		// 强制全屏下教师端不允许退回窗口模式，避免学生把广播拖到一边。
		a.mu.Unlock()
		return
	}
	a.broadcastWindow = windowed
	w := a.win
	a.mu.Unlock()
	if w != nil {
		w.Update(func() {
			a.syncWindowOnMain(w, false, false)
		})
	}
}

func (a *App) buildBroadcastView(c *ui.Context, pal theme.Palette) {
	a.mu.Lock()
	viewMode := a.mode
	broadcastActive := a.broadcastActive
	health := a.broadcastHealth
	lastFrame := a.lastFrameAt
	forced := a.broadcastForce && viewMode == ModeBroadcast
	screens := a.screenPlanLocked()
	a.mu.Unlock()
	stale := viewMode == ModeBroadcast && broadcastActive && !lastFrame.IsZero() && time.Since(lastFrame) > broadcastStaleAfter
	ui.Column(c).Fill().Background(pal.TheatreBg).Children(func() {
		// 强制全屏：没有标题栏和按钮，学生无法缩放、切换或返回悬浮条，
		// 只能等教师端结束广播。提示浮在画面之上，不占用画面高度。
		if !forced {
			ui.Row(c).FillWidth().Padding(6, 12).Background(pal.ChromeBar).AlignItems(ui.Center).Gap(8).DragWindow().Children(func() {
				a.mu.Lock()
				mode := a.mode
				a.mu.Unlock()
				title := "屏幕广播"
				if mode == ModeTheatre {
					title = "网络影院"
				}
				ui.Text(c, title).FontSize(12).Bold().TextColor(pal.Text)
				if a.broadcastWindow {
					ui.Badge(c, "窗口模式").Background(pal.Selection).TextColor(pal.Text)
				} else {
					ui.Badge(c, "全屏演示").Background(pal.Selection).TextColor(pal.Text)
				}
				ui.Spacer(c)
				if ui.Button(c, "切换窗口/全屏").Padding(3, 8).Clicked() {
					a.mu.Lock()
					a.broadcastWindow = !a.broadcastWindow
					a.mu.Unlock()
					a.syncWindow()
				}
				handLabel := "举手"
				if a.handRaised {
					handLabel = "取消举手"
				}
				if ui.Button(c, handLabel).Padding(3, 8).Clicked() {
					a.ToggleHandRaise()
				}
				if ui.Button(c, "返回悬浮条").Padding(3, 8).Clicked() {
					a.mu.Lock()
					a.mode = ModeBar
					a.mu.Unlock()
					a.syncWindow()
				}
			})
		}

		pad := float32(12)
		if forced {
			pad = 0 // 强制全屏：画面贴边铺满，不留黑边
		}
		ui.Column(c).Grow(1).FillWidth().Center().Padding(pad).Children(func() {
			if viewMode == ModeBroadcast && broadcastActive && !health.Healthy && health.Message != "" && health.Message != "等待首帧" {
				ui.Badge(c, "教师端告警："+health.Message).Padding(4, 10).Radius(3).
					Background(ui.Hex("#5A1F1F")).TextColor(ui.Hex("#FFD7D5")).FontSize(12)
			}
			if stale {
				ui.Badge(c, "超过 3 秒未收到教师端画面，信号可能中断，请检查课堂网络或等待教师端恢复").
					Padding(4, 10).Radius(3).Background(ui.Hex("#5A1F1F")).TextColor(ui.Hex("#FFD7D5")).FontSize(12)
			}
			a.mu.Lock()
			mode := a.mode
			player := a.theatrePlayer
			streamURL := a.theatreStreamURL
			a.mu.Unlock()
			if mode == ModeTheatre {
				if player != nil && player.Err() != nil && a.theatreError == "" {
					log.Printf("theatre playback failed: %v", player.Err())
					a.theatreError = "播放失败，请检查课堂连接，或改用 H.264 / AAC 格式的 MP4"
				}
				message := a.theatreError
				if player == nil && streamURL == "" {
					message = "教师端未提供视频流地址，请重新播放"
				}
				if message == "" && (player == nil || !player.Ready()) {
					message = "正在加载网络影院视频…"
					if !a.theatreStarted.IsZero() && time.Since(a.theatreStarted) > 8*time.Second {
						message = "视频加载较慢，请检查课堂连接和视频格式"
					}
					if player != nil {
						c.After(300 * time.Millisecond)
					}
				}
				if message != "" {
					ui.Text(c, message).TextColor(ui.Hex("#EEEEEE"))
				}
				if player != nil && a.theatreError == "" {
					ui.Video(c, player).Grow(1).FillWidth().Fit(ui.Contain)
					if player.Err() != nil {
						c.After(time.Millisecond)
					}
				}
				return
			}
			a.mu.Lock()
			bmp := a.screenBitmaps[a.mainScreenIndexLocked()]
			if bmp == nil {
				bmp = a.videoBitmap
			}
			forcedForHint := a.broadcastForce && viewMode == ModeBroadcast
			a.mu.Unlock()
			if bmp != nil {
				ui.Image(c, bmp).Fill().Fit(ui.Contain).Radius(2)
			} else {
				ui.Text(c, "等待教师端屏幕或网络影院画面...").FontSize(14).TextColor(ui.Hex("#D4D4D4"))
				ui.Text(c, "当前无视频信号").FontSize(12).TextColor(ui.Hex("#8E8E8E"))
			}
			if forcedForHint {
				hint := "教师端正在全屏广播，结束后自动回到悬浮条"
				if len(screens) > 1 {
					hint = "教师端正在多屏全屏广播（共 " + strconv.Itoa(len(screens)) + " 屏），结束后自动回到悬浮条"
				}
				ui.Badge(c, hint).Padding(4, 10).Radius(4).
					Background(ui.Hex("#3A3A3A")).TextColor(ui.Hex("#D4D4D4")).FontSize(12).
					Absolute().Left(24).Bottom(24)
			}
		})
	})
}

func (a *App) HasVideoFrame() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.videoBitmap != nil || len(a.screenBitmaps) > 0
}
