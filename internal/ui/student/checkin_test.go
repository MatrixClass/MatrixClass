package student

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"nexlab/internal/core"
	"nexlab/internal/protocol"
	"nexlab/internal/ui/demo"
)

func TestStudentCheckInPicksFromRosterAndFallsBackToManual(t *testing.T) {
	tr := demo.NewTransport("301机房", 1)
	app := New(Options{
		StudentID: "stu-01", StudentNo: "202601", MachineName: "LAB-PC01", Channel: "301机房",
		Services: Services{
			Transport: tr, Media: demo.NewMedia(), Control: demo.NewControl(),
			Classroom: demo.NewClassroom(), Files: demo.NewFileTransfer(), Exam: demo.NewExam(),
		},
	})
	defer app.Close()
	app.SetCheckInRoster([]core.RosterEntry{
		{StudentNo: "20260101", Name: "张三", ClassName: "计算机1班"},
		{StudentNo: "20260102", Name: "李四", ClassName: "计算机1班"},
	})
	app.OpenMode(ModeCheckIn)
	tester := ui.NewTester(app.View, 720, 460)
	tester.Frame()
	if !tester.HasText("20260102  李四  计算机1班") {
		t.Fatal("roster row missing from the check-in list")
	}
	app.SubmitCheckIn()
	if app.CheckInSubmitted() {
		t.Fatal("check-in must wait for a roster pick")
	}
	if err := tester.Click("20260102  李四  计算机1班"); err != nil {
		t.Fatalf("click roster row: %v", err)
	}
	tester.Frame()
	if err := tester.Click("确认签到"); err != nil {
		t.Fatalf("click 确认签到: %v", err)
	}
	if !app.CheckInSubmitted() {
		t.Fatal("picking a roster row must allow check-in")
	}
	var sent map[string]string
	for _, env := range tr.Broadcasts() {
		if env.Type == protocol.MsgCheckInSubmit {
			_ = json.Unmarshal(env.Payload, &sent)
		}
	}
	if sent["name"] != "李四" || sent["student_no"] != "20260102" || sent["class_name"] != "计算机1班" {
		t.Fatalf("submitted identity = %v", sent)
	}

	app.OpenMode(ModeCheckIn)
	tester.Frame()
	if err := tester.Click("不在名单里？手动输入"); err != nil {
		t.Fatalf("click manual input: %v", err)
	}
	tester.Frame()
	app.checkInClass, app.checkInName, app.checkInNo = "计算机2班", "王五", "20260199"
	app.SubmitCheckIn()
	if !app.CheckInSubmitted() {
		t.Fatal("manual entry must still check in")
	}
}

func TestStudentDismissClassClearsCheckInState(t *testing.T) {
	app := newTestStudentApp()
	defer app.Close()
	app.SetCheckInRoster([]core.RosterEntry{{StudentNo: "20260101", Name: "张三", ClassName: "计算机1班"}})
	app.OpenMode(ModeCheckIn)
	app.mu.Lock()
	app.checkInPick = 0
	app.mu.Unlock()
	app.SubmitCheckIn()
	if !app.CheckInSubmitted() {
		t.Fatal("roster pick must check in")
	}

	app.DismissClass()

	if app.CheckInSubmitted() || app.checkInName != "" || app.checkInClass != "" || app.checkInNo != "" || len(app.checkInRoster) != 0 {
		t.Fatalf("check-in state survived dismiss: submitted=%v name=%q class=%q no=%q roster=%d",
			app.CheckInSubmitted(), app.checkInName, app.checkInClass, app.checkInNo, len(app.checkInRoster))
	}
	if app.Mode() != ModeBar {
		t.Fatalf("mode = %d, want the floating bar", app.Mode())
	}
	if strings.Contains(app.statusNote, "签到成功") || !strings.Contains(app.statusNote, "已连接频道") {
		t.Fatalf("status note after dismiss = %q, want the connected note", app.statusNote)
	}
}

