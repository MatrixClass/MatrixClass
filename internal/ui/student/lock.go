package student

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"nexlab/internal/ui/theme"
)

const (
	lockRevealTaps   = 5
	lockRevealWindow = 3 * time.Second

	// Password attempts before the operator unlock fallback starts throttling.
	lockUnlockFreeAttempts = 3
	lockUnlockBackoffBase  = 2 * time.Second
	lockUnlockBackoffMax   = 30 * time.Second
)

// unlockFallbackIcon is the light lock glyph shown in the bottom-right corner
// of the lock screen. theme.IconLockScreen uses dark strokes and would vanish
// on the near-black lock background.
var unlockFallbackIcon = theme.MustSVG(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" width="24" height="24">
  <path d="M7.5 10V7a4.5 4.5 0 0 1 9 0v3" fill="none" stroke="#E5E5E5" stroke-width="1.8" stroke-linecap="round"/>
  <rect x="4.5" y="10" width="15" height="10.5" rx="1.5" fill="#E5E5E5"/>
  <circle cx="12" cy="14.5" r="1.5" fill="#0A0A0A"/>
  <rect x="11.3" y="15.5" width="1.4" height="2.8" fill="#0A0A0A"/>
</svg>`)

func (a *App) buildLockView(c *ui.Context, pal theme.Palette) {
	promptOpen := a.unlockPromptOpen
	var wait time.Duration
	if promptOpen {
		wait = a.unlockBlockRemaining()
	}
	fallback := a.unlockFallbackAvailable()
	ui.Column(c).Fill().Background(pal.LockBg).Children(func() {
		ui.Column(c).Grow(1).Center().Gap(14).Padding(24).Children(func() {
			ui.Badge(c, "黑屏锁屏中").Background(ui.Hex("#262626")).TextColor(ui.Hex("#FFFFFF"))
			ui.Text(c, a.lockMessage).FontSize(20).Bold().TextColor(ui.Hex("#F5F5F5")).OnClick(a.registerLockTap)
			hint := "键盘与鼠标已被教师端锁定，断网超时或教师解锁后自动恢复"
			if a.disconnectLocked {
				hint = "与教师机的连接已断开，恢复连接或教师解锁后自动恢复"
			}
			ui.Text(c, hint).FontSize(12).TextColor(ui.Hex("#8E8E8E"))

			if promptOpen {
				a.buildUnlockPromptPanel(c, wait)
			} else {
				if a.unlockRevealed {
					ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
						ui.TextInput(c, &a.unlockPassInput).Password().Placeholder("输入学生端密码").Width(220).OnSubmit(a.tryEmergencyUnlock)
						if ui.Button(c, "验证解锁").Padding(6, 14).Clicked() {
							a.tryEmergencyUnlock()
						}
					})
				}
				if a.unlockStatus != "" {
					ui.Text(c, a.unlockStatus).FontSize(12).TextColor(ui.Hex("#D4D4D4"))
				}
			}
		})
		ui.Row(c).FillWidth().Padding(0, 24, 24, 24).AlignItems(ui.Center).Gap(10).Children(func() {
			// 举手 is pointless while the connection is down: nothing reaches the teacher.
			if !a.disconnectLocked {
				label := "举手"
				if a.handRaised {
					label = "取消举手"
				}
				if ui.Button(c, label).Padding(8, 18).Clicked() {
					a.ToggleHandRaise()
				}
				if a.handRaised {
					ui.Text(c, "已举手，等待教师处理").FontSize(12).TextColor(ui.Hex("#8E8E8E"))
				}
			}
			ui.Spacer(c)
			if fallback {
				a.buildUnlockFallbackButton(c)
			}
		})
	})
}

// buildUnlockFallbackButton draws the bottom-right lock icon that opens the
// operator password prompt. It is shown on every lock screen reached while the
// student cannot talk to the teacher, so a teacher on site can release the
// screen without the teacher console.
func (a *App) buildUnlockFallbackButton(c *ui.Context) {
	btn := ui.Row(c).AlignItems(ui.Center).Padding(7, 9).Radius(5).
		Background(ui.Hex("#1A1A1A")).Border(1, ui.Hex("#3A3A3A")).
		Focusable().Label("密码解锁").Tooltip("请输入解锁密码")
	if btn.Hovered() {
		btn.Background(ui.Hex("#2A2A2A"))
	}
	btn.Children(func() {
		ui.Image(c, unlockFallbackIcon).Size(20, 20)
	})
	if btn.Clicked() {
		a.OpenUnlockPrompt()
	}
}

func (a *App) buildUnlockPromptPanel(c *ui.Context, wait time.Duration) {
	blocked := wait > 0
	ui.Column(c).Key("unlock-prompt").Width(320).Padding(16).Gap(10).Radius(8).
		Background(ui.Hex("#171717")).Border(1, ui.Hex("#3A3A3A")).Children(func() {
		ui.Text(c, "请输入解锁密码").FontSize(15).Bold().TextColor(ui.Hex("#F5F5F5"))
		ui.Text(c, "输入学生端密码可解除断线锁屏；恢复与教师机的连接后也会自动解锁。").FontSize(12).TextColor(ui.Hex("#8E8E8E"))
		ui.TextInput(c, &a.unlockPassInput).Password().Placeholder("解锁密码").FillWidth().
			AutoFocus().Disabled(blocked).OnSubmit(a.tryEmergencyUnlock)
		if a.unlockStatus != "" {
			ui.Text(c, a.unlockStatus).FontSize(12).TextColor(ui.Hex("#F0B040"))
		}
		ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
			if ui.Button(c, "取消").Padding(5, 14).Clicked() {
				a.CloseUnlockPrompt()
			}
			if ui.PrimaryButton(c, "解锁").Padding(5, 16).Disabled(blocked).Clicked() {
				a.tryEmergencyUnlock()
			}
		})
	})
}

// OpenUnlockPrompt opens the operator password prompt on the lock screen.
func (a *App) OpenUnlockPrompt() {
	a.mu.Lock()
	a.unlockPromptOpen = true
	a.unlockPassInput = ""
	if wait := a.unlockBlockRemainingLocked(time.Now()); wait > 0 {
		a.unlockStatus = unlockBlockedStatus(wait)
	} else {
		a.unlockStatus = ""
	}
	a.mu.Unlock()
	a.Invalidate()
}

// CloseUnlockPrompt dismisses the operator password prompt; the screen stays
// locked and the failed-attempt counter is kept so cancelling cannot reset it.
func (a *App) CloseUnlockPrompt() {
	a.mu.Lock()
	a.unlockPromptOpen = false
	a.unlockPassInput = ""
	a.unlockStatus = ""
	a.mu.Unlock()
	a.Invalidate()
}

func (a *App) registerLockTap() {
	now := time.Now()
	if a.lockTapAt.IsZero() || now.Sub(a.lockTapAt) > lockRevealWindow {
		a.lockTapCount = 0
	}
	a.lockTapAt = now
	a.lockTapCount++
	if a.lockTapCount >= lockRevealTaps {
		a.lockTapCount = 0
		a.unlockRevealed = true
	}
}

func (a *App) SetLocked(locked bool, message string) {
	a.mu.Lock()
	a.disconnectLocked = false
	a.mu.Unlock()
	a.applyLocked(locked, message, true)
}

// ApplyControllerLock mirrors a lock state change that the control layer made
// on its own (lock-on-disconnect or auto unlock) in the UI. Unlike SetLocked it
// does not call back into the control layer. disconnect marks a lock raised
// because the teacher connection was lost.
func (a *App) ApplyControllerLock(locked bool, message string, disconnect bool) {
	a.mu.Lock()
	a.disconnectLocked = locked && disconnect
	a.mu.Unlock()
	a.applyLocked(locked, message, false)
}

func (a *App) applyLocked(locked bool, message string, notifyControl bool) {
	a.mu.Lock()
	a.screenLocked = locked
	if message != "" {
		a.lockMessage = message
	}
	if locked {
		a.mode = ModeLock
	} else {
		a.disconnectLocked = false
		a.unlockRevealed = false
		a.unlockPromptOpen = false
		a.unlockPassInput = ""
		a.unlockStatus = ""
		a.unlockFailCount = 0
		a.unlockBlockedUntil = time.Time{}
		a.lockTapCount = 0
		if a.mode == ModeLock {
			a.mode = ModeBar
		}
	}
	w := a.win
	a.mu.Unlock()
	if notifyControl && a.opts.Control != nil {
		_ = a.opts.Control.SetScreenLock(locked, message)
	}
	if w != nil {
		w.Update(func() {
			a.syncWindowOnMain(w, true, locked)
		})
	}
	// The lock screen owns the offline hint and the unlock-password prompt, so
	// the centered reconnect notice must stay hidden while locked and come
	// back if the screen unlocks while still offline.
	if locked {
		a.hideConnectionNotice()
	} else {
		a.mu.Lock()
		disconnected := !a.connected
		a.mu.Unlock()
		if disconnected {
			a.showConnectionNotice()
		}
	}
}

// unlockFallbackAvailable reports whether the operator password fallback (the
// lock icon in the bottom-right corner) is offered. It is available on every
// lock screen reached while the student cannot reach the teacher, whatever the
// cause: the lock-on-disconnect watchdog, a teacher lock that was in place when
// the connection dropped, or any later path that leaves the screen locked while
// offline.
func (a *App) unlockFallbackAvailable() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.unlockFallbackAvailableLocked()
}

func (a *App) unlockFallbackAvailableLocked() bool {
	return a.screenLocked && (a.disconnectLocked || !a.connected)
}

// unlockBlockRemainingLocked returns how long the unlock prompt is still
// throttled. a.mu must be held.
func (a *App) unlockBlockRemainingLocked(now time.Time) time.Duration {
	if a.unlockBlockedUntil.IsZero() || !now.Before(a.unlockBlockedUntil) {
		return 0
	}
	return a.unlockBlockedUntil.Sub(now)
}

func (a *App) unlockBlockRemaining() time.Duration {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.unlockBlockRemainingLocked(time.Now())
}

func unlockBlockedStatus(wait time.Duration) string {
	secs := int((wait + time.Second - 1) / time.Second)
	if secs < 1 {
		secs = 1
	}
	return fmt.Sprintf("密码错误次数过多，请 %d 秒后再试", secs)
}

// recordUnlockFailureLocked counts a wrong password and, after the first few
// free attempts, starts a short escalating delay. a.mu must be held.
func (a *App) recordUnlockFailureLocked(now time.Time) {
	a.unlockFailCount++
	a.unlockPassInput = ""
	if a.unlockFailCount < lockUnlockFreeAttempts {
		a.unlockStatus = "密码错误"
		return
	}
	delay := time.Duration(a.unlockFailCount-lockUnlockFreeAttempts+1) * lockUnlockBackoffBase
	if delay > lockUnlockBackoffMax {
		delay = lockUnlockBackoffMax
	}
	a.unlockBlockedUntil = now.Add(delay)
	a.unlockStatus = unlockBlockedStatus(delay)
}

// tryEmergencyUnlock verifies the locally configured student password and
// releases the screen lock. Every lock screen reached while the teacher is
// unreachable goes through this single verification path.
func (a *App) tryEmergencyUnlock() {
	a.mu.Lock()
	if wait := a.unlockBlockRemainingLocked(time.Now()); wait > 0 {
		a.unlockStatus = unlockBlockedStatus(wait)
		a.mu.Unlock()
		a.Invalidate()
		return
	}
	pass := strings.TrimSpace(a.unlockPassInput)
	if pass == "" {
		a.unlockStatus = "请输入学生端密码"
		a.mu.Unlock()
		a.Invalidate()
		return
	}
	configured := a.exitPasswordHash != ""
	a.mu.Unlock()
	if !configured {
		a.mu.Lock()
		a.unlockStatus = "未设置学生端密码，请等待教师解锁或连接恢复"
		a.unlockPassInput = ""
		a.mu.Unlock()
		a.Invalidate()
		return
	}
	if !a.verifyExitPassword(pass) {
		a.mu.Lock()
		a.recordUnlockFailureLocked(time.Now())
		a.mu.Unlock()
		a.Invalidate()
		return
	}
	a.mu.Lock()
	a.unlockPassInput = ""
	a.mu.Unlock()
	// Prefer the controller's local-password path: it records the unlock
	// reason and, in lock-on-disconnect mode, gives the student a grace
	// period until the next teacher heartbeat instead of immediately re-locking.
	if local, ok := a.opts.Control.(interface{ UnlockScreenFromLocalPassword() error }); ok {
		_ = local.UnlockScreenFromLocalPassword()
		a.applyLocked(false, "", false)
		return
	}
	a.SetLocked(false, "")
}
