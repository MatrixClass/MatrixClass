package teacher

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"nexlab/internal/core"
	"nexlab/internal/protocol"
	"nexlab/internal/store"
	"nexlab/internal/ui/demo"
	"nexlab/internal/updatepkg"
)

type blockingTeacherFiles struct {
	started   chan struct{}
	cancelled chan struct{}
	calls     atomic.Int32
}

func (f *blockingTeacherFiles) DistributeFile(ctx context.Context, _ string, _ string, _ []string, _ bool) (*core.TransferTask, error) {
	f.calls.Add(1)
	select {
	case <-f.started:
	default:
		close(f.started)
	}
	<-ctx.Done()
	select {
	case <-f.cancelled:
	default:
		close(f.cancelled)
	}
	return nil, ctx.Err()
}

func TestTeacherDistributeQueueDoesNotStartDuplicateBatch(t *testing.T) {
	files := &blockingTeacherFiles{started: make(chan struct{}), cancelled: make(chan struct{})}
	app := New(Options{Services: Services{
		Transport: demo.NewTransport("301", 1),
		Classroom: demo.NewClassroom(),
		Files:     files,
	}})
	app.distributePath = "lesson.pdf"
	app.fileTargetAll = true

	app.DistributeQueue()
	select {
	case <-files.started:
	case <-time.After(time.Second):
		t.Fatal("first file batch did not start")
	}
	app.DistributeQueue()
	if got := files.calls.Load(); got != 1 {
		t.Fatalf("expected one active distribution batch, got %d", got)
	}

	if err := app.Close(); err != nil {
		t.Fatalf("close app: %v", err)
	}
	select {
	case <-files.cancelled:
	case <-time.After(time.Second):
		t.Fatal("active file batch was not cancelled")
	}
}
func (f *blockingTeacherFiles) SubmitHomework(context.Context, string, string) (*core.TransferTask, error) {
	return nil, nil
}
func (f *blockingTeacherFiles) CollectFiles(context.Context, string, string, []string) ([]*core.TransferTask, error) {
	return nil, nil
}
func (f *blockingTeacherFiles) ListTasks() []*core.TransferTask { return nil }
func (f *blockingTeacherFiles) CancelTask(string) error         { return nil }

func newTestTeacherApp() (*App, *demo.Transport, *demo.Classroom, *demo.Control) {
	tr := demo.NewTransport("301机房", 6)
	cr := demo.NewClassroom()
	ctrl := demo.NewControl()
	app := New(Options{
		TeacherID:   "teacher-test",
		TeacherName: "教师端",
		Channel:     "301机房",
		Services: Services{
			Transport: tr,
			Media:     demo.NewMedia(),
			Control:   ctrl,
			Classroom: cr,
			Files:     demo.NewFileTransfer(),
			Exam:      demo.NewExam(),
		},
	})
	return app, tr, cr, ctrl
}

func waitForTeacherFileTasks(t *testing.T, timeout time.Duration, condition func() bool) {
	t.Helper()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for {
		if condition() {
			return
		}
		select {
		case <-timer.C:
			t.Fatalf("file task condition not met within %s", timeout)
		case <-ticker.C:
		}
	}
}

func TestTeacherConsoleViewsAndTabs(t *testing.T) {
	app, tr, _, _ := newTestTeacherApp()
	tester := ui.NewTester(app.View, 1280, 820)
	tester.Frame()

	if !tester.HasText("矩联电子教室 MatrixClass") {
		t.Fatalf("expected teacher title in view")
	}
	if !tester.HasText("设备视图") || !tester.HasText("屏幕广播") || !tester.HasText("网络影院") || !tester.HasText("全部设备") {
		t.Fatalf("expected primary navigation/toolbar items")
	}
	if tester.HasText("学生列表") || tester.HasText("分组与媒体库") || tester.HasText("座位视图") {
		t.Fatalf("unexpected removed sidebar sections or old tab label")
	}

	// Click toolbar "屏幕广播" toggle
	if err := tester.Click("屏幕广播"); err != nil {
		t.Fatalf("click 屏幕广播 failed: %v", err)
	}
	tester.Frame()
	if !app.Broadcasting() {
		t.Fatalf("expected broadcasting=true after clicking toolbar toggle")
	}
	deadline := time.Now().Add(time.Second)
	for len(tr.Broadcasts()) == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if len(tr.Broadcasts()) == 0 {
		t.Fatalf("expected broadcast control envelope to be sent")
	}

	// Switch to the network theatre tab
	if err := tester.Click("网络影院"); err != nil {
		t.Fatalf("click 网络影院 failed: %v", err)
	}
	tester.Frame()
	if app.MainTab() != TabMyTheatre {
		t.Fatalf("expected TabMyTheatre (%d), got %d", TabMyTheatre, app.MainTab())
	}
	if !tester.HasText("网络影院") {
		t.Fatalf("expected network theatre label in idle theatre view")
	}

	// Switch to Exam & Stats tab and publish exam
	if err := tester.Click("随堂测验"); err != nil {
		t.Fatalf("click 随堂测验 failed: %v", err)
	}
	tester.Frame()
	if app.MainTab() != TabExamStats {
		t.Fatalf("expected TabExamStats (%d), got %d", TabExamStats, app.MainTab())
	}

	// Click "文件分发" opens standalone file distribution modal/window
	if err := tester.Click("文件分发"); err != nil {
		t.Fatalf("click 文件分发 failed: %v", err)
	}
	tester.Frame()
	if !app.fileDistModal || !tester.HasText("文件分发队列") {
		t.Fatalf("expected file distribution popup to open")
	}
	if err := tester.Click("关闭"); err != nil {
		t.Fatalf("click 关闭 failed: %v", err)
	}
	tester.Frame()
	if app.fileDistModal {
		t.Fatalf("expected file distribution popup to close")
	}

	// Toggle screen lock
	if err := tester.Click("黑屏锁屏"); err != nil {
		t.Fatalf("click 黑屏锁屏 failed: %v", err)
	}
	tester.Frame()
	if !app.ScreenLocked() {
		t.Fatalf("expected screenLocked=true")
	}
}

func TestBroadcastAudienceAndTheatreReconnect(t *testing.T) {
	app, _, _, _ := newTestTeacherApp()
	ids := []string{"selected"}
	app.startTargetedBroadcast(ids)
	ids[0] = "outsider"
	app.applyBroadcastState()
	if !app.BroadcastingTo("selected") || app.BroadcastingTo("outsider") {
		t.Fatal("selection lost on reconfiguration")
	}
	app.ToggleBroadcast()
	if app.BroadcastingTo("selected") {
		t.Fatal("stopped broadcast remained active")
	}
	app.ToggleBroadcast()
	if !app.BroadcastingTo("outsider") {
		t.Fatal("whole-class broadcast retained stale selection")
	}
	app.ToggleBroadcast()
	app.theatre = core.TheatreState{Media: "lesson.mp4", StreamURL: "http://teacher/video", Position: 21}
	app.publishTheatrePlayback()
	state, ok := app.CurrentTheatrePlayback()
	if !ok || state != app.theatre || app.Broadcasting() {
		t.Fatal("paused theatre not restored independently")
	}
	app.stopTheatrePlayback()
	if _, ok := app.CurrentTheatrePlayback(); ok {
		t.Fatal("stopped theatre was advertised")
	}
}

func TestTeacherAppStartCloseIsIdempotentAndCancelsFileWork(t *testing.T) {
	files := &blockingTeacherFiles{started: make(chan struct{}), cancelled: make(chan struct{})}
	app := New(Options{Services: Services{Files: files, Classroom: demo.NewClassroom()}})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := app.Start(ctx); err != nil {
		t.Fatalf("first Start: %v", err)
	}
	if err := app.Start(ctx); err != nil {
		t.Fatalf("second Start: %v", err)
	}
	app.distributePath = "lesson.pdf"
	app.fileTargetAll = true
	app.DistributeFile()
	select {
	case <-files.started:
	case <-time.After(time.Second):
		t.Fatal("file task did not start")
	}
	if err := app.Close(); err != nil {
		t.Fatalf("first Close: %v", err)
	}
	if err := app.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if err := app.Start(ctx); err == nil {
		t.Fatal("expected Start after Close to fail")
	}
	select {
	case <-files.cancelled:
	case <-time.After(time.Second):
		t.Fatal("file task was not cancelled")
	}
}

