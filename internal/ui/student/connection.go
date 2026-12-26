package student

import (
	"errors"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"nexlab/internal/protocol"
	"nexlab/internal/ui/theme"
	"nexlab/internal/ui/winfit"
)

// SetConnectionState updates the student connection indicator and owns the
// persistent, topmost disconnect notice shown during reconnect attempts.
func (a *App) SetConnectionState(connected bool, reason string) {
	a.mu.Lock()
	a.connected = connected
	a.connectionReason = reason
	if connected {
		a.statusNote = "已连接频道: " + a.channel
	} else if reason != "" {
		a.statusNote = reason
	} else {
		a.statusNote = "连接已断开，正在重新连接…"
	}
	w := a.win
	a.mu.Unlock()
	if connected {
		a.hideConnectionNotice()
	} else if w != nil {
		a.showConnectionNotice()
	}
	if w != nil {
		w.Invalidate()
	}
}

func (a *App) showConnectionNotice() {
	a.mu.Lock()
	mainWin := a.win
	a.mu.Unlock()
	if mainWin == nil {
		return
	}
	mainWin.Update(func() {
		a.mu.Lock()
		notice := a.connectionNoticeWin
		stale := a.connected || a.lifecycleClosed || a.screenLocked
		a.mu.Unlock()
		if stale {
			// The lock screen carries its own offline hint; a centered notice
			// would cover the unlock-password prompt.
			if notice != nil {
				notice.Hide()
			}
			return
		}
		const noticeW, noticeH = 460, 230
		wa := mygo.Screen.PrimaryDisplay().WorkArea
		x := wa.X + (wa.Width-noticeW)/2
		y := wa.Y + (wa.Height-noticeH)/2
		if notice == nil {
			notice = mygo.NewWindow(winfit.Apply(mygo.WindowOptions{
				Title:         "矩联电子教室 - 连接状态",
				Width:         noticeW,
				Height:        noticeH,
				X:             x,
				Y:             y,
				AlwaysOnTop:   true,
				SkipTaskbar:   true,
				DisableResize: true,
				Frameless:     false,
				Content:       ui.View(a.ConnectionNoticeView),
			}))
			a.mu.Lock()
			a.connectionNoticeWin = notice
			a.mu.Unlock()
			notice.OnClosed(func() {
				a.mu.Lock()
				if a.connectionNoticeWin == notice {
					a.connectionNoticeWin = nil
				}
				a.mu.Unlock()
			})
		} else {
			notice.SetPosition(x, y)
			notice.SetAlwaysOnTop(true)
			notice.Invalidate()
		}
		a.mu.Lock()
		stale = a.connected || a.lifecycleClosed || a.screenLocked
		a.mu.Unlock()
		if stale {
			notice.Hide()
		} else {
			notice.ShowInactive()
		}
	})
}

func (a *App) hideConnectionNotice() {
	a.mu.Lock()
	notice := a.connectionNoticeWin
	a.mu.Unlock()
	if notice != nil {
		notice.Hide()
	}
}

func (a *App) ConnectionNoticeView(c *ui.Context) {
	a.mu.Lock()
	channel := a.channel
	reason := a.connectionReason
	a.mu.Unlock()
	pal := theme.GetPalette(false)
	c.SetTheme(theme.Theme(false))
	ui.Column(c).Fill().Background(pal.Canvas).Padding(18).Gap(10).Children(func() {
		title := "连接已断开"
		if reason == "正在搜索同频道教师端…" {
			title = "正在连接"
		}
		ui.Row(c).FillWidth().DragWindow().Children(func() {
			ui.Text(c, title).FontSize(18).Bold().TextColor(pal.Text)
		})
		if reason == "" {
			reason = "正在重新连接教师端，请稍候…"
		}
		ui.Text(c, reason).FillWidth().FontSize(13).TextColor(pal.TextMuted)
		ui.Text(c, "频道 ID: "+channel).FontSize(12).TextColor(pal.TextMuted)
		ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
			ui.Text(c, "学生端会持续尝试连接").FontSize(12).TextColor(pal.Accent)
			ui.Spacer(c)
			if ui.Button(c, "参数设置").Clicked() {
				a.OpenParameterSettings()
			}
		})
	})
}

// errNotConnected is returned when no teacher session exists; the transport's
// BroadcastControl silently succeeds with zero sessions, so check first.
var errNotConnected = errors.New("未连接到教师端")

func (a *App) teacherConnected() bool {
	return a.opts.Transport != nil && a.opts.Transport.Stats().ActiveSessions > 0
}

func (a *App) sendControl(msgType protocol.MsgType, payload any) error {
	if !a.teacherConnected() {
		return errNotConnected
	}
	env, err := protocol.NewEnvelope(msgType, a.studentID, payload)
	if err != nil {
		return err
	}
	env.Channel = a.channel
	env.Timestamp = time.Now().UnixMilli()
	return a.opts.Transport.BroadcastControl(env, nil)
}
