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
	if !app.checkInActive.Load() {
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

func TestCheckInPageShowsRosterAndOpensClassManager(t *testing.T) {
	app, _, room := newCheckInApp(t)
	room.SubmitCheckIn("stu-01", "张三", "20260101")
	app.rosterInput = "20260101,张三,计算机1班\n20260102,李四,计算机1班"
	app.SetMainTab(TabCheckIn)
	tester := ui.NewTester(app.View, 1400, 900)
	tester.Frame()

	for _, want := range []string{"当前班级：班级 1", "名单 2 人", "未签到：", "管理班级...", "发起点名"} {
		if !tester.HasText(want) {
			t.Fatalf("check-in page is missing %q", want)
		}
	}
	// The roster itself lives in 管理班级; the page only lists who is missing.
	if tester.HasText("20260101  张三  计算机1班") {
		t.Fatalf("check-in page must not list the roster: %v", tester.Texts())
	}
	if app.checkInActive.Load() {
		t.Fatal("opening the page must not start a round")
	}
	if err := tester.Click("发起点名"); err != nil {
		t.Fatalf("click 发起点名: %v", err)
	}
	tester.Frame()
	if !app.checkInActive.Load() {
		t.Fatal("发起点名 did not start the round")
	}
	if !tester.HasText("点名中") || !tester.HasText("提醒未签到 (7)") {
		t.Fatalf("page does not show the round state: %v", tester.Texts())
	}
	room.SubmitCheckIn("stu-02", "李四", "20260102")
	tester.Frame()
	if !tester.HasText("已签到 1 / 应到 7") {
		t.Fatalf("page does not refresh the attendance counters: %v", tester.Texts())
	}
	if err := tester.Click("管理班级..."); err != nil {
		t.Fatalf("click 管理班级...: %v", err)
	}
	tester.Frame()
	if !app.classOpen || !tester.HasText("新建班级") {
		t.Fatal("管理班级... on the check-in page did not open the class manager")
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
	if app.checkInActive.Load() {
		t.Fatal("check-in is still active after 结束点名")
	}
	app.RemindUncheckedStudents()
	if app.checkInActive.Load() {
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