func TestStudentFloatingBarShowsStudentNoOrUnsigned(t *testing.T) {
	tr := demo.NewTransport("301机房", 1)
	app := New(Options{
		StudentID: "stu-01", MachineName: "LAB-PC01", Channel: "301机房",
		Services: Services{
			Transport: tr, Media: demo.NewMedia(), Control: demo.NewControl(),
			Classroom: demo.NewClassroom(), Files: demo.NewFileTransfer(), Exam: demo.NewExam(),
		},
	})
	defer app.Close()
	app.setBarHovered(true)
	tester := ui.NewTester(app.View, 740, 160)
	tester.Frame()
	if !tester.HasText("LAB-PC01 (未签到)") || tester.HasText("202601") {
		t.Fatalf("bar before check-in = %v", tester.Texts())
	}

	app.SetCheckInRoster([]core.RosterEntry{{StudentNo: "20260102", Name: "李四", ClassName: "计算机1班"}})
	app.OpenMode(ModeCheckIn)
	app.mu.Lock()
	app.checkInPick = 0
	app.mu.Unlock()
	app.SubmitCheckIn()
	app.OpenMode(ModeBar)
	tester.Frame()
	if !tester.HasText("LAB-PC01 (20260102)") || tester.HasText("未签到") {
		t.Fatalf("bar after check-in = %v", tester.Texts())
	}

	app.DismissClass()
	tester.Frame()
	if !tester.HasText("LAB-PC01 (未签到)") || tester.HasText("LAB-PC01 (20260102)") {
		t.Fatalf("bar after 下课 = %v", tester.Texts())
	}
}

// A client restarted mid-lesson gets its checked-in identity back from the
// teacher's registration resync instead of showing 未签到 again.
func TestStudentRestoreCheckInShowsStudentNo(t *testing.T) {
	tr := demo.NewTransport("301机房", 1)
	app := New(Options{
		StudentID: "stu-01", MachineName: "LAB-PC01", Channel: "301机房",
		Services: Services{
			Transport: tr, Media: demo.NewMedia(), Control: demo.NewControl(),
			Classroom: demo.NewClassroom(), Files: demo.NewFileTransfer(), Exam: demo.NewExam(),
		},
	})
	defer app.Close()
	app.setBarHovered(true)
	tester := ui.NewTester(app.View, 740, 160)
	tester.Frame()
	if !tester.HasText("LAB-PC01 (未签到)") {
		t.Fatalf("fresh client bar = %v", tester.Texts())
	}

	app.SetCheckInRoster([]core.RosterEntry{{StudentNo: "20260102", Name: "李四", ClassName: "计算机1班"}})
	app.RestoreCheckIn("计算机1班", "李四", "20260102")
	tester.Frame()
	if !tester.HasText("LAB-PC01 (20260102)") || tester.HasText("未签到") {
		t.Fatalf("bar after restore = %v", tester.Texts())
	}
	if app.mode == ModeCheckIn {
		t.Fatal("restoring a checked-in identity must not reopen the check-in form")
	}
	if note := app.statusNote; !strings.Contains(note, "签到成功: 李四 (20260102)") {
		t.Fatalf("status note after restore = %q", note)
	}
}

func TestStudentDeviceNameSettingOverridesHostname(t *testing.T) {
	dir := t.TempDir()
	opts := Options{
		MachineName:      "LAB-PC01",
		ExitPasswordPath: filepath.Join(dir, "student-exit-password.sha256"),
		ChannelPath:      filepath.Join(dir, "student-channel-id"),
		OnSetupComplete:  func(string) {},
	}
	app := New(opts)
	defer app.Close()
	if app.MachineName() != "LAB-PC01" {
		t.Fatalf("default device name = %q, want the hostname", app.MachineName())
	}
	if err := app.saveDeviceName("301-01"); err != nil {
		t.Fatalf("saveDeviceName: %v", err)
	}
	if app.MachineName() != "301-01" {
		t.Fatalf("device name = %q, want 301-01", app.MachineName())
	}
	reopened := New(opts)
	defer reopened.Close()
	if reopened.MachineName() != "301-01" {
		t.Fatalf("device name not persisted: %q", reopened.MachineName())
	}
	if err := reopened.saveDeviceName("LAB-PC01"); err != nil {
		t.Fatalf("clear device name: %v", err)
	}
	if reopened.MachineName() != "LAB-PC01" {
		t.Fatalf("hostname must clear the override, got %q", reopened.MachineName())
	}
	// The teacher pushes a name over MsgDeviceRename.
	if err := reopened.SetDeviceName("301-02"); err != nil {
		t.Fatalf("SetDeviceName: %v", err)
	}
	if reopened.MachineName() != "301-02" || reopened.deviceNameInput != "301-02" {
		t.Fatalf("pushed name not applied: %q / %q", reopened.MachineName(), reopened.deviceNameInput)
	}
	again := New(opts)
	defer again.Close()
	if again.MachineName() != "301-02" {
		t.Fatalf("pushed name not persisted: %q", again.MachineName())
	}
}
