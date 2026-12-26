package teacher

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"nexlab/internal/store"

	"github.com/egoist/mygo/ui"

	"nexlab/internal/core"
	"nexlab/internal/protocol"
)

func TestCheckInStartCarriesTheClassRoster(t *testing.T) {
	app, tr, _ := newCheckInApp(t)
	app.rosterInput = "20260101,张三,计算机1班\n20260102,李四"
	app.StartCheckIn()

	// The control FIFO sends on its own goroutine.
	var roster []core.RosterEntry
	deadline := time.Now().Add(2 * time.Second)
	for len(roster) == 0 && time.Now().Before(deadline) {
		for _, env := range tr.Broadcasts() {
			if env.Type != protocol.MsgCheckInStart {
				continue
			}
			var req struct {
				Roster []core.RosterEntry `json:"roster"`
			}
			if err := json.Unmarshal(env.Payload, &req); err != nil {
				t.Fatalf("decode check-in start: %v", err)
			}
			roster = req.Roster
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(roster) != 2 || roster[0].Name != "张三" || roster[0].ClassName != "计算机1班" || roster[1].StudentNo != "20260102" {
		t.Fatalf("check-in start roster = %+v", roster)
	}
}

func TestDismissClassClearsCheckedInIdentity(t *testing.T) {
	app, tr, room := newCheckInApp(t)
	db, err := store.Open(filepath.Join(t.TempDir(), "teacher.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer db.Close()
	app.store = db
	app.StartCheckIn()
	room.SubmitCheckIn("stu-01", "张三", "20260101")
	for _, st := range room.ListStudents() {
		if st.ID == "stu-01" {
			st.ClassName = "计算机1班"
			room.UpsertStudent(st)
			if err := db.UpsertStudent(st); err != nil {
				t.Fatalf("UpsertStudent: %v", err)
			}
		}
	}

	app.DismissClass()

	if app.checkInActive {
		t.Fatal("dismiss must end the check-in round")
	}
	for _, st := range room.ListStudents() {
		if st.Name != "" || st.StudentNo != "" || st.ClassName != "" || st.CheckedIn {
			t.Fatalf("student not anonymous after dismiss: %+v", st)
		}
	}
	persisted, err := db.LoadStudents()
	if err != nil {
		t.Fatalf("LoadStudents: %v", err)
	}
	for _, st := range persisted {
		if st.Name != "" || st.StudentNo != "" || st.ClassName != "" {
			t.Fatalf("cleared identity came back from storage: %+v", st)
		}
	}

	sent := false
	deadline := time.Now().Add(2 * time.Second)
	for !sent && time.Now().Before(deadline) {
		for _, env := range tr.Broadcasts() {
			if env.Type == protocol.MsgClassDismiss {
				sent = true
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !sent {
		t.Fatal("students were not told the class was dismissed")
	}
}

func TestTeacherRenamesDeviceAndPushesIt(t *testing.T) {
	app, tr, room := newCheckInApp(t)
	room.SubmitCheckIn("stu-01", "李四", "20260102")
	app.renameTarget = "stu-01"
	app.renameInput = " 301-02 "
	app.applyDeviceRename()

	var sent string
	deadline := time.Now().Add(2 * time.Second)
	for sent == "" && time.Now().Before(deadline) {
		for _, env := range tr.Broadcasts() {
			if env.Type != protocol.MsgDeviceRename {
				continue
			}
			var req struct {
				Name string `json:"name"`
			}
			if err := json.Unmarshal(env.Payload, &req); err != nil {
				t.Fatalf("decode rename: %v", err)
			}
			sent = req.Name
		}
		time.Sleep(10 * time.Millisecond)
	}
	if sent != "301-02" {
		t.Fatalf("pushed device name = %q", sent)
	}
	for _, st := range room.ListStudents() {
		if st.ID == "stu-01" && st.MachineName != "301-02" {
			t.Fatalf("local record not updated: %q", st.MachineName)
		}
	}
}

func TestBatchRenameListsEachOnlineDeviceSeparately(t *testing.T) {
	app, tr, room := newCheckInApp(t)
	room.SubmitCheckIn("stu-01", "张三", "20260101")
	room.SubmitCheckIn("stu-02", "李四", "20260102")
	for _, st := range room.ListStudents() {
		switch st.ID {
		case "stu-01":
			st.MachineName = "pc-301-01"
		case "stu-02":
			st.MachineName = "pc-301-02"
		}
		room.UpsertStudent(st)
	}
	room.UpsertStudent(core.StudentInfo{ID: "stu-03", MachineName: "pc-301-03", Status: core.StatusOffline})

	app.openBatchRename([]string{"stu-01", "stu-02", "stu-03"})
	if !app.renameOpen || len(app.renameBatch) != 2 {
		t.Fatalf("expected a 2-row rename list (offline skipped), open=%v rows=%+v", app.renameOpen, app.renameBatch)
	}
	tester := ui.NewTester(app.View, 1400, 900)
	tester.Frame()
	if !tester.HasText("批量修改设备名称（2 台）") || len(app.renameBatch) != 2 || app.renameBatch[0].orig != "pc-301-01" || app.renameBatch[1].orig != "pc-301-02" {
		t.Fatal("rename list must show one row per online device and skip offline ones")
	}

	app.renameBatch[0].input = " 301-01 "
	app.renameBatch[1].input = "pc-301-02" // unchanged
	app.applyBatchRename()
	if app.renameOpen || app.renameBatch != nil {
		t.Fatal("batch rename must close the modal")
	}

	sent := map[string]string{}
	deadline := time.Now().Add(2 * time.Second)
	for len(sent) < 1 && time.Now().Before(deadline) {
		for _, env := range tr.Broadcasts() {
			if env.Type != protocol.MsgDeviceRename {
				continue
			}
			var req struct {
				Name string `json:"name"`
			}
			if err := json.Unmarshal(env.Payload, &req); err != nil {
				t.Fatalf("decode rename: %v", err)
			}
			sent[req.Name] = req.Name
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, ok := sent["301-01"]; !ok || len(sent) != 1 {
		t.Fatalf("expected exactly one rename push for 301-01, got %v", sent)
	}
	for _, st := range room.ListStudents() {
		switch st.ID {
		case "stu-01":
			if st.MachineName != "301-01" {
				t.Fatalf("stu-01 name = %q", st.MachineName)
			}
		case "stu-02":
			if st.MachineName != "pc-301-02" {
				t.Fatalf("unchanged stu-02 was renamed: %q", st.MachineName)
			}
		}
	}
}

func TestClassManagerActivatesOneRosterAtATime(t *testing.T) {
	app, tr, _ := newCheckInApp(t)
	db, err := store.Open(filepath.Join(t.TempDir(), "teacher.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer db.Close()
	app.store = db
	app.rosterInput = "20260101,张三,计算机1班"

	app.openClassManager()
	if len(app.classBook.Classes) != 1 || app.classBook.Active != "班级 1" {
		t.Fatalf("old roster must become 班级 1: %+v", app.classBook)
	}
	app.newClass()
	app.classNameInput = "计算机2班"
	app.classRosterInput = "20260102,李四,计算机2班\n20260103,王五,计算机2班"
	app.saveClassEdit()
	if len(app.classBook.Classes) != 2 {
		t.Fatalf("classes = %+v", app.classBook.Classes)
	}
	// A new class does not steal the active mark.
	if app.classBook.Active != "班级 1" || app.rosterInput != "20260101,张三,计算机1班" {
		t.Fatalf("active changed by creating a class: %+v", app.classBook)
	}

	app.activateClass(1)
	if app.classBook.Active != "计算机2班" || len(core.ParseRoster(app.rosterInput)) != 2 {
		t.Fatalf("activate failed: active=%q roster=%q", app.classBook.Active, app.rosterInput)
	}
	tester := ui.NewTester(app.View, 1400, 900)
	tester.Frame()
	if !tester.HasText("管理班级") || !tester.HasText("计算机2班") || !tester.HasText("班级 1") {
		t.Fatal("class manager must list both classes")
	}

	app.StartCheckIn()
	var roster []core.RosterEntry
	deadline := time.Now().Add(2 * time.Second)
	for len(roster) == 0 && time.Now().Before(deadline) {
		for _, env := range tr.Broadcasts() {
			if env.Type != protocol.MsgCheckInStart {
				continue
			}
			var req struct {
				Roster []core.RosterEntry `json:"roster"`
			}
			if err := json.Unmarshal(env.Payload, &req); err != nil {
				t.Fatalf("decode check-in start: %v", err)
			}
			roster = req.Roster
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(roster) != 2 || roster[0].Name != "李四" || roster[1].Name != "王五" {
		t.Fatalf("check-in must send only the active class roster, got %+v", roster)
	}

	cfg, ok, err := db.LoadSettings()
	if err != nil || !ok {
		t.Fatalf("LoadSettings: %v ok=%v", err, ok)
	}
	var saved core.ClassBook
	if err := json.Unmarshal([]byte(cfg.Classes), &saved); err != nil {
		t.Fatalf("decode saved classes %q: %v", cfg.Classes, err)
	}
	if saved.Active != "计算机2班" || len(saved.Classes) != 2 || len(core.ParseRoster(saved.Classes[0].Roster)) != 1 {
		t.Fatalf("saved class book = %+v", saved)
	}

	// Deleting the active class falls back to the first remaining one.
	app.deleteClass(1)
	if app.classBook.Active != "班级 1" || app.rosterInput != "20260101,张三,计算机1班" || len(app.classBook.Classes) != 1 {
		t.Fatalf("after delete: %+v roster=%q", app.classBook, app.rosterInput)
	}
}

func TestDeviceCardShowsCheckedInIdentity(t *testing.T) {
	app, _, room := newCheckInApp(t)
	room.SubmitCheckIn("stu-01", "张三", "20260101")
	for _, st := range room.ListStudents() {
		if st.ID == "stu-01" {
			st.ClassName = "计算机1班"
			room.UpsertStudent(st)
		}
	}
	tester := ui.NewTester(app.View, 1400, 900)
	tester.Frame()
	if !tester.HasText("张三 · 20260101 · 计算机1班") {
		t.Fatal("device card is missing the checked-in name, student number and class")
	}
}