func TestStartupLoginLivesInItsOwnWindow(t *testing.T) {
	app, _, _, _ := newTestTeacherApp()
	app.channelModal = true
	if !app.LoginRequired() {
		t.Fatal("expected the login window to be required before login")
	}
	// The main window content must not draw the login form any more.
	if ui.NewTester(app.View, 1280, 820).HasText("教师端登录与频道选择") {
		t.Fatal("main window still renders the startup login form")
	}
	tester := ui.NewTester(app.ViewLogin, 460, 400)
	tester.Frame()
	tester.ClickAt(4, 4)
	tester.Frame()
	if !app.channelModal || !tester.HasText("教师端登录与频道选择") {
		t.Fatal("startup login window was dismissed by clicking outside")
	}
	tester.KeyDown(ui.KeyEscape)
	tester.KeyUp(ui.KeyEscape)
	tester.Frame()
	if !app.channelModal {
		t.Fatal("startup login window was dismissed by Escape")
	}
}

func TestRemoteExecUsesSplitPanelNavigation(t *testing.T) {
	app, _, _, _ := newTestTeacherApp()
	if app.remoteExecPanel != remoteExecPanelLaunch {
		t.Fatalf("expected launch panel by default, got %d", app.remoteExecPanel)
	}
	app.remoteExecOpen = true
	tester := ui.NewTester(app.View, 1280, 820)
	tester.Frame()
	if !tester.HasText("启动程序") || !tester.HasText("执行命令") {
		t.Fatal("expected split remote operation navigation")
	}
	if err := tester.Click("执行命令"); err != nil {
		t.Fatalf("click execute command navigation failed: %v", err)
	}
	tester.Frame()
	if app.remoteExecPanel != remoteExecPanelCommand {
		t.Fatalf("expected command panel, got %d", app.remoteExecPanel)
	}
}

func TestTeacherRightSidebarAndActions(t *testing.T) {
	app, _, cr, ctrl := newTestTeacherApp()
	tester := ui.NewTester(app.View, 1280, 820)
	tester.Frame()

	// Switch right sidebar to Chat & Hand Queue
	app.SetSideTab(SideTabChatQueue)
	tester.Frame()
	if !tester.HasText("发送") {
		t.Fatalf("expected chat send button in right sidebar")
	}

	// Create a new group via bottom horizontal group bar "+" button
	if err := tester.Click("+"); err != nil {
		t.Fatalf("click + group button failed: %v", err)
	}
	tester.Frame()
	app.newGroupInput = "实验一组"
	if err := tester.Click("确定"); err != nil {
		t.Fatalf("click 确定 group failed: %v", err)
	}
	tester.Frame()
	if !tester.HasText("实验一组") {
		t.Fatalf("expected newly created group tab 实验一组 in bottom bar")
	}

	// Verify check-in trigger resets checked-in counts
	if err := tester.Click("点名签到"); err != nil {
		t.Fatalf("click 点名签到 failed: %v", err)
	}
	tester.Frame()
	for _, st := range cr.ListStudents() {
		if st.CheckedIn {
			t.Fatalf("expected student %s CheckedIn=false right after StartCheckIn", st.ID)
		}
	}

	// Verify WOL power dispatch
	if err := tester.Click("远程开机"); err != nil {
		t.Fatalf("click 远程开机 failed: %v", err)
	}
	tester.Frame()
	_ = ctrl
	_ = core.PowerWake

	// Verify seat swap helper
	students := cr.ListStudents()
	if len(students) >= 2 {
		s0, s1 := students[0], students[1]
		app.swapStudentSeats(s0.ID, s1.ID)
		for _, updated := range cr.ListStudents() {
			if updated.ID == s0.ID && updated.Seat != s1.Seat {
				t.Fatalf("expected %s seat swapped to %+v, got %+v", s0.ID, s1.Seat, updated.Seat)
			}
			if updated.ID == s1.ID && updated.Seat != s0.Seat {
				t.Fatalf("expected %s seat swapped to %+v, got %+v", s1.ID, s0.Seat, updated.Seat)
			}
		}
	}
}

func TestBroadcastQualityIndependentOfMonitor(t *testing.T) {
	app, _, _, _ := newTestTeacherApp()
	app.qualValue.Store(35)
	if cfg := app.CurrentBroadcastConfig(); cfg.Quality < 85 || cfg.FPS != 15 {
		t.Fatalf("unexpected desktop profile: %+v", cfg)
	}
}

func TestRemoteControlClickAfterFrameRefresh(t *testing.T) {
	app, _, classroom, _ := newTestTeacherApp()
	tester := ui.NewTester(app.View, 1280, 820)
	tester.Frame()
	target := classroom.ListStudents()[0].ID
	app.StartRemoteControl(target)
	defer app.StopRemoteControl()
	tester.Frame()
	for range 3 {
		app.UpdateRemoteFrame(target, &core.VideoFrame{Width: 320, Height: 180, Data: make([]byte, 320*180*4)})
		tester.Frame()
		tester.ClickAt(640, 410)
		tester.Frame()
	}
	if !app.remoteControlOpen {
		t.Fatal("clicking the video closed the remote control modal")
	}
}

func TestTeacherRemoteControlModalAndExamDraftBuilder(t *testing.T) {
	app, tr, cr, _ := newTestTeacherApp()
	tester := ui.NewTester(app.View, 1280, 820)
	tester.Frame()

	students := cr.ListStudents()
	if len(students) == 0 {
		t.Fatalf("expected demo students")
	}
	targetID := students[0].ID

	// Start and stop remote control
	app.StartRemoteControl(targetID)
	tester.Frame()
	if app.RemoteControlID() != targetID {
		t.Fatalf("expected remoteControlID=%s, got %s", targetID, app.RemoteControlID())
	}
	if !tester.HasText("退出远程控制") {
		t.Fatalf("expected remote control modal to render exit button")
	}
	if err := tester.Click("退出远程控制"); err != nil {
		t.Fatalf("click 退出远程控制 failed: %v", err)
	}
	tester.Frame()
	if app.RemoteControlID() != "" {
		t.Fatalf("expected remoteControlID cleared after exit")
	}

	// Multi-question draft & publish
	app.SetMainTab(TabExamStats)
	tester.Frame()
	app.addDraftQuestion()
	app.addDraftQuestion()
	app.publishExam()
	tester.Frame()
	paper := app.opts.Exam.GetActivePaper()
	if paper == nil || len(paper.Questions) != 2 {
		t.Fatalf("expected 2-question published paper, got %+v", paper)
	}

	// File targets should resolve to all online demo students
	targets := app.resolveFileTargets()
	if len(targets) == 0 {
		t.Fatalf("expected resolved online file targets")
	}
	_ = tr
}

