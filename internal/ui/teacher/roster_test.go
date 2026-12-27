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

	if app.checkInActive.Load() {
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

func TestExitPasswordDialogPushesNewPasswordToOnlineTargets(t *testing.T) {
	app, tr, room := newCheckInApp(t)
	room.SubmitCheckIn("stu-01", "张三", "20260101")
	room.SubmitCheckIn("stu-02", "李四", "20260102")
	room.UpsertStudent(core.StudentInfo{ID: "stu-03", MachineName: "pc-301-03", Status: core.StatusOffline})

	app.openExitPasswordDialog([]string{"stu-01", "stu-02", "stu-03"})
	if !app.exitPassOpen || len(app.exitPassTargets) != 2 {
		t.Fatalf("expected 2 online targets (offline skipped), open=%v targets=%v", app.exitPassOpen, app.exitPassTargets)
	}
	tester := ui.NewTester(app.View, 1400, 900)
	tester.Frame()
	if !tester.HasText("修改学生端管理密码（2 台）") {
		t.Fatal(tester.Texts())
	}

	app.exitPassInput = "new-pass"
	app.exitPassConfirm = "other"
	app.applyExitPasswordChange()
	if !app.exitPassOpen || app.exitPassError == "" {
		t.Fatal("mismatched confirmation must keep the dialog open with an error")
	}

	app.exitPassConfirm = "new-pass"
	app.applyExitPasswordChange()
	if app.exitPassOpen {
		t.Fatal("dialog must close after sending")
	}
	var targets []string
	var password string
	deadline := time.Now().Add(2 * time.Second)
	for len(targets) == 0 && time.Now().Before(deadline) {
		for _, env := range tr.Broadcasts() {
			if env.Type != protocol.MsgExitPasswordReset {
				continue
			}
			var req struct {
				Password string `json:"password"`
			}
			if err := json.Unmarshal(env.Payload, &req); err != nil {
				t.Fatalf("decode exit password: %v", err)
			}
			password, targets = req.Password, env.TargetIDs
		}
		time.Sleep(10 * time.Millisecond)
	}
	if password != "new-pass" || len(targets) != 2 || targets[0] != "stu-01" || targets[1] != "stu-02" {
		t.Fatalf("sent password=%q targets=%v", password, targets)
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

func TestClassManagerButtonKeepsTheRosterTypedInSettings(t *testing.T) {
	app, _, _ := newCheckInApp(t)
	db, err := store.Open(filepath.Join(t.TempDir(), "teacher.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer db.Close()
	app.store = db

	app.openSettings()
	tester := ui.NewTester(app.View, 1400, 900)
	tester.Frame()
	app.rosterInput = "20260101,张三,计算机1班\n20260102,李四,计算机1班"
	if err := tester.Click("管理班级..."); err != nil {
		t.Fatalf("click 管理班级...: %v", err)
	}
	tester.Frame()
	if app.settingsOpen || !app.classOpen {
		t.Fatalf("settingsOpen=%v classOpen=%v, want the class manager open and settings saved and closed", app.settingsOpen, app.classOpen)
	}
	cfg, ok, err := db.LoadSettings()
	if err != nil || !ok {
		t.Fatalf("LoadSettings: %v ok=%v", err, ok)
	}
	var saved core.ClassBook
	if err := json.Unmarshal([]byte(cfg.Classes), &saved); err != nil {
		t.Fatalf("decode saved classes %q: %v", cfg.Classes, err)
	}
	if len(saved.Classes) != 1 || len(core.ParseRoster(saved.Classes[0].Roster)) != 2 {
		t.Fatalf("roster typed in settings was not saved before the class manager opened: %+v", saved)
	}
	if n := len(core.ParseRoster(cfg.Roster)); n != 2 {
		t.Fatalf("settings roster column has %d entries, want 2", n)
	}
}

func TestClassDeleteNeedsAConfirmationClick(t *testing.T) {
	app, _, _ := newCheckInApp(t)
	app.rosterInput = "20260101,张三,计算机1班"
	app.openClassManager()
	app.newClass()
	app.classNameInput = "计算机2班"
	app.classRosterInput = "20260102,李四,计算机2班"
	app.saveClassEdit()

	tester := ui.NewTester(app.View, 1400, 900)
	tester.Frame()
	if err := tester.Click("删除"); err != nil {
		t.Fatalf("click 删除: %v", err)
	}
	tester.Frame()
	if len(app.classBook.Classes) != 2 {
		t.Fatalf("one click on 删除 must not delete: %+v", app.classBook.Classes)
	}
	if !tester.HasText("确认删除") {
		t.Fatal("armed row must offer 确认删除")
	}
	if err := tester.Click("确认删除"); err != nil {
		t.Fatalf("click 确认删除: %v", err)
	}
	tester.Frame()
	if len(app.classBook.Classes) != 1 || app.classBook.Classes[0].Name != "计算机2班" {
		t.Fatalf("classes after confirm = %+v", app.classBook.Classes)
	}

	// The default name for a new class must not collide with an existing one.
	app.newClass()
	if app.classNameInput != "班级 1" {
		t.Fatalf("new class default name = %q, want the first free 班级 1", app.classNameInput)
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

func TestNetworkTuningSettingsDriveBroadcastAndRuntime(t *testing.T) {
	app, _, _ := newCheckInApp(t)
	db, err := store.Open(filepath.Join(t.TempDir(), "teacher.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer db.Close()
	app.store = db

	app.broadcastFPS = 25
	app.broadcastQual = 95
	app.offlineTimeout = 60
	app.maxRateKBps = 20480
	app.mcastChunk = 1024
	app.syncRuntimeFlags()

	cfg := app.CurrentBroadcastConfig()
	if cfg.FPS != 25 || cfg.Quality != 95 {
		t.Fatalf("broadcast config fps/quality = %d/%d", cfg.FPS, cfg.Quality)
	}
	if app.OfflineTimeout() != 60*time.Second || app.MaxRateKBps() != 20480 || app.McastChunkSize() != 1024 || app.BroadcastFPS() != 25 {
		t.Fatalf("accessors: timeout=%v rate=%d chunk=%d fps=%d", app.OfflineTimeout(), app.MaxRateKBps(), app.McastChunkSize(), app.BroadcastFPS())
	}
	if err := app.savePersistedSettings(); err != nil {
		t.Fatalf("savePersistedSettings: %v", err)
	}

	app2 := New(Options{TeacherID: "t2", Channel: "1", Store: db, Services: app.opts})
	t.Cleanup(func() { _ = app2.Close() })
	if app2.broadcastFPS != 25 || app2.broadcastQual != 95 || app2.offlineTimeout != 60 || app2.maxRateKBps != 20480 || app2.mcastChunk != 1024 {
		t.Fatalf("reloaded tuning = fps %d qual %d timeout %d rate %d chunk %d", app2.broadcastFPS, app2.broadcastQual, app2.offlineTimeout, app2.maxRateKBps, app2.mcastChunk)
	}

	app2.openSettings()
	app2.broadcastFPS = 5
	app2.cancelSettings()
	if app2.BroadcastFPS() != 25 {
		t.Fatalf("cancel did not restore broadcast fps: %d", app2.BroadcastFPS())
	}
}

func TestNetworkSettingsPageShowsTuningControls(t *testing.T) {
	app, _, _ := newCheckInApp(t)
	app.openSettings()
	app.settingsTab = settingsTabNetwork
	tester := ui.NewTester(app.View, 1280, 820)
	tester.Frame()
	for _, want := range []string{"传输与广播", "绑定地址", "网络许可时间（秒）", "最大传输速率（Kbps）", "最大数据包大小（字节）", "屏幕广播帧速率（fps）", "屏幕广播图片质量"} {
		if !tester.HasText(want) {
			t.Fatalf("network settings page missing %q", want)
		}
	}
}
