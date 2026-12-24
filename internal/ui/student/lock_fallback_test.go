package student

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"nexlab/internal/control"
	"nexlab/internal/exitpass"
)

func newFallbackLockApp(t *testing.T) (*App, *ui.Tester) {
	t.Helper()
	app := newTestStudentApp()
	hash, err := exitpass.HashPassword("site-pass")
	if err != nil {
		t.Fatal(err)
	}
	app.exitPasswordHash = hash
	return app, ui.NewTester(app.View, 920, 560)
}

func TestUnlockFallbackShowsForAnyOfflineLockReason(t *testing.T) {
	// 1) lock-on-disconnect watchdog fired; 2) teacher lock while the teacher
	// is already unreachable. Both must expose the same bottom-right fallback.
	for name, lock := range map[string]func(*App){
		"disconnect watch": func(a *App) {
			a.SetConnectionState(false, "")
			a.ApplyControllerLock(true, control.DefaultDisconnectLockMessage, true)
		},
		"teacher lock while offline": func(a *App) {
			a.SetConnectionState(false, "")
			a.SetLocked(true, "课堂练习中")
		},
		"offline without stated reason": func(a *App) {
			a.connected = false
			a.SetLocked(true, "已被锁定")
		},
	} {
		t.Run(name, func(t *testing.T) {
			app, tester := newFallbackLockApp(t)
			lock(app)
			tester.Frame()
			if !tester.HasText("密码解锁") {
				t.Fatal("bottom-right unlock fallback missing on offline lock screen")
			}
			if err := tester.Click("密码解锁"); err != nil {
				t.Fatalf("click fallback: %v", err)
			}
			tester.Frame()
			if !app.unlockPromptOpen || !tester.HasText("请输入解锁密码") {
				t.Fatal("unlock prompt not opened")
			}
			app.unlockPassInput = "site-pass"
			if err := tester.Click("解锁"); err != nil {
				t.Fatalf("click 解锁: %v", err)
			}
			tester.Frame()
			if app.ScreenLocked() || app.unlockPromptOpen {
				t.Fatal("correct password did not clear the lock")
			}
		})
	}
}

func TestUnlockFallbackHiddenWhenConnectedAndThrottlesWrongPasswords(t *testing.T) {
	app, tester := newFallbackLockApp(t)
	app.SetConnectionState(true, "")
	app.SetLocked(true, "教师锁定")
	tester.Frame()
	if !app.ScreenLocked() {
		t.Fatal("expected teacher lock")
	}
	if app.unlockFallbackAvailable() || tester.HasText("密码解锁") {
		t.Fatal("fallback must stay hidden while the teacher is reachable")
	}

	// Offline lock: the first two wrong attempts are free, the third starts a delay.
	app.SetConnectionState(false, "")
	app.OpenUnlockPrompt()
	for i := 0; i < 2; i++ {
		app.unlockPassInput = "bad"
		app.tryEmergencyUnlock()
		if app.unlockStatus != "密码错误" {
			t.Fatalf("attempt %d status = %q", i+1, app.unlockStatus)
		}
	}
	app.unlockPassInput = "bad"
	app.tryEmergencyUnlock()
	if app.unlockBlockRemaining() <= 0 {
		t.Fatal("third wrong password should throttle")
	}
	if !app.ScreenLocked() {
		t.Fatal("throttling must keep the screen locked")
	}
	// Even the right password is refused while throttled.
	app.unlockPassInput = "site-pass"
	app.tryEmergencyUnlock()
	if !app.ScreenLocked() {
		t.Fatal("unlock during throttle must be refused")
	}
	// Cancelling the prompt must keep the screen locked and not reset the throttle.
	app.CloseUnlockPrompt()
	if !app.ScreenLocked() || app.unlockBlockRemaining() <= 0 {
		t.Fatal("cancel must not reset lock or throttle")
	}
}
