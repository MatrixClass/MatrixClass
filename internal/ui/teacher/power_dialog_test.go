package teacher

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"nexlab/internal/core"
	"nexlab/internal/protocol"
)

func lastPowerCommand(t *testing.T, tr interface{ Broadcasts() []protocol.Envelope }, want int) core.PowerCommand {
	t.Helper()
	waitForTeacherFileTasks(t, 2*time.Second, func() bool {
		n := 0
		for _, env := range tr.Broadcasts() {
			if env.Type == protocol.MsgPowerCommand {
				n++
			}
		}
		return n >= want
	})
	var cmd core.PowerCommand
	for _, env := range tr.Broadcasts() {
		if env.Type == protocol.MsgPowerCommand {
			_ = json.Unmarshal(env.Payload, &cmd)
		}
	}
	return cmd
}

// The remote power dialog asks first, like 极域's CShutdownDlg: force shut
// down with no message, or show the teacher's countdown notice first.
func TestPowerDialogSendsForceOrCountdownNotice(t *testing.T) {
	app, tr, _, ctrl := newTestTeacherApp()
	students := app.listStudents()
	if len(students) == 0 {
		t.Fatal("need demo students")
	}
	app.selectSingle(students[0].ID)
	app.openPowerDialog(core.PowerShutdown)
	tester := ui.NewTester(app.View, 1400, 900)
	tester.Frame()
	for _, want := range []string{
		"关闭学生端计算机",
		"关闭学生端电脑(&S)",
		"关闭学生端电脑并重新启动(&R)",
		"强行关闭且不提示消息(&F)",
		"关闭前显示以下消息(&M)",
	} {
		if !tester.HasText(want) {
			t.Fatalf("power dialog missing %q: %v", want, tester.Texts())
		}
	}

	// Defaults: force shut down with no message.
	if err := tester.Click("确定"); err != nil {
		t.Fatalf("click 确定: %v", err)
	}
	if got := lastPowerCommand(t, tr, 1); got.Action != core.PowerShutdown || !got.Force || got.Seconds != 0 || got.Message != "" {
		t.Fatalf("force power command = %+v", got)
	}
	if len(ctrl.PowerCalls) != 0 {
		t.Fatalf("power command must not run on the teacher machine: %v", ctrl.PowerCalls)
	}

	// Countdown notice: bad seconds are refused, valid ones ride with the
	// message.
	app.openPowerDialog(core.PowerShutdown)
	app.powerForce = false
	app.powerNotify = true
	app.powerSeconds = "abc"
	tester.Frame()
	if err := tester.Click("确定"); err != nil {
		t.Fatalf("click 确定: %v", err)
	}
	if app.powerError == "" || !app.powerOpen {
		t.Fatalf("invalid seconds must keep the dialog open with an error, error=%q open=%v", app.powerError, app.powerOpen)
	}
	app.powerSeconds = "45"
	app.powerMessage = "教师将关闭您的计算机。"
	tester.Frame()
	if err := tester.Click("确定"); err != nil {
		t.Fatalf("click 确定: %v", err)
	}
	got := lastPowerCommand(t, tr, 2)
	if got.Action != core.PowerShutdown || got.Seconds != 45 || got.Message != "教师将关闭您的计算机。" || got.Force {
		t.Fatalf("countdown power command = %+v", got)
	}

	// Reboot entry uses the same dialog with the reboot action.
	app.openPowerDialog(core.PowerReboot)
	app.powerNotify = false
	app.powerForce = true
	tester.Frame()
	if !tester.HasText("重新启动学生端计算机") {
		t.Fatalf("reboot dialog title missing: %v", tester.Texts())
	}
	if err := tester.Click("确定"); err != nil {
		t.Fatalf("click 确定: %v", err)
	}
	if got := lastPowerCommand(t, tr, 3); got.Action != core.PowerReboot || !got.Force {
		t.Fatalf("reboot power command = %+v", got)
	}
}