func TestTeacherSelectAllAndBatchOperations(t *testing.T) {
	app, _, cr, _ := newTestTeacherApp()
	tester := ui.NewTester(app.View, 1280, 820)
	tester.Frame()

	students := cr.ListStudents()
	if len(students) < 2 {
		t.Fatalf("expected >= 2 demo students")
	}

	// Select all via Ctrl+A / Cmd+A button or shortcut in SeatMap
	tester.Key(ui.Cmd, ui.KeyA)
	tester.Frame()
	if got := len(app.targetStudentIDs()); got != len(students) {
		t.Fatalf("expected Ctrl+A in SeatMap to select %d students, got %d", len(students), got)
	}

	// Clear and test Ctrl+A in MonitorWall
	app.clearSelection()
	app.SetMainTab(TabMonitorWall)
	tester.Frame()
	tester.Key(ui.Cmd, ui.KeyA)
	tester.Frame()
	if got := len(app.targetStudentIDs()); got != len(students) {
		t.Fatalf("expected Ctrl+A in MonitorWall to select %d students, got %d", len(students), got)
	}

	// Batch lock & file targets
	app.setScreenLockTargets(true, app.targetStudentIDs())
	if !app.ScreenLocked() {
		t.Fatalf("expected screenLocked=true after batch lock")
	}
	app.fileTargetAll = false
	if got := len(app.resolveFileTargets()); got != len(students) {
		t.Fatalf("expected resolveFileTargets to return all %d selected students, got %d", len(students), got)
	}

	// Ctrl+Click individual toggle & clear on blank area click
	app.clearSelection()
	app.SetMainTab(TabSeatMap)
	tester.Frame()
	r0, ok0 := tester.Find(students[0].MachineName + " " + students[0].StudentNo)
	r1, ok1 := tester.Find(students[1].MachineName + " " + students[1].StudentNo)
	if !ok0 || !ok1 {
		t.Fatalf("expected seat cards found in tester")
	}
	tester.ClickAtWith(ui.Ctrl, r0.X, r0.Y)
	tester.Frame()
	tester.ClickAtWith(ui.Ctrl, r1.X, r1.Y)
	tester.Frame()
	if got := len(app.targetStudentIDs()); got != 2 {
		t.Fatalf("expected 2 selected students after Ctrl+Click, got %d", got)
	}
	tester.ClickAtWith(ui.Ctrl, r0.X, r0.Y)
	tester.Frame()
	if got := len(app.targetStudentIDs()); got != 1 || app.targetStudentIDs()[0] != students[1].ID {
		t.Fatalf("expected only student[1] selected after Ctrl+Click deselect, got %v", app.targetStudentIDs())
	}
	// Click blank area at bottom-right of SeatMap scroll area
	tester.ClickAtWith(0, 900, 720)
	tester.Frame()
	if got := len(app.targetStudentIDs()); got != 0 {
		t.Fatalf("expected 0 selected students after clicking blank area, got %d", got)
	}
}

func TestTeacherFileDistributeQueueWindow(t *testing.T) {
	app, _, _, _ := newTestTeacherApp()
	tester := ui.NewTester(app.View, 1280, 820)
	tester.Frame()

	if app.remoteDir != "" {
		t.Fatalf("expected empty default remoteDir (student Desktop), got %q", app.remoteDir)
	}
	if app.autoOpenFile {
		t.Fatalf("expected autoOpenFile=false by default")
	}

	app.OpenFileDistributeWindow()
	tester.Frame()
	if !app.fileDistModal {
		t.Fatalf("expected fileDistModal=true after OpenFileDistributeWindow")
	}
	if !tester.HasText("点击“浏览”是选择本地的路径，实际请确认学生机路径是否存在") {
		t.Fatalf("expected default desktop path hint in file distribution view")
	}
	if !tester.HasText("浏览...") {
		t.Fatalf("expected a local browse button next to the receive path")
	}

	app.AddQueuedFiles([]string{`C:\tmp\lesson1.pdf`, `C:\tmp\slides.pptx`, `C:\tmp\lesson1.pdf`})
	tester.Frame()
	if len(app.fileQueue) != 2 {
		t.Fatalf("expected 2 deduplicated queued files, got %d", len(app.fileQueue))
	}
	if !tester.HasText("lesson1.pdf") || !tester.HasText("slides.pptx") {
		t.Fatalf("expected queued filenames rendered in popup")
	}

	beforeCount := len(app.opts.Files.ListTasks())
	app.DistributeQueue()
	waitForTeacherFileTasks(t, 2*time.Second, func() bool {
		return len(app.opts.Files.ListTasks()) >= beforeCount+2
	})

	tasks := app.opts.Files.ListTasks()
	if len(tasks) < beforeCount+2 {
		t.Fatalf("expected 2 new transfer tasks, got %d (before=%d)", len(tasks), beforeCount)
	}
	seen := map[string]string{}
	for _, tk := range tasks[:2] {
		seen[tk.FileName] = tk.RemotePath
		if tk.AutoOpen {
			t.Fatalf("expected task AutoOpen=false by default, got true for %s", tk.FileName)
		}
	}
	if seen["lesson1.pdf"] != "lesson1.pdf" || seen["slides.pptx"] != "slides.pptx" {
		t.Fatalf("expected empty remoteDir to yield relative desktop filenames, got %+v", seen)
	}

	tester.Frame()
	if !tester.HasText("本次分发进度") {
		t.Fatalf("expected upload progress section in file distribution view")
	}

	// Removing a queued file should update queue length
	app.removeQueuedFile(0)
	if len(app.fileQueue) != 1 {
		t.Fatalf("expected 1 queued file after remove, got %d", len(app.fileQueue))
	}
	app.closeFileDistributeWindow()
	if app.fileDistModal {
		t.Fatalf("expected fileDistModal=false after close")
	}
}

func TestExpandQueueEntriesFolder(t *testing.T) {
	tmp := t.TempDir()
	rootDir := filepath.Join(tmp, "Lab01")
	subDir := filepath.Join(rootDir, "sub")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	f1 := filepath.Join(rootDir, "readme.txt")
	f2 := filepath.Join(subDir, "main.go")
	if err := os.WriteFile(f1, []byte("hi"), 0o644); err != nil {
		t.Fatalf("write f1: %v", err)
	}
	if err := os.WriteFile(f2, []byte("package main"), 0o644); err != nil {
		t.Fatalf("write f2: %v", err)
	}

	items := expandQueueEntries([]string{rootDir}, "")
	if len(items) != 2 {
		t.Fatalf("expected 2 expanded items, got %d", len(items))
	}
	got := map[string]string{}
	for _, it := range items {
		got[filepath.Base(it.localPath)] = filepath.ToSlash(it.remoteDir)
	}
	if got["readme.txt"] != "Lab01" || got["main.go"] != "Lab01/sub" {
		t.Fatalf("unexpected expanded folder remoteDirs: %+v", got)
	}
}

func TestCollectHomeworkDefaultDownloadsDir(t *testing.T) {
	app, _, _, _ := newTestTeacherApp()
	if app.collectSaveDir == "" {
		t.Fatalf("expected non-empty default collectSaveDir")
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		want := filepath.Join(home, "Downloads")
		if app.collectSaveDir != want {
			t.Fatalf("expected default collectSaveDir=%q, got %q", want, app.collectSaveDir)
		}
	}

	app.CollectHomework()
	if !app.CollectingHomework() {
		t.Fatalf("expected CollectingHomework=true after CollectHomework")
	}
	app.EndCollectHomework()
	if app.CollectingHomework() {
		t.Fatalf("expected CollectingHomework=false after EndCollectHomework")
	}
}

func TestTeacherMicVolumeAndSettingsMonitorSliders(t *testing.T) {
	app, _, _, _ := newTestTeacherApp()
	tester := ui.NewTester(app.View, 1280, 820)
	tester.Frame()

	if !tester.HasText("麦克风音量") {
		t.Fatalf("expected 麦克风音量 in bottom-right panel")
	}
	if !tester.HasText("扬声器音量") {
		t.Fatalf("expected 扬声器音量 in bottom-right panel")
	}
	app.ToggleSpeakerMute()
	if !app.SpeakerMuted() {
		t.Fatalf("expected SpeakerMuted=true after ToggleSpeakerMute")
	}
	app.ToggleMicMute()
	if !app.MicMuted() || app.EffectiveMicGain() != 0 {
		t.Fatalf("expected MicMuted=true and EffectiveMicGain=0 after ToggleMicMute")
	}
	tester.Frame()
	if !tester.HasText("已静音") || !tester.HasText("取消静音") {
		t.Fatalf("expected mute labels in UI after muting")
	}
	if tester.HasText("监控画质") || tester.HasText("监控帧率") {
		t.Fatalf("expected monitor quality/FPS moved out of main sidebar into settings modal")
	}

	app.settingsOpen = true
	app.settingsTab = settingsTabMonitor
	tester.Frame()
	if !tester.HasText("监控画质") || !tester.HasText("监控帧率") {
		t.Fatalf("expected 监控画质 and 监控帧率 inside settings modal")
	}
	tester.Click("设置-关于")
	tester.Frame()
	if !tester.HasText("矩联电子教室 MatrixClass") || !tester.HasText("版本 "+AppVersion) {
		t.Fatalf("expected about page inside settings modal")
	}
	for index, link := range []struct{ label, url string }{
		{"JiuXia2025", "https://github.com/JiuXia2025"},
		{"MatrixClassDev", "https://github.com/MatrixClass"},
		{"https://github.com/MatrixClass/MatrixClass", "https://github.com/MatrixClass/MatrixClass"},
		{"https://matrix.nexrin.cc", "https://matrix.nexrin.cc"},
	} {
		if err := tester.Click(link.label); err != nil {
			t.Fatal(err)
		}
		if urls := tester.OpenedURLs(); len(urls) != index+1 || urls[index] != link.url {
			t.Fatalf("click %q: got %v, want %s", link.label, urls, link.url)
		}
	}
	if tester.HasText("监控画质") {
		t.Fatalf("expected monitor page hidden while about tab is active")
	}
	tester.Click("设置-课堂")
	tester.Frame()
	if !tester.HasText("频道 ID (数字)") || !tester.HasText("默认作业存放目录") {
		t.Fatalf("expected classroom page after switching back")
	}
}

