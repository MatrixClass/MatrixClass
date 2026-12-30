package teacher

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"nexlab/internal/core"
	"nexlab/internal/protocol"
)

// The cleanup dialog sends the exception list as process patterns, so a
// program the teacher keeps (an exam client, an IDE) survives the close-all.
func TestCloseProgramsDialogSendsExceptions(t *testing.T) {
	app, tr, _, _ := newTestTeacherApp()
	students := app.listStudents()
	if len(students) == 0 {
		t.Fatal("need demo students")
	}
	app.selectSingle(students[0].ID)
	app.openCloseProgramsDialog()

	tester := ui.NewTester(app.View, 1400, 900)
	tester.Frame()
	for _, want := range []string{"关闭学生机正在运行的程序", "例外", "确定"} {
		if !tester.HasText(want) {
			t.Fatalf("close-programs dialog missing %q: %v", want, tester.Texts())
		}
	}

	app.closeProgramsKeep = "python.exe, D:\\Exam\\examclient.exe\n\n  notepad.exe "
	if err := tester.Click("确定"); err != nil {
		t.Fatalf("click 确定: %v", err)
	}

	waitForTeacherFileTasks(t, 2*time.Second, func() bool {
		for _, env := range tr.Broadcasts() {
			if env.Type == protocol.MsgClosePrograms {
				return true
			}
		}
		return false
	})
	var req core.CloseProgramsRequest
	for _, env := range tr.Broadcasts() {
		if env.Type == protocol.MsgClosePrograms {
			_ = json.Unmarshal(env.Payload, &req)
		}
	}
	want := []string{"python.exe", "D:\\Exam\\examclient.exe", "notepad.exe"}
	if len(req.Keep) != len(want) {
		t.Fatalf("keep = %v, want %v", req.Keep, want)
	}
	for i := range want {
		if req.Keep[i] != want[i] {
			t.Fatalf("keep = %v, want %v", req.Keep, want)
		}
	}
	if app.closeProgramsOpen {
		t.Fatal("dialog must close after sending")
	}
}
