package teacher

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"nexlab/internal/classroom"
	"nexlab/internal/core"
	"nexlab/internal/protocol"
	"nexlab/internal/ui/demo"
)

func newRandomPickApp(t *testing.T) (*App, *demo.Transport) {
	t.Helper()
	tr := demo.NewTransport("301机房", 8)
	app := New(Options{
		TeacherID: "teacher-test", TeacherName: "教师端", Channel: "301机房",
		Services: Services{
			Transport: tr, Media: demo.NewMedia(), Control: demo.NewControl(),
			Classroom: demo.NewClassroom(), Files: demo.NewFileTransfer(),
		},
	})
	t.Cleanup(func() { _ = app.Close() })
	return app, tr
}

func TestRandomPickFromToolbarDrawsEveryOnlineStudentOnce(t *testing.T) {
	app, _ := newRandomPickApp(t)
	tester := ui.NewTester(app.View, 1400, 900)
	tester.Frame()

	if err := tester.Click("随机抽人"); err != nil {
		t.Fatalf("click 随机抽人: %v", err)
	}
	tester.Frame()
	if !tester.HasText("点「抽一个」开始") {
		t.Fatal("picker panel did not open with its empty state")
	}

	eligible := classroom.PickEligible(app.listStudents(), app.PickerScope())
	if len(eligible) == 0 {
		t.Fatal("fixture has no eligible student")
	}
	seen := map[string]bool{}
	for i := 0; i < len(eligible); i++ {
		if err := tester.Click("抽一个"); err != nil {
			t.Fatalf("click 抽一个 #%d: %v", i, err)
		}
		tester.Frame()
		picked := app.pickerCurrent
		if picked.ID == "" {
			t.Fatalf("draw #%d picked nobody", i)
		}
		if picked.Status == core.StatusOffline {
			t.Fatalf("draw #%d picked an offline machine: %s", i, picked.ID)
		}
		if seen[picked.ID] {
			t.Fatalf("draw #%d repeated %s inside one cycle", i, picked.ID)
		}
		seen[picked.ID] = true
		if !tester.HasText(pickerStudentTitle(picked)) {
			t.Fatalf("panel does not show the drawn student %q", pickerStudentTitle(picked))
		}
		if !strings.Contains(app.statusNote, "随机抽人") {
			t.Fatalf("status note = %q, want it to mention 随机抽人", app.statusNote)
		}
	}
	if len(seen) != len(eligible) {
		t.Fatalf("drew %d distinct students, want %d", len(seen), len(eligible))
	}
	if app.pickerRemaining != 0 {
		t.Fatalf("remaining = %d after drawing everyone once, want 0", app.pickerRemaining)
	}
	// Everyone has been drawn: the next draw must open a fresh cycle instead of
	// refusing or repeating inside the old one.
	app.DrawRandomStudent()
	if app.pickerCycle != 2 {
		t.Fatalf("cycle = %d after the pool ran out, want 2", app.pickerCycle)
	}
	if len(app.pickerDrawn) != 1 || app.pickerDrawn[0] != app.pickerCurrent.ID {
		t.Fatalf("drawn = %v after a new cycle, want only the fresh pick", app.pickerDrawn)
	}
}

func TestRandomPickCheckedInScopeSkipsAbsentStudents(t *testing.T) {
	app, _ := newRandomPickApp(t)
	app.OpenRandomPick()
	app.pickerScopeIdx = 2 // 仅已签到
	app.pickerRnd = nil

	present := map[string]core.StudentInfo{}
	for _, st := range classroom.PickEligible(app.listStudents(), classroom.PickScopeCheckedIn) {
		present[st.ID] = st
	}
	absent := map[string]bool{}
	for _, st := range app.listStudents() {
		if !st.CheckedIn && st.Status != core.StatusOffline {
			absent[st.ID] = true
		}
	}
	if len(present) == 0 || len(absent) == 0 {
		t.Fatalf("fixture needs both checked-in (%d) and absent (%d) students", len(present), len(absent))
	}
	for i := 0; i < len(present)*3; i++ {
		app.pickerRnd = nil
		app.DrawRandomStudent()
		if absent[app.pickerCurrent.ID] {
			t.Fatalf("drew %s who never checked in", app.pickerCurrent.ID)
		}
		if _, ok := present[app.pickerCurrent.ID]; !ok {
			t.Fatalf("drew %s outside the checked-in scope", app.pickerCurrent.ID)
		}
	}
}

func TestRandomPickResetClearsDrawnList(t *testing.T) {
	app, _ := newRandomPickApp(t)
	app.OpenRandomPick()
	app.DrawRandomStudent()
	app.DrawRandomStudent()
	app.ResetRandomPick()
	if len(app.pickerDrawn) != 0 {
		t.Fatalf("drawn list = %v after reset, want empty", app.pickerDrawn)
	}
	if app.pickerCycle != 1 {
		t.Fatalf("cycle = %d after reset, want 1", app.pickerCycle)
	}
}

func TestRandomPickNotifySendsTargetedChatToPickedStudent(t *testing.T) {
	app, tr := newRandomPickApp(t)
	app.OpenRandomPick()
	app.DrawRandomStudent()
	picked := app.pickerCurrent

	app.NotifyPickedStudent()

	var found *protocol.Envelope
	deadline := time.Now().Add(2 * time.Second)
	for {
		broadcasts := tr.Broadcasts()
		for i := range broadcasts {
			if broadcasts[i].Type == protocol.MsgChat {
				found = &broadcasts[i]
			}
		}
		if found != nil || time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if found == nil {
		t.Fatal("no MsgChat envelope was sent after 通知该学生")
	}
	if len(found.TargetIDs) != 1 || found.TargetIDs[0] != picked.ID {
		t.Fatalf("chat targets = %v, want only %s", found.TargetIDs, picked.ID)
	}
	var msg core.ChatMessage
	if err := json.Unmarshal(found.Payload, &msg); err != nil {
		t.Fatalf("decode chat payload: %v", err)
	}
	if !strings.Contains(msg.Text, "抽到你") {
		t.Fatalf("chat text = %q, want it to tell the student he was picked", msg.Text)
	}
	if msg.TargetID != picked.ID {
		t.Fatalf("payload target = %q, want %q", msg.TargetID, picked.ID)
	}
	if !strings.Contains(app.statusNote, "已通知") {
		t.Fatalf("status note = %q, want a 已通知 confirmation", app.statusNote)
	}
}

func TestRandomPickEmptyClassShowsHint(t *testing.T) {
	empty := demo.NewClassroom()
	for _, st := range empty.ListStudents() {
		empty.RemoveStudent(st.ID)
	}
	app := New(Options{Services: Services{
		Transport: demo.NewTransport("301", 0),
		Media:     demo.NewMedia(),
		Control:   demo.NewControl(),
		Classroom: empty,
		Files:     demo.NewFileTransfer(),
	}})
	t.Cleanup(func() { _ = app.Close() })
	app.OpenRandomPick()
	app.DrawRandomStudent()
	if app.pickerHasCurrent {
		t.Fatal("picked a student from an empty classroom")
	}
	if !strings.Contains(app.statusNote, "没有可抽取的学生") {
		t.Fatalf("status note = %q, want the empty-class hint", app.statusNote)
	}
}