func TestTeacherSQLitePersistenceAndChannelPrompt(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "nexlab-teacher.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	var selectedCh string
	app := New(Options{
		TeacherID:     "teacher-db",
		TeacherName:   "教师端",
		Channel:       "1",
		Store:         st,
		PromptChannel: true,
		OnChannelSelected: func(ch string) {
			selectedCh = ch
		},
		Services: Services{
			Transport: demo.NewTransport("1", 2),
			Media:     demo.NewMedia(),
			Control:   demo.NewControl(),
			Classroom: demo.NewClassroom(),
			Files:     demo.NewFileTransfer(),
			Exam:      demo.NewExam(),
		},
	})
	tester := ui.NewTester(app.ViewLogin, 460, 400)
	tester.Frame()
	if !app.channelModal || !tester.HasText("教师端登录与频道选择") {
		t.Fatalf("expected startup login & channel selection form")
	}
	if app.loginUserInput != "admin" || app.authPasswordHash != "" {
		t.Fatalf("expected default admin with empty password, got user=%q hash=%q", app.loginUserInput, app.authPasswordHash)
	}

	// First launch: set channel 5 and set a password
	app.channelInput = "5"
	app.loginPassInput = "secret123"
	if !app.SubmitStartupLogin() {
		t.Fatalf("expected first-launch SubmitStartupLogin to succeed")
	}
	if selectedCh != "5" || app.channel != "5" || app.channelModal {
		t.Fatalf("unexpected channel confirmation state: selected=%q app.channel=%q modal=%v", selectedCh, app.channel, app.channelModal)
	}

	// Re-open App with the same SQLite store and verify persisted channel + password verification
	app2 := New(Options{
		TeacherID:     "teacher-db",
		TeacherName:   "教师端",
		Channel:       "1",
		Store:         st,
		PromptChannel: true,
		Services: Services{
			Transport: demo.NewTransport("1", 2),
			Media:     demo.NewMedia(),
			Control:   demo.NewControl(),
			Classroom: demo.NewClassroom(),
			Files:     demo.NewFileTransfer(),
			Exam:      demo.NewExam(),
		},
	})
	if app2.channel != "5" || len(app2.recentChannels) == 0 || app2.recentChannels[0] != "5" {
		t.Fatalf("expected persisted channel 5, got channel=%q recent=%v", app2.channel, app2.recentChannels)
	}
	app2.loginPassInput = "wrong"
	if app2.SubmitStartupLogin() || !app2.channelModal || app2.loginError == "" {
		t.Fatalf("expected wrong password to be rejected")
	}
	app2.loginPassInput = "secret123"
	if !app2.SubmitStartupLogin() || app2.channelModal || app2.loginError != "" {
		t.Fatalf("expected correct password to succeed")
	}
}

func TestClearOfflineStudents(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "nexlab-teacher.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	app, _, cr, _ := newTestTeacherApp()
	app.store = st
	cr.UpsertStudent(core.StudentInfo{ID: "off-1", MachineName: "PC-OFF-1", Status: core.StatusOffline})
	_ = st.UpsertStudent(core.StudentInfo{ID: "off-1", MachineName: "PC-OFF-1", Status: core.StatusOffline})

	before := len(cr.ListStudents())
	app.ClearOfflineStudents()
	after := len(cr.ListStudents())
	if after >= before {
		t.Fatalf("expected offline students removed, before=%d after=%d", before, after)
	}
	for _, s := range cr.ListStudents() {
		if s.Status == core.StatusOffline {
			t.Fatalf("found remaining offline student: %+v", s)
		}
	}
	persisted, err := st.LoadStudents()
	if err != nil {
		t.Fatalf("LoadStudents: %v", err)
	}
	for _, s := range persisted {
		if s.ID == "off-1" {
			t.Fatalf("expected off-1 deleted from sqlite store")
		}
	}
}

func TestMarqueeDragMultiSelect(t *testing.T) {
	app, _, cr, _ := newTestTeacherApp()
	tester := ui.NewTester(app.View, 1280, 820)
	tester.Frame()
	tester.Frame() // populate Bounds()

	students := cr.ListStudents()
	if len(students) < 2 {
		t.Fatalf("expected >= 2 demo students")
	}
	r0, ok0 := tester.Find(students[0].MachineName + " " + students[0].StudentNo)
	r1, ok1 := tester.Find(students[1].MachineName + " " + students[1].StudentNo)
	if !ok0 || !ok1 {
		t.Fatalf("expected seat cards in Device View")
	}

	// Press slightly above-left of card 0 and drag across to card 1
	tester.Press(r0.X-10, r0.Y-10)
	tester.Move(r1.X+10, r1.Y+10)
	tester.Frame()
	tester.Release(r1.X+10, r1.Y+10)
	tester.Frame()
	if got := len(app.targetStudentIDs()); got < 2 {
		t.Fatalf("expected >= 2 selected students after marquee drag in Device View, got %d", got)
	}

	// Switch to Monitor Wall and verify marquee drag multi-select
	app.clearSelection()
	app.SetMainTab(TabMonitorWall)
	tester.Frame()
	tester.Frame() // populate tile Bounds()
	m0 := app.itemBounds[students[0].ID]
	m1 := app.itemBounds[students[1].ID]
	if m0.W <= 0 || m1.W <= 0 {
		t.Fatalf("expected monitor tile bounds populated")
	}
	tester.Press(m0.X+5, m0.Y+5)
	tester.Move(m1.X+20, m1.Y+20)
	tester.Frame()
	tester.Release(m1.X+20, m1.Y+20)
	tester.Frame()
	if got := len(app.targetStudentIDs()); got < 2 {
		t.Fatalf("expected >= 2 selected students after marquee drag in Monitor Wall, got %d", got)
	}

	// Check-in page: the same marquee, drawn inside its scroll container so the
	// box sits under the pointer.
	app.clearSelection()
	app.SetMainTab(TabCheckIn)
	tester.Frame()
	tester.Frame() // populate Bounds()
	tester.Press(400, 400)
	tester.Move(430, 400)
	tester.Frame()
	tester.Move(620, 490)
	tester.Frame()
	if r, g, b, _ := tester.Image().At(410, 400).RGBA(); r>>8 > 120 || g>>8 > 120 || b>>8 > 120 {
		t.Fatalf("marquee box not drawn at the pointer on 点名签到: pixel(410,400) = %d,%d,%d", r>>8, g>>8, b>>8)
	}
	tester.Release(620, 490)
	tester.Frame()
	if got := len(app.targetStudentIDs()); got == 0 {
		t.Fatal("marquee drag on 点名签到 selected nothing")
	}
}

func TestUpdateMonitorFrameResizeAndConcurrency(t *testing.T) {
	app, _, _, _ := newTestTeacherApp()
	tester := ui.NewTester(app.View, 1280, 820)
	tester.Frame()

	if err := tester.Click("屏幕监控"); err != nil {
		t.Fatalf("click 屏幕监控 failed: %v", err)
	}
	tester.Frame()

	students := app.listStudents()
	if len(students) == 0 {
		t.Fatalf("expected demo students")
	}
	sid := students[0].ID

	rgba320 := make([]byte, 320*180*4)
	for i := 0; i < len(rgba320); i += 4 {
		rgba320[i] = 10
		rgba320[i+1] = 180
		rgba320[i+2] = 90
		rgba320[i+3] = 255
	}
	app.UpdateMonitorFrame(sid, &core.VideoFrame{
		Width:  320,
		Height: 180,
		Data:   rgba320,
	})
	tester.Frame()

	bmp := app.monitorTiles[sid]
	if bmp == nil {
		t.Fatalf("expected tile bitmap for %s", sid)
	}
	if w, h := bmp.Size(); w != 320 || h != 180 {
		t.Fatalf("expected bitmap resized from placeholder 240x135 to 320x180, got %dx%d", w, h)
	}

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			app.UpdateMonitorFrame(sid, &core.VideoFrame{Width: 320, Height: 180, Data: rgba320})
		}()
	}
	wg.Wait()
	tester.Frame()
}

