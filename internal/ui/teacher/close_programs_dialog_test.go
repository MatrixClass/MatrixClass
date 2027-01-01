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
	for _, want := range []string{"关闭学生机正在运行的程序", "例外", "全部关闭", "刷新列表"} {
		if !tester.HasText(want) {
			t.Fatalf("close-programs dialog missing %q: %v", want, tester.Texts())
		}
	}

	app.closeProgramsKeep = "python.exe, D:\\Exam\\examclient.exe\n\n  notepad.exe "
	if err := tester.Click("全部关闭"); err != nil {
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

// 列表里每行一个「关闭」：点第一行只发那一个程序名（Only），不发全班例外清单，
// 且该行从列表里消失。
func TestCloseProgramsDialogClosesOneProgram(t *testing.T) {
	app, tr, _, _ := newTestTeacherApp()
	students := app.listStudents()
	if len(students) == 0 {
		t.Fatal("need demo students")
	}
	app.selectSingle(students[0].ID)
	app.openCloseProgramsDialog()
	app.closePrograms = []core.ProgramInfo{
		{Name: "chrome.exe", Path: `C:\Program Files\Google\Chrome\chrome.exe`},
		{Name: "python.exe"},
	}

	tester := ui.NewTester(app.View, 1400, 900)
	tester.Frame()
	if !tester.HasText("chrome.exe") || !tester.HasText("python.exe") {
		t.Fatalf("running programs missing from the dialog: %v", tester.Texts())
	}
	if err := tester.Click("关闭"); err != nil {
		t.Fatalf("click 关闭: %v", err)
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
	if len(req.Only) != 1 || req.Only[0] != "chrome.exe" || len(req.Keep) != 0 {
		t.Fatalf("request = %+v, want only chrome.exe and no exceptions", req)
	}
	if len(app.closePrograms) != 1 || app.closePrograms[0].Name != "python.exe" {
		t.Fatalf("list = %+v, want chrome.exe removed", app.closePrograms)
	}
	if !app.closeProgramsOpen {
		t.Fatal("closing one program must keep the dialog open")
	}
}
