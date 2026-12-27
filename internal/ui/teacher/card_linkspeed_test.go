package teacher

import (
	"testing"

	"github.com/egoist/mygo/ui"

)

func TestDeviceCardShowsNicLinkSpeed(t *testing.T) {
	app, _, room := newCheckInApp(t)
	setSpeed := func(mbps int) {
		for _, st := range room.ListStudents() {
			if st.ID == "stu-01" {
				st.LinkSpeedMbps = mbps
				room.UpsertStudent(st)
				return
			}
		}
		t.Fatal("fixture student stu-01 not found")
	}
	tester := ui.NewTester(app.View, 1400, 900)

	setSpeed(1000)
	tester.Frame()
	if !tester.HasText("192.168.10.101 · 2ms · 1Gbps") {
		t.Fatalf("device card does not show the NIC link speed: %v", tester.Texts())
	}

	setSpeed(100)
	tester.Frame()
	if !tester.HasText("192.168.10.101 · 2ms · 100Mbps") {
		t.Fatalf("device card link speed = %v", tester.Texts())
	}

	// An older student build that does not report a speed shows latency only.
	setSpeed(0)
	tester.Frame()
	if !tester.HasText("192.168.10.101 · 2ms") {
		t.Fatalf("device card without link speed = %v", tester.Texts())
	}
}