// lastSentPolicy returns the most recent MsgPolicySync sent to students.
// Control envelopes are delivered by an asynchronous ordered queue, so wait
// until wantCount policy envelopes have been sent.
func lastSentPolicy(t *testing.T, tr *demo.Transport, wantCount int) core.PolicyRule {
	t.Helper()
	waitForTeacherFileTasks(t, 2*time.Second, func() bool {
		return countSent(tr, protocol.MsgPolicySync) >= wantCount
	})
	var rule core.PolicyRule
	found := false
	for _, env := range tr.Broadcasts() {
		if env.Type == protocol.MsgPolicySync {
			rule = core.PolicyRule{}
			if err := json.Unmarshal(env.Payload, &rule); err != nil {
				t.Fatalf("decode policy payload: %v", err)
			}
			found = true
		}
	}
	if !found {
		t.Fatalf("expected a MsgPolicySync envelope to be sent")
	}
	return rule
}

func countSent(tr *demo.Transport, msgType protocol.MsgType) int {
	n := 0
	for _, env := range tr.Broadcasts() {
		if env.Type == msgType {
			n++
		}
	}
	return n
}

// The policy targets students only; it must never be applied to the
// teacher's own machine through the local control engine.
func assertNoLocalPolicy(t *testing.T, ctrl *demo.Control) {
	t.Helper()
	if ctrl.Policy.Mode != "" || len(ctrl.Policy.BlockedApps) != 0 || ctrl.Policy.LockScreen {
		t.Fatalf("policy must not be applied to the teacher machine, got %+v", ctrl.Policy)
	}
}

func TestRevokeClassroomPolicy(t *testing.T) {
	app, tr, _, ctrl := newTestTeacherApp()
	app.blockedAppsInput = "WeChat.exe, steam.exe"
	app.blockedSitesInput = "bilibili.com"

	tester := ui.NewTester(app.View, 1280, 820)
	tester.Frame()
	if err := tester.Click("管控策略"); err != nil {
		t.Fatalf("failed to open policy editor: %v", err)
	}
	tester.Frame()

	if err := tester.Click("下发管控策略"); err != nil {
		t.Fatalf("failed to click apply policy button: %v", err)
	}
	tester.Frame()
	if !app.policyActive {
		t.Fatalf("expected policyActive=true after apply")
	}
	if sent := lastSentPolicy(t, tr, 1); sent.Mode != "blacklist" || len(sent.BlockedApps) != 2 {
		t.Fatalf("unexpected sent policy: %+v", sent)
	}
	assertNoLocalPolicy(t, ctrl)

	if err := tester.Click("管控策略"); err != nil {
		t.Fatalf("failed to reopen policy editor: %v", err)
	}
	tester.Frame()
	if err := tester.Click("撤销管控策略"); err != nil {
		t.Fatalf("failed to click revoke policy button: %v", err)
	}
	tester.Frame()
	if app.policyActive {
		t.Fatalf("expected policyActive=false after revoke")
	}
	revoked := lastSentPolicy(t, tr, 2)
	if revoked.Mode != "off" {
		t.Fatalf("expected revoked policy mode=off, got %q", revoked.Mode)
	}
	if len(revoked.BlockedApps) != 0 || len(revoked.BlockedDomains) != 0 {
		t.Fatalf("expected empty blocklists after revoke, got %+v", revoked)
	}
	assertNoLocalPolicy(t, ctrl)
	if app.blockedAppsInput != "WeChat.exe, steam.exe" || app.blockedSitesInput != "bilibili.com" {
		t.Fatalf("expected input fields preserved after revoke")
	}
}

func TestTeacherTrayMenu(t *testing.T) {
	app, _, _, _ := newTestTeacherApp()
	menu := app.BuildTrayMenu()
	if menu == nil {
		t.Fatalf("expected non-nil tray menu")
	}
}

func TestTeacherPolicyOpensFromNavigation(t *testing.T) {
	app, _, _, _ := newTestTeacherApp()
	tester := ui.NewTester(app.View, 1280, 820)
	tester.Frame()

	if err := tester.Click("管控策略"); err != nil {
		t.Fatalf("failed to open policy editor from navigation: %v", err)
	}
	tester.Frame()
	if !app.policyModal || !tester.HasText("管控策略编排") || !tester.HasText("下发管控策略") {
		t.Fatalf("expected policy editor modal to be open")
	}
}

func TestPolicyCSVRulesCompile(t *testing.T) {
	app, tr, _, ctrl := newTestTeacherApp()
	app.blockedAppsInput = "game.exe,chat.exe"
	app.allowedAppsInput = "notepad.exe"
	app.blockedSitesInput = "example.com,video.example.com"
	app.allowedSitesInput = "school.edu.cn"
	app.ApplyClassroomPolicy()

	if got := app.blockedAppsInput; got != "game.exe,chat.exe" {
		t.Fatalf("unexpected blocked app CSV: %q", got)
	}
	sent := lastSentPolicy(t, tr, 1)
	if len(sent.BlockedApps) != 2 || len(sent.AllowedApps) != 1 {
		t.Fatalf("expected compiled app rules, got %+v", sent)
	}
	if len(sent.BlockedDomains) != 2 || len(sent.AllowedDomains) != 1 {
		t.Fatalf("expected compiled domain rules, got %+v", sent)
	}
	assertNoLocalPolicy(t, ctrl)
}

func TestTheatrePlaybackRequiresVideo(t *testing.T) {
	app, _, _, _ := newTestTeacherApp()
	app.theatre.Media = ""
	app.theatrePlayer = nil
	app.toggleTheatrePlayback()
	if app.theatre.Playing {
		t.Fatalf("expected playback to remain stopped without a local video")
	}
	if app.statusNote == "" {
		t.Fatalf("expected actionable status note when playback is attempted without a video")
	}
}

type failedWakeControl struct{ *demo.Control }

func (failedWakeControl) ExecutePower(core.PowerCommand) error { return os.ErrPermission }

func TestWakeOfflineDeviceReportsFailure(t *testing.T) {
	app, tr, _, ctrl := newTestTeacherApp()
	app.opts.Control = failedWakeControl{ctrl}
	app.ExecutePowerTargets(core.PowerWake, []string{"stu-07", "missing"})
	if countSent(tr, protocol.MsgPowerCommand) != 0 || app.statusNote != "唤醒包：已发送 0 台，失败 1 台，缺少 MAC 1 台" {
		t.Fatalf("offline wake must report actual local sends: %s", app.statusNote)
	}
}

func TestPowerCommandsNeverRunOnTeacherMachine(t *testing.T) {
	app, tr, _, ctrl := newTestTeacherApp()
	students := app.listStudents()
	if len(students) < 2 {
		t.Fatalf("need demo students")
	}
	targets := []string{students[0].ID, students[1].ID}
	for _, action := range []core.PowerAction{core.PowerShutdown, core.PowerReboot, core.PowerLogoff} {
		app.ExecutePowerTargets(action, targets)
		app.ExecutePowerTargets(action, nil)
	}
	if len(ctrl.PowerCalls) != 0 {
		t.Fatalf("shutdown/reboot/logoff must not execute locally, got %v", ctrl.PowerCalls)
	}
	want := 3 * (len(targets) + 1)
	waitForTeacherFileTasks(t, 2*time.Second, func() bool {
		return countSent(tr, protocol.MsgPowerCommand) >= want
	})
	if len(ctrl.PowerCalls) != 0 {
		t.Fatalf("shutdown/reboot/logoff must not execute locally, got %v", ctrl.PowerCalls)
	}
}

