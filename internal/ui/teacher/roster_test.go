package teacher

import (
	"encoding/json"
	"testing"
	"time"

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
