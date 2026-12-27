package student

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"nexlab/internal/control"
	"nexlab/internal/exitpass"
	"nexlab/internal/ui/demo"
)

// localUnlockControl extends the demo control engine with the local-password
// unlock path implemented by control.Manager.
type localUnlockControl struct {
	*demo.Control
	localUnlocks int
}

func (c *localUnlockControl) UnlockScreenFromLocalPassword() error {
	c.localUnlocks++
	return nil
}

func TestApplyControllerLockShowsDisconnectHintWithoutCallingControl(t *testing.T) {
	ctrl := demo.NewControl()
	app := New(Options{
		StudentID: "stu-01",
		Channel:   "301机房",
		Services: Services{
			Transport: demo.NewTransport("301机房", 1),
			Media:     demo.NewMedia(),
			Control:   ctrl,
			Classroom: demo.NewClassroom(),
			Files:     demo.NewFileTransfer(),
			Exam:      demo.NewExam(),
		},
	})
	tester := ui.NewTester(app.View, 920, 560)

	app.ApplyControllerLock(true, control.DefaultDisconnectLockMessage, true)
	tester.Frame()
	if !app.ScreenLocked() {
		t.Fatal("disconnect lock not reflected in UI")
	}
	if !tester.HasText("与教师机的连接已断开，请检查网络。恢复连接后将自动解锁。") {
		t.Fatal("missing disconnect lock message")
	}
	if !tester.HasText("与教师机的连接已断开，恢复连接或教师解锁后自动恢复") {
		t.Fatal("missing disconnect lock hint")
	}
	if tester.HasText("举手") {
		t.Fatal("disconnect lock must not offer 举手")
	}
	// The controller already changed state; the UI must not call back into it.
	if ctrl.Locked {
		t.Fatal("ApplyControllerLock must not call SetScreenLock on the control engine")
	}

	app.ApplyControllerLock(false, "", false)
	tester.Frame()
	if app.ScreenLocked() || app.mode == ModeLock {
		t.Fatal("unlock not reflected in UI")
	}
	if app.disconnectLocked {
		t.Fatal("disconnect flag not cleared on unlock")
	}

	// A teacher lock replaces the disconnect hint with the teacher one.
	app.SetLocked(true, "请注意听讲")
	tester.Frame()
	if !tester.HasText("键盘与鼠标已被教师端锁定，断网超时或教师解锁后自动恢复") {
		t.Fatal("teacher lock missing teacher hint")
	}
}

func TestEmergencyUnlockUsesLocalPasswordPath(t *testing.T) {
	ctrl := &localUnlockControl{Control: demo.NewControl()}
	app := New(Options{
		StudentID: "stu-01",
		Channel:   "301机房",
		Services: Services{
			Transport: demo.NewTransport("301机房", 1),
			Media:     demo.NewMedia(),
			Control:   ctrl,
			Classroom: demo.NewClassroom(),
			Files:     demo.NewFileTransfer(),
			Exam:      demo.NewExam(),
		},
	})
	hash, err := exitpass.HashPassword("123456")
	if err != nil {
		t.Fatal(err)
	}
	app.exitPasswordHash = hash
	app.ApplyControllerLock(true, control.DefaultDisconnectLockMessage, true)
	app.unlockPassInput = "wrong"
	app.tryEmergencyUnlock()
	if app.unlockStatus != "密码错误" {
		t.Fatalf("wrong password accepted: %q", app.unlockStatus)
	}
	app.unlockPassInput = "123456"
	app.tryEmergencyUnlock()
	if ctrl.localUnlocks != 1 {
		t.Fatalf("local password unlock did not use controller path: %d", ctrl.localUnlocks)
	}
	if app.ScreenLocked() || app.disconnectLocked {
		t.Fatal("screen still locked after local password unlock")
	}
	if ctrl.Locked {
		t.Fatal("local password unlock fell back to SetScreenLock")
	}
}