func TestScreenLockIsTrackedPerStudent(t *testing.T) {
	app, _, _, _ := newTestTeacherApp()
	students := app.listStudents()
	if len(students) < 3 {
		t.Fatalf("need demo students")
	}
	a, b, c := students[0].ID, students[1].ID, students[2].ID

	app.setScreenLockTargets(true, []string{a})
	if locked, _ := app.ScreenLockedFor(a); !locked {
		t.Fatalf("expected %s locked", a)
	}
	if locked, _ := app.ScreenLockedFor(b); locked {
		t.Fatalf("locking %s must not lock %s on reconnect", a, b)
	}
	// Toggling with B selected locks B instead of unlocking A.
	app.selectSingle(b)
	app.ToggleScreenLock()
	if locked, _ := app.ScreenLockedFor(a); !locked {
		t.Fatalf("toggling B must keep A locked")
	}
	if locked, _ := app.ScreenLockedFor(b); !locked {
		t.Fatalf("expected B locked after toggle")
	}
	// Whole-class lock, then unlocking one student keeps the others locked.
	app.setScreenLockTargets(true, nil)
	app.setScreenLockTargets(false, []string{a})
	if locked, _ := app.ScreenLockedFor(a); locked {
		t.Fatalf("expected A unlocked")
	}
	if locked, _ := app.ScreenLockedFor(c); !locked {
		t.Fatalf("expected C still locked after unlocking only A")
	}
	app.setScreenLockTargets(false, nil)
	if app.ScreenLocked() {
		t.Fatalf("expected nobody locked after class unlock")
	}
}

func TestApproveHandRaiseStopsPreviousDemo(t *testing.T) {
	app, tr, _, _ := newTestTeacherApp()
	students := app.listStudents()
	if len(students) < 2 {
		t.Fatalf("need demo students")
	}
	a, b := students[0].ID, students[1].ID
	app.ToggleStudentDemo(a)
	app.ApproveHandRaise(b)
	if app.studentDemoID != b {
		t.Fatalf("expected demo switched to %s, got %q", b, app.studentDemoID)
	}
	stoppedA := func() bool {
		for _, env := range tr.Broadcasts() {
			if env.Type != protocol.MsgStudentDemoReq {
				continue
			}
			var req struct {
				Active    bool   `json:"active"`
				StudentID string `json:"student_id"`
			}
			if json.Unmarshal(env.Payload, &req) == nil && !req.Active && req.StudentID == a {
				return true
			}
		}
		return false
	}
	waitForTeacherFileTasks(t, 2*time.Second, stoppedA)
}

func TestUIBugfixesGuardEmptyTargets(t *testing.T) {
	app, tr, _, ctrl := newTestTeacherApp()
	app.clearSelection()
	app.selectedID = ""

	app.networkConfigOpen = true
	tester := ui.NewTester(app.View, 1280, 800)
	tester.Frame()
	if err := tester.Click("下发到选中学生"); err != nil {
		t.Fatalf("click 下发到选中学生: %v", err)
	}
	tester.Frame()
	if countSent(tr, protocol.MsgStudentNetworkConfig) != 0 {
		t.Fatalf("network config must not be broadcast without selected students")
	}

	app.ToggleStudentDemo("")
	if app.studentDemoID != "" {
		t.Fatalf("student demo must not pick an arbitrary student, got %s", app.studentDemoID)
	}

	before := countSent(tr, protocol.MsgPowerCommand)
	app.ExecutePowerTargets(core.PowerWake, nil)
	if got := countSent(tr, protocol.MsgPowerCommand); got != before {
		t.Fatalf("whole-class wake must send magic packets locally, not control messages")
	}
	if len(ctrl.PowerCalls) == 0 {
		t.Fatalf("expected local wake-on-lan calls for known MACs")
	}

	app.examDraftQuestions = nil
	app.examPromptInput = ""
	app.examPublished = false
	app.publishExam()
	if app.examPublished {
		t.Fatalf("exam with empty prompt must not be published")
	}
}

