package teacher

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"nexlab/internal/core"
)

// The header row is outside the scroll container and the rows are inside it,
// so the flexible name column only lines up when the 操作 column has the same
// fixed width in both.
func TestClassManagerColumnsAlignWithHeader(t *testing.T) {
	app, _, _ := newCheckInApp(t)
	app.classBook.Classes = []core.ClassRoster{{Name: "班级 1", Roster: "20260101,张三,计算机1班\n20260102,李四,计算机1班\n20260103,王五,计算机1班"}}
	app.classBook.Active = "班级 1"
	app.rosterInput = app.classBook.Classes[0].Roster
	app.classOpen = true
	app.classEditIdx = classModeList
	app.classDeleteIdx = -1
	tester := ui.NewTester(app.View, 1400, 900)
	tester.Frame()

	nameHeader, ok := tester.Find("班级名称")
	if !ok {
		t.Fatal("class manager header not found")
	}
	activeHeader, _ := tester.Find("激活")
	rowName, ok := tester.Find("✓ 班级 1")
	if !ok {
		t.Fatal("class row not found")
	}
	rowActive, _ := tester.Find("是")
	if rowName.X != nameHeader.X || rowName.W != nameHeader.W || rowActive.X != activeHeader.X {
		t.Fatalf("columns shifted: name header %+v row %+v, 激活 header %+v row %+v", nameHeader, rowName, activeHeader, rowActive)
	}
}
