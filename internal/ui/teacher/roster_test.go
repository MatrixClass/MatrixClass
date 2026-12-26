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