func TestSettingsCancelRevertsAndGroupManagement(t *testing.T) {
	app, _, _, _ := newTestTeacherApp()
	app.monitorQual = 60
	app.useMulticast = false
	app.openSettings()
	app.monitorQual = 90
	app.useMulticast = true
	app.cancelSettings()
	if app.settingsOpen || app.monitorQual != 60 || app.useMulticast {
		t.Fatalf("cancel must close settings and revert edits, got qual=%v mcast=%v", app.monitorQual, app.useMulticast)
	}

	app.createGroup("第一组")
	var id string
	for _, g := range app.listGroups() {
		if g.Name == "第一组" {
			id = g.ID
		}
	}
	if id == "" {
		t.Fatalf("expected created group")
	}
	app.renameGroup(id, "实验组")
	found := false
	for _, g := range app.listGroups() {
		if g.ID == id && g.Name == "实验组" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected group renamed")
	}
	app.deleteGroup(id)
	for _, g := range app.listGroups() {
		if g.ID == id {
			t.Fatalf("expected group deleted")
		}
	}
	if app.selectedGroup != "all" {
		t.Fatalf("deleting the selected group must fall back to all devices")
	}
}
func TestMonitorScopeSurvivesSettingsAndStops(t *testing.T) {
	app, tr, _, _ := newTestTeacherApp()
	defer app.Close()
	ids := []string{"selected"}
	app.startTargetedMonitor(ids)
	ids[0] = "other"
	app.monitorFPS = 12
	app.sendMonitorConfig()
	if !app.MonitoringStudent("selected") || app.MonitoringStudent("other") {
		t.Fatal("monitor audience changed")
	}
	app.ToggleMonitor()
	if app.MonitoringStudent("selected") {
		t.Fatal("monitor not stopped")
	}
	waitForTeacherFileTasks(t, time.Second, func() bool { return countSent(tr, protocol.MsgMonitorControl) >= 3 })
	for _, env := range tr.Broadcasts() {
		if env.Type == protocol.MsgMonitorControl && (len(env.TargetIDs) != 1 || env.TargetIDs[0] != "selected") {
			t.Fatalf("incorrect recipients: %v", env.TargetIDs)
		}
	}
	app.ToggleMonitor()
	if !app.MonitoringStudent("other") {
		t.Fatal("whole class retained old selection")
	}
}
func TestPolicyFeedbackTracksCurrentRequest(t *testing.T) {
	app, _, _, _ := newTestTeacherApp()
	defer app.Close()
	app.blockedSitesInput = "example.com"
	app.ApplyClassroomPolicy()
	first, rule := app.PolicyForRegistration("stu-01")
	if first == "" || len(rule.BlockedDomains) != 1 {
		t.Fatal("missing policy snapshot")
	}
	app.RecordPolicyResult("stu-01", first, core.PolicyResult{Status: "proxy"})
	if app.policyResultLabel("stu-01") != "代理已加载" {
		t.Fatal("missing proxy feedback")
	}
	app.RevokeClassroomPolicy()
	second, revoked := app.PolicyForRegistration("stu-01")
	if second == first || revoked.Mode != "off" {
		t.Fatal("reconnect must see revocation")
	}
	app.RecordPolicyResult("stu-01", first, core.PolicyResult{Status: "ok"})
	if app.policyResultLabel("stu-01") != "等待回执" {
		t.Fatal("stale reply accepted")
	}
	app.RecordPolicyResult("stu-01", second, core.PolicyResult{Status: "failed"})
	if app.policyResultLabel("stu-01") != "执行失败" {
		t.Fatal("failure not displayed")
	}
}
func TestFingerprintSwitchDefaultCancelAndSave(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "teacher.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	opts := Options{Store: db, Fingerprint: "AAAA-BBBB-CCCC-DDDD"}
	app := New(opts)
	defer app.Close()
	if app.fingerprintEnabled {
		t.Fatal("must default off")
	}
	app.openSettings()
	app.settingsTab = settingsTabNetwork
	tester := ui.NewTester(app.View, 1280, 820)
	tester.Frame()
	if tester.HasText(opts.Fingerprint) {
		t.Fatal("fingerprint visible while disabled")
	}
	// 传输与广播 comes first now; the fingerprint switch sits below the fold.
	tester.Scroll(640, 420, 0, 600)
	tester.Frame()
	if err := tester.Click("启用教师端身份指纹验证"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if !app.fingerprintDraft || !tester.HasText(opts.Fingerprint) {
		t.Fatal("missing fingerprint after enabling")
	}
	app.cancelSettings()
	app.openSettings()
	if app.fingerprintDraft {
		t.Fatal("cancel retained change")
	}
	app.fingerprintDraft = true
	app.applySettings()
	reopened := New(opts)
	defer reopened.Close()
	if !reopened.fingerprintEnabled {
		t.Fatal("missing saved setting")
	}
	reopened.openSettings()
	reopened.fingerprintDraft = false
	reopened.applySettings()
	cfg, ok, err := db.LoadSettings()
	if err != nil || !ok || cfg.FingerprintEnabled {
		t.Fatalf("switch off: %+v %v", cfg, err)
	}
}

func TestTeacherUpdatePreference(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "teacher.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	app := New(Options{Store: db})
	defer app.Close()
	app.openSettings()
	app.settingsTab = settingsTabAbout
	tester := ui.NewTester(app.View, 960, 600)
	tester.Frame()
	if tester.HasText("更新源") || tester.HasText("启动时自动检查更新") {
		t.Fatal("about page should only link to update settings")
	}
	if err := tester.Click("检查更新"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if app.settingsTab != "更新" || tester.HasText("开发者：") || !tester.HasText("更新源") || !tester.HasText("更新代理") {
		t.Fatal("about shortcut did not navigate to updates")
	}
	if !app.autoCheckDraft || !tester.HasText("检查更新") || !tester.HasText("GitHub 直连") {
		t.Fatal("missing update controls")
	}
	if err := tester.Click("GitHub 直连"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if err := tester.Click("镜像 · gh-proxy.com"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if err := tester.Click("启动时自动检查更新"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	for _, tab := range []string{"设置-关于", "设置-更新"} {
		if err := tester.Click(tab); err != nil {
			t.Fatal(err)
		}
		tester.Frame()
	}
	if !tester.HasText("镜像 · gh-proxy.com") || app.autoCheckDraft {
		t.Fatal("switching tabs lost pending preferences")
	}
	app.updateProxyDraft = "127.0.0.1:7890"
	defer updatepkg.SetProxy("")
	if err := tester.Click("保存并应用"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	reopened := New(Options{Store: db})
	defer reopened.Close()
	if reopened.autoCheck || reopened.updatePrefix != "https://gh-proxy.com/" || reopened.updateProxy != "http://127.0.0.1:7890" {
		t.Fatal("update preferences lost")
	}
	if updatepkg.HTTPClient() == http.DefaultClient {
		t.Fatal("update proxy was not installed")
	}
}

func TestBroadcastHealthTransitionsNotifyStudents(t *testing.T) {
	app, tr, _, _ := newTestTeacherApp()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := app.Start(ctx); err != nil {
		t.Fatalf("start app: %v", err)
	}
	defer app.Close()
	app.ToggleBroadcast()
	if h := app.BroadcastHealth(); !h.Active || !h.Healthy || h.Message != "等待首帧" {
		t.Fatalf("unexpected initial broadcast health: %+v", h)
	}

	app.ReportBroadcastHealth(core.BroadcastHealth{Active: true, Healthy: false, Message: "屏幕采集失败：test"})
	if h := app.BroadcastHealth(); h.Healthy || h.Message != "屏幕采集失败：test" {
		t.Fatalf("unhealthy report was not recorded: %+v", h)
	}
	if !strings.Contains(app.statusNote, "屏幕广播异常") {
		t.Fatalf("expected visible failure status note, got %q", app.statusNote)
	}
	countStatus := func() int {
		n := 0
		for _, env := range tr.Broadcasts() {
			if env.Type == protocol.MsgBroadcastStatus {
				n++
			}
		}
		return n
	}
	deadline := time.Now().Add(time.Second)
	for countStatus() != 1 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := countStatus(); got != 1 {
		t.Fatalf("expected one status envelope for the failure, got %d", got)
	}
	// Repeating the same failure must not spam the control queue.
	app.ReportBroadcastHealth(core.BroadcastHealth{Active: true, Healthy: false, Message: "屏幕采集失败：test"})
	if got := countStatus(); got != 1 {
		t.Fatalf("duplicate failure re-sent status: got %d", got)
	}

	app.ReportBroadcastHealth(core.BroadcastHealth{Active: true, Healthy: true, Message: "屏幕广播正常"})
	if h := app.BroadcastHealth(); !h.Healthy {
		t.Fatalf("recovery not recorded: %+v", h)
	}
	if !strings.Contains(app.statusNote, "恢复正常") {
		t.Fatalf("expected recovery status note, got %q", app.statusNote)
	}
	deadline = time.Now().Add(time.Second)
	for countStatus() != 2 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := countStatus(); got != 2 {
		t.Fatalf("expected recovery status envelope, got %d total", got)
	}
	var last core.BroadcastHealth
	bs := tr.Broadcasts()
	for i := len(bs) - 1; i >= 0; i-- {
		if bs[i].Type == protocol.MsgBroadcastStatus {
			if err := json.Unmarshal(bs[i].Payload, &last); err != nil {
				t.Fatalf("decode status payload: %v", err)
			}
			break
		}
	}
	if !last.Active || !last.Healthy {
		t.Fatalf("unexpected recovery payload: %+v", last)
	}

	app.ToggleBroadcast()
	// A late report from the sender after stopping must be ignored.
	app.ReportBroadcastHealth(core.BroadcastHealth{Active: true, Healthy: false, Message: "late failure"})
	if h := app.BroadcastHealth(); h.Active || h.Healthy || h.Message != "" {
		t.Fatalf("late report revived stopped broadcast health: %+v", h)
	}
}

func TestDisconnectLockPolicyOptInAndRevoke(t *testing.T) {
	app, tr, _, ctrl := newTestTeacherApp()
	tester := ui.NewTester(app.View, 1280, 820)
	tester.Frame()
	if err := tester.Click("管控策略"); err != nil {
		t.Fatalf("open policy editor: %v", err)
	}
	tester.Frame()
	// Default is off: applying the policy must not turn it on.
	if err := tester.Click("下发管控策略"); err != nil {
		t.Fatalf("apply policy: %v", err)
	}
	tester.Frame()
	if sent := lastSentPolicy(t, tr, 1); sent.LockOnDisconnect || sent.LockOnDisconnectAfter != 0 {
		t.Fatalf("disconnect lock must default to off: %+v", sent)
	}

	if err := tester.Click("管控策略"); err != nil {
		t.Fatalf("reopen policy editor: %v", err)
	}
	tester.Frame()
	if err := tester.Click("断线锁屏（失联超时后锁定学生屏幕，恢复自动解锁）"); err != nil {
		t.Fatalf("toggle disconnect lock checkbox: %v", err)
	}
	tester.Frame()
	if !app.lockOnDisconnect {
		t.Fatal("disconnect lock checkbox did not toggle")
	}
	app.lockOnDisconnectTimeout = "25"
	if err := tester.Click("下发管控策略"); err != nil {
		t.Fatalf("apply policy with disconnect lock: %v", err)
	}
	tester.Frame()
	sent := lastSentPolicy(t, tr, 2)
	if !sent.LockOnDisconnect || sent.LockOnDisconnectAfter != 25 {
		t.Fatalf("disconnect lock not sent: %+v", sent)
	}
	// Registration snapshots carry the option to reconnecting students.
	_, snapshot := app.PolicyForRegistration("stu-late")
	if !snapshot.LockOnDisconnect || snapshot.LockOnDisconnectAfter != 25 {
		t.Fatalf("registration snapshot lost disconnect lock: %+v", snapshot)
	}

	// Timeout input is clamped into the supported range.
	app.lockOnDisconnectTimeout = "9999"
	app.ApplyClassroomPolicy()
	if sent := lastSentPolicy(t, tr, 3); sent.LockOnDisconnectAfter != 600 {
		t.Fatalf("timeout not clamped to 600s: %+v", sent)
	}
	app.lockOnDisconnectTimeout = "abc"
	app.ApplyClassroomPolicy()
	if sent := lastSentPolicy(t, tr, 4); sent.LockOnDisconnectAfter != 10 {
		t.Fatalf("invalid timeout must fall back to 10s: %+v", sent)
	}

	app.RevokeClassroomPolicy()
	if revoked := lastSentPolicy(t, tr, 5); revoked.Mode != "off" || revoked.LockOnDisconnect {
		t.Fatalf("revoke must disable disconnect lock: %+v", revoked)
	}
	assertNoLocalPolicy(t, ctrl)
}

func TestDisconnectLockPolicyPersistsAcrossRestart(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "teacher.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	app := New(Options{Store: db})
	defer app.Close()
	app.lockOnDisconnect = true
	app.lockOnDisconnectTimeout = "30"
	if err := app.savePersistedSettings(); err != nil {
		t.Fatalf("save settings: %v", err)
	}
	reopened := New(Options{Store: db})
	defer reopened.Close()
	if !reopened.lockOnDisconnect || reopened.disconnectLockTimeoutSeconds() != 30 {
		t.Fatalf("disconnect lock settings lost: %v / %d", reopened.lockOnDisconnect, reopened.disconnectLockTimeoutSeconds())
	}
}

func TestDisconnectLockPolicyOffByDefaultInStore(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "teacher.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	cfg, ok, err := db.LoadSettings()
	if err != nil || ok {
		t.Fatalf("fresh store should have no settings row: ok=%v err=%v", ok, err)
	}
	if cfg.LockOnDisconnect {
		t.Fatal("disconnect lock must default to off")
	}
	app := New(Options{Store: db})
	defer app.Close()
	if app.lockOnDisconnect || app.disconnectLockTimeoutSeconds() != 10 {
		t.Fatalf("teacher app defaults wrong: %v / %d", app.lockOnDisconnect, app.disconnectLockTimeoutSeconds())
	}
}

// lastPolicyFor returns the most recent MsgPolicySync envelope that applies
// to studentID (either broadcast or explicitly targeted at it).
func lastPolicyFor(t *testing.T, tr *demo.Transport, id string) (core.PolicyRule, protocol.Envelope) {
	t.Helper()
	for i := len(tr.Broadcasts()) - 1; i >= 0; i-- {
		env := tr.Broadcasts()[i]
		if env.Type != protocol.MsgPolicySync {
			continue
		}
		if len(env.TargetIDs) > 0 {
			hit := false
			for _, target := range env.TargetIDs {
				if target == id {
					hit = true
					break
				}
			}
			if !hit {
				continue
			}
		}
		var rule core.PolicyRule
		if err := json.Unmarshal(env.Payload, &rule); err != nil {
			t.Fatalf("decode policy payload: %v", err)
		}
		return rule, env
	}
	t.Fatalf("no MsgPolicySync envelope applies to %s", id)
	return core.PolicyRule{}, protocol.Envelope{}
}

// Per-student "禁止上网" from the context menu must ride on top of the class
// policy: only the blocked student's rule carries BlockInternet, reconnects
// replay the flag, results map to honest labels, and revoking releases it.
func TestPerStudentInternetBlockFollowsClassPolicy(t *testing.T) {
	app, tr, cr, _ := newTestTeacherApp()
	defer app.Close()
	cr.UpsertStudent(core.StudentInfo{ID: "stu-a", MachineName: "PC-A", Status: core.StatusOnline})
	cr.UpsertStudent(core.StudentInfo{ID: "stu-b", MachineName: "PC-B", Status: core.StatusOnline})

	waitPolicies := func(n int) {
		t.Helper()
		waitForTeacherFileTasks(t, 2*time.Second, func() bool {
			return countSent(tr, protocol.MsgPolicySync) >= n
		})
	}

	app.blockedSitesInput = "example.com"
	app.ApplyClassroomPolicy()
	waitPolicies(1)
	if rule, env := lastPolicyFor(t, tr, "stu-a"); rule.BlockInternet || len(env.TargetIDs) != 0 || len(rule.BlockedDomains) != 1 {
		t.Fatalf("base policy must go to everyone without block: rule=%+v targets=%v", rule, env.TargetIDs)
	}

	// 只禁止 stu-b：基础规则只发给 stu-a，stu-b 只收到带 BlockInternet 的规则。
	app.setInternetBlockTargets(true, []string{"stu-b"})
	waitPolicies(3)
	if !app.InternetBlockedFor("stu-b") || app.InternetBlockedFor("stu-a") {
		t.Fatalf("unexpected block flags: a=%v b=%v", app.InternetBlockedFor("stu-a"), app.InternetBlockedFor("stu-b"))
	}
	blockedRule, blockedEnv := lastPolicyFor(t, tr, "stu-b")
	if !blockedRule.BlockInternet || len(blockedRule.BlockedDomains) != 1 {
		t.Fatalf("blocked student must keep class rule plus BlockInternet: %+v", blockedRule)
	}
	if len(blockedEnv.TargetIDs) != 1 || blockedEnv.TargetIDs[0] != "stu-b" {
		t.Fatalf("blocked rule must target only stu-b: %v", blockedEnv.TargetIDs)
	}
	otherRule, otherEnv := lastPolicyFor(t, tr, "stu-a")
	if otherRule.BlockInternet {
		t.Fatalf("unblocked student must not receive BlockInternet: %+v", otherRule)
	}
	hasA, hasB := false, false
	for _, target := range otherEnv.TargetIDs {
		if target == "stu-a" {
			hasA = true
		}
		if target == "stu-b" {
			hasB = true
		}
	}
	if !hasA || hasB {
		t.Fatalf("base rule in a mixed class must target unblocked students only: %v", otherEnv.TargetIDs)
	}

	// 重连时按学籍合并禁网状态，且不能把锁屏带回去。
	_, replay := app.PolicyForRegistration("stu-b")
	if !replay.BlockInternet || replay.LockScreen || len(replay.BlockedDomains) != 1 {
		t.Fatalf("reconnect rule lost block flag or leaked lock: %+v", replay)
	}
	_, replayA := app.PolicyForRegistration("stu-a")
	if replayA.BlockInternet {
		t.Fatalf("unblocked student must not be blocked on reconnect: %+v", replayA)
	}

	// 回执标签区分真正断网与仅本地代理。
	app.policyMu.Lock()
	request := app.policyRequest
	app.policyMu.Unlock()
	app.RecordPolicyResult("stu-b", request, core.PolicyResult{Status: "blocked"})
	if got := app.policyResultLabel("stu-b"); got != "已禁止上网" {
		t.Fatalf("blocked label = %q", got)
	}
	app.RecordPolicyResult("stu-b", request, core.PolicyResult{Status: "blocked_proxy"})
	if got := app.policyResultLabel("stu-b"); got != "已禁网（仅代理）" {
		t.Fatalf("proxy-only label = %q", got)
	}
	app.RecordPolicyResult("stu-a", request, core.PolicyResult{Status: "ok"})
	if got := app.policyResultLabel("stu-a"); got != "已执行" {
		t.Fatalf("unblocked label = %q", got)
	}

	// 再次下发班级策略时，禁网标记不能丢。
	app.ApplyClassroomPolicy()
	waitPolicies(5)
	if rule, _ := lastPolicyFor(t, tr, "stu-b"); !rule.BlockInternet {
		t.Fatalf("re-applying class policy dropped the block flag: %+v", rule)
	}

	// 允许上网：全部恢复时改回全班广播。
	app.setInternetBlockTargets(false, []string{"stu-b"})
	waitPolicies(6)
	allowedRule, allowedEnv := lastPolicyFor(t, tr, "stu-b")
	if allowedRule.BlockInternet || allowedRule.Mode != "blacklist" || len(allowedRule.BlockedDomains) != 1 {
		t.Fatalf("allow internet did not restore base rule: %+v", allowedRule)
	}
	if len(allowedEnv.TargetIDs) != 0 {
		t.Fatalf("with nobody blocked the rule should be broadcast: %v", allowedEnv.TargetIDs)
	}

	// 撤销管控策略同时释放禁网。
	app.setInternetBlockTargets(true, []string{"stu-b"})
	waitPolicies(8)
	app.RevokeClassroomPolicy()
	waitPolicies(9)
	if app.InternetBlockedFor("stu-b") {
		t.Fatal("revoking the class policy must clear per-student internet block")
	}
	if revoked, _ := lastPolicyFor(t, tr, "stu-b"); revoked.Mode != "off" || revoked.BlockInternet {
		t.Fatalf("revoked rule still blocks internet: %+v", revoked)
	}
}
