package teacher

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"nexlab/internal/core"
	"nexlab/internal/protocol"
	"nexlab/internal/ui/demo"
)

func newCheckInApp(t *testing.T) (*App, *demo.Transport, *demo.Classroom) {
	t.Helper()
	tr := demo.NewTransport("301机房", 8)
	room := demo.NewClassroom()
	app := New(Options{
		TeacherID: "teacher-test", TeacherName: "教师端", Channel: "301机房",
		Services: Services{
			Transport: tr, Media: demo.NewMedia(), Control: demo.NewControl(),
			Classroom: room, Files: demo.NewFileTransfer(),
		},
	})
	t.Cleanup(func() { _ = app.Close() })
	return app, tr, room
}

func TestCheckInCardShowsPendingMachinesAndRemindsThem(t *testing.T) {
	app, tr, room := newCheckInApp(t)
	tester := ui.NewTester(app.View, 1400, 900)
	tester.Frame()

	if err := tester.Click("点名签到"); err != nil {
		t.Fatalf("click 点名签到: %v", err)
	}
	tester.Frame()
	if !app.checkInActive {
		t.Fatal("check-in did not become active")
	}

	room.SubmitCheckIn("stu-01", "张三", "20260101")
	room.SubmitCheckIn("stu-02", "李四", "20260102")
	tester.Frame()

	sum := app.checkInSummary()
	if sum.Checked != 2 {
		t.Fatalf("checked = %d, want 2", sum.Checked)
	}
	if len(sum.Pending) == 0 {
		t.Fatal("fixture should still have machines that did not check in")
	}
	if !tester.HasText(fmt.Sprintf("已签到 %d / 应到 %d", sum.Checked, sum.Expected)) {
		t.Fatalf("card does not show the attendance counters (checked=%d expected=%d)", sum.Checked, sum.Expected)
	}
	if !tester.HasText("未签到：") {
		t.Fatal("card does not list the machines that did not check in")
	}
	for _, st := range sum.Pending {
		if st.Status == core.StatusOffline {
			t.Fatalf("offline machine %s counted as pending", st.ID)
		}
	}

	want := make(map[string]bool, len(sum.Pending))
	for _, st := range sum.Pending {
		want[st.ID] = true
	}
	if err := tester.Click(fmt.Sprintf("提醒未签到 (%d)", len(sum.Pending))); err != nil {
		t.Fatalf("click 提醒未签到: %v", err)
	}
	tester.Frame()

	var found *protocol.Envelope
	deadline := time.Now().Add(2 * time.Second)
	for {
		for i, env := range tr.Broadcasts() {
			if env.Type == protocol.MsgCheckInStart && len(env.TargetIDs) > 0 {
				found = &tr.Broadcasts()[i]
			}
		}
		if found != nil || time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if found == nil {
		t.Fatal("提醒未签到 did not push a targeted MsgCheckInStart")
	}
	if len(found.TargetIDs) != len(want) {
		t.Fatalf("reminded %d machines, want %d", len(found.TargetIDs), len(want))
	}
	for _, id := range found.TargetIDs {
		if !want[id] {
			t.Fatalf("reminded %s, which had already checked in or is offline", id)
		}
		if id == "stu-01" || id == "stu-02" {
			t.Fatalf("reminded %s although it already checked in", id)
		}
	}
}

func TestCheckInRemindIsIgnoredBeforeStart(t *testing.T) {
	app, tr, _ := newCheckInApp(t)
	app.RemindUncheckedStudents()
	if tr.Broadcasts() != nil {
		t.Fatalf("reminded before check-in started: %v", tr.Broadcasts())
	}
	if app.statusNote == "" {
		t.Fatal("no status note explaining that check-in has not started")
	}
}

func TestEndCheckInFreezesTheRound(t *testing.T) {
	app, _, _ := newCheckInApp(t)
	app.StartCheckIn()
	app.EndCheckIn()
	if app.checkInActive {
		t.Fatal("check-in is still active after 结束点名")
	}
	app.RemindUncheckedStudents()
	if app.checkInActive {
		t.Fatal("reminding after the round ended restarted it")
	}
}

func TestCheckInProgressSurvivesRosterRefresh(t *testing.T) {
	app, _, room := newCheckInApp(t)
	app.StartCheckIn()
	room.SubmitCheckIn("stu-03", "", "")
	room.UpsertStudent(core.StudentInfo{ID: "stu-99", MachineName: "PC-99", Status: core.StatusOnline})
	sum := app.checkInSummary()
	if sum.Checked != 1 {
		t.Fatalf("checked = %d, want 1", sum.Checked)
	}
	var sawNew bool
	for _, st := range sum.Pending {
		if st.ID == "stu-99" {
			sawNew = true
		}
	}
	if !sawNew {
		t.Fatal("a machine that joined mid-round should show up as pending")
	}
}
