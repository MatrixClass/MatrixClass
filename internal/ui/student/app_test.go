package student

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/video"

	"nexlab/internal/control"
	"nexlab/internal/core"
	"nexlab/internal/protocol"
	"nexlab/internal/transport"
	"nexlab/internal/ui/demo"
	"nexlab/internal/updatepkg"
)

type blockingStudentFiles struct {
	started   chan struct{}
	cancelled chan struct{}
}

func (f *blockingStudentFiles) DistributeFile(context.Context, string, string, []string, bool) (*core.TransferTask, error) {
	return nil, nil
}
func (f *blockingStudentFiles) SubmitHomework(ctx context.Context, _ string, _ string) (*core.TransferTask, error) {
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
func (f *blockingStudentFiles) CollectFiles(context.Context, string, string, []string) ([]*core.TransferTask, error) {
	return nil, nil
}
func (f *blockingStudentFiles) ListTasks() []*core.TransferTask { return nil }
func (f *blockingStudentFiles) CancelTask(string) error         { return nil }

func newTestStudentApp() *App {
	return New(Options{
		StudentID:   "stu-01",
		StudentNo:   "202601",
		MachineName: "LAB-PC01",
		Channel:     "301机房",
		Services: Services{
			Transport: demo.NewTransport("301机房", 1),
			Media:     demo.NewMedia(),
			Control:   demo.NewControl(),
			Classroom: demo.NewClassroom(),
			Files:     demo.NewFileTransfer(),
			Exam:      demo.NewExam(),
		},
	})
}

func TestStudentHomeworkPathStartsEmpty(t *testing.T) {
	app := newTestStudentApp()
	if app.homeworkPath != "" {
		t.Fatalf("expected homework path to start empty, got %q", app.homeworkPath)
	}
}

func TestStudentExitPasswordPersistsOnlyHash(t *testing.T) {
	path := filepath.Join(t.TempDir(), "student-exit-password.sha256")
	app := New(Options{ExitPasswordPath: path})
	if err := app.saveExitPassword("secret-123"); err != nil {
		t.Fatalf("save exit password: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read exit password file: %v", err)
	}
	if strings.Contains(string(data), "secret-123") {
		t.Fatal("exit password must not be stored in plaintext")
	}
	if !strings.Contains(string(data), "pbkdf2-sha256$") {
		t.Fatalf("exit password must be stored as a salted hash, got %q", string(data))
	}
	loaded := New(Options{ExitPasswordPath: path})
	if !loaded.verifyExitPassword("secret-123") {
		t.Fatal("loaded salted password hash did not verify")
	}
	if loaded.verifyExitPassword("wrong") {
		t.Fatal("wrong password must not verify")
	}
}

func TestStudentParameterSettingsRequiresExitPassword(t *testing.T) {
	path := filepath.Join(t.TempDir(), "student-exit-password.sha256")
	app := New(Options{ExitPasswordPath: path})
	if err := app.saveExitPassword("secret-123"); err != nil {
		t.Fatalf("save exit password: %v", err)
	}

	app.OpenParameterSettings()
	if app.passwordMode != "settings-auth" {
		t.Fatalf("parameter settings should start in password auth mode, got %q", app.passwordMode)
	}
	if app.settingsWin != nil {
		t.Fatal("parameter settings window must stay closed before password verification")
	}
	tester := ui.NewTester(app.ExitPasswordView, 420, 250)
	app.exitPasswordInput = "wrong-password"
	tester.Frame()
	if err := tester.Click("验证并继续"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if !tester.HasText("密码错误") || tester.HasText("检查更新") || app.passwordMode != passwordModeSettings {
		t.Fatal("wrong password must keep the update controls locked")
	}
	app.exitPasswordInput = "secret-123"
	if err := tester.Click("验证并继续"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if app.passwordMode == passwordModeSettings || app.ExitAuthorized() {
		t.Fatal("correct settings password must pass without authorizing exit")
	}
}

func TestStudentExitAfterParameterSettingsUsesExitMode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "student-exit-password.sha256")
	app := New(Options{ExitPasswordPath: path})
	if err := app.saveExitPassword("secret-123"); err != nil {
		t.Fatal(err)
	}
	app.OpenParameterSettings()
	if app.passwordMode != passwordModeSettings {
		t.Fatalf("got %q, want settings auth", app.passwordMode)
	}
	app.RequestExit()
	if app.passwordMode != passwordModeExit {
		t.Fatalf("exit request after settings must use exit mode, got %q", app.passwordMode)
	}
	tester := ui.NewTester(app.ExitPasswordView, 420, 260)
	tester.Frame()
	if !tester.HasText("确认退出") || tester.HasText("验证并继续") {
		t.Fatal("exit dialog rendered parameter settings content")
	}
}

func TestStudentTrayMenuIncludesParameterSettings(t *testing.T) {
	app := newTestStudentApp()
	menu := app.BuildTrayMenu()
	if menu == nil {
		t.Fatal("expected non-nil student tray menu")
	}
	found := false
	for _, item := range menu.Items() {
		if item.Label == "参数设置" {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("student tray menu must include parameter settings")
	}
}

func TestStudentManualTeacherIP(t *testing.T) {
	count := 0
	opts := Options{Channel: "7", NetworkConfigPath: filepath.Join(t.TempDir(), "net.json"), OnNetworkConfigComplete: func(transport.NetworkConfig) { count++ }, OnSetupComplete: func(string) { count++ }}
	app := New(opts)
	defer app.Close()
	app.teacherIP = "192.168.11.21"
	app.channelInput = "007"
	tester := ui.NewTester(app.SettingsView, 480, 540)
	tester.Frame()
	if err := tester.Click("保存并重连"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	reopened := New(opts)
	defer reopened.Close()
	if count != 1 || reopened.NetworkConfig().TeacherIP != "192.168.11.21" || app.Channel() != "7" {
		t.Fatalf("callbacks=%d config=%+v channel=%s", count, reopened.NetworkConfig(), app.Channel())
	}
	if err := app.ApplyNetworkConfig(transport.NetworkConfig{TeacherIP: "bad"}); err == nil {
		t.Fatal("invalid teacher address accepted")
	}
}

func TestConnectionNoticeShowsCause(t *testing.T) {
	app := New(Options{Channel: "7"})
	defer app.Close()
	app.SetConnectionState(false, "教师端指纹与已绑定的指纹不匹配")
	tester := ui.NewTester(app.ConnectionNoticeView, 440, 190)
	tester.Frame()
	if !tester.HasText("教师端指纹与已绑定的指纹不匹配") || !tester.HasText("频道 ID: 7") {
		t.Fatal(tester.Texts())
	}
}

func TestStudentChannelPersistsAndRejectsNonNumericValues(t *testing.T) {
	path := filepath.Join(t.TempDir(), "student-channel-id")
	app := New(Options{ChannelPath: path})
	if err := app.saveChannel("42"); err != nil {
		t.Fatalf("save channel: %v", err)
	}
	loaded := New(Options{ChannelPath: path})
	if loaded.Channel() != "42" {
		t.Fatalf("loaded channel = %q, want 42", loaded.Channel())
	}
	if err := app.saveChannel("room-42"); err == nil {
		t.Fatal("expected non-numeric channel to be rejected")
	}
	if err := os.WriteFile(path, []byte("room-42\n"), 0o600); err != nil {
		t.Fatalf("write invalid channel: %v", err)
	}
	invalid := New(Options{ChannelPath: path})
	if invalid.Channel() != "1" || !invalid.InitialSetupRequired() {
		t.Fatalf("invalid persisted channel should require setup, got channel=%q setup=%v", invalid.Channel(), invalid.InitialSetupRequired())
	}
}

func TestStudentExitPasswordResetClearsStoredPassword(t *testing.T) {
	path := filepath.Join(t.TempDir(), "student-exit-password.sha256")
	app := New(Options{ExitPasswordPath: path})
	if err := app.saveExitPassword("secret-123"); err != nil {
		t.Fatalf("save exit password: %v", err)
	}
	app.ResetExitPassword()
	if app.exitPasswordHash != "" {
		t.Fatalf("expected reset to clear hash, got %q", app.exitPasswordHash)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("expected password file to be removed, stat error: %v", err)
	}
}

func TestStudentTeacherSetExitPasswordReplacesStoredPassword(t *testing.T) {
	path := filepath.Join(t.TempDir(), "student-exit-password.sha256")
	app := New(Options{ExitPasswordPath: path})
	if err := app.saveExitPassword("old-pass"); err != nil {
		t.Fatalf("save exit password: %v", err)
	}
	if err := app.SetExitPassword("new-pass"); err != nil {
		t.Fatalf("SetExitPassword: %v", err)
	}
	if app.verifyExitPassword("old-pass") {
		t.Fatal("old password must stop working after the teacher sets a new one")
	}
	if !app.verifyExitPassword("new-pass") {
		t.Fatal("new password must verify")
	}
	if err := app.SetExitPassword("  "); err == nil {
		t.Fatal("expected a blank password to be rejected")
	}
	if reloaded := New(Options{ExitPasswordPath: path}); !reloaded.verifyExitPassword("new-pass") {
		t.Fatal("new password must persist across restarts")
	}
}

func TestStudentAppStartCloseIsIdempotentAndCancelsHomework(t *testing.T) {
	files := &blockingStudentFiles{started: make(chan struct{}), cancelled: make(chan struct{})}
	app := New(Options{StudentID: "stu", Services: Services{Files: files}})
	ctx := context.Background()
	if err := app.Start(ctx); err != nil {
		t.Fatalf("first Start: %v", err)
	}
	if err := app.Start(ctx); err != nil {
		t.Fatalf("second Start: %v", err)
	}
	app.homeworkPath = "homework.txt"
	app.SubmitHomework()
	select {
	case <-files.started:
	case <-time.After(time.Second):
		t.Fatal("homework task did not start")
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
		t.Fatal("homework task was not cancelled")
	}
}

func TestStudentBarCheckInExamAndLockViews(t *testing.T) {
	app := newTestStudentApp()
	app.setBarHovered(true)
	tester := ui.NewTester(app.View, 920, 560)
	tester.Frame()

	if !tester.HasText("举手") || tester.HasText("点名签到") {
		t.Fatalf("expected floating bar without manual 点名签到 button")
	}

	if err := tester.Click("举手"); err != nil {
		t.Fatalf("click 举手 failed: %v", err)
	}
	tester.Frame()
	if !app.HandRaised() {
		t.Fatalf("expected handRaised=true")
	}

	// Check-in flow triggered by teacher MsgCheckInStart -> OpenMode(ModeCheckIn)
	app.OpenMode(ModeCheckIn)
	app.checkInClass = "一班"
	app.checkInName = "一班"
	tester.Frame()
	if err := tester.Click("确认签到"); err != nil {
		t.Fatalf("click 确认签到 failed: %v", err)
	}
	tester.Frame()
	if !app.CheckInSubmitted() {
		t.Fatalf("expected checkInSubmitted=true")
	}
	if err := tester.Click("完成"); err != nil {
		t.Fatalf("expected 完成 button after check-in: %v", err)
	}
	tester.Frame()

	// Exam entry must be hidden on floating bar and only pop up when teacher publishes exam
	if tester.HasText("随堂测验") {
		t.Fatalf("expected 随堂测验 entry hidden from student floating bar")
	}
	app.OpenMode(ModeExam)
	tester.Frame()
	if err := tester.Click("提交答卷"); err != nil {
		t.Fatalf("click 提交答卷 failed: %v", err)
	}
	tester.Frame()
	if app.ExamResult() == nil {
		t.Fatalf("expected exam result after submission")
	}

	// Blackout lock & emergency unlock
	app.SetLocked(true, "课堂测验锁定中")
	tester.Frame()
	if !app.ScreenLocked() || !tester.HasText("黑屏锁屏中") {
		t.Fatalf("expected blackout lock overlay")
	}
	if err := app.saveExitPassword("lock-pass"); err != nil {
		t.Fatal(err)
	}
	if tester.HasText("验证解锁") {
		t.Fatalf("unlock input must stay hidden until the lock text is tapped five times")
	}
	if !tester.HasText("举手") {
		t.Fatalf("expected raise-hand button on lock screen")
	}
	for i := 0; i < 5; i++ {
		if err := tester.Click("课堂测验锁定中"); err != nil {
			t.Fatalf("tap lock text failed: %v", err)
		}
		tester.Frame()
	}
	if !tester.HasText("验证解锁") {
		t.Fatalf("expected unlock input after five taps")
	}
	app.unlockPassInput = "wrong"
	app.tryEmergencyUnlock()
	if !app.ScreenLocked() {
		t.Fatalf("wrong password must keep screen locked")
	}
	app.unlockPassInput = "lock-pass"
	if err := tester.Click("验证解锁"); err != nil {
		t.Fatalf("click 验证解锁 failed: %v", err)
	}
	tester.Frame()
	if app.ScreenLocked() {
		t.Fatalf("expected emergency unlock to clear screen lock")
	}
}

func TestStudentCheckInRequiresManualClassName(t *testing.T) {
	app := newTestStudentApp()
	app.OpenMode(ModeCheckIn)
	app.SubmitCheckIn()
	if app.CheckInSubmitted() {
		t.Fatal("check-in succeeded without manually entered class name")
	}
	if !strings.Contains(app.statusNote, "班级和姓名") {
		t.Fatalf("status = %q, want class-name validation", app.statusNote)
	}
}

func TestTheatreHTTPPlayback(t *testing.T) {
	path := os.Getenv("MATRIXCLASS_TEST_MP4")
	if path == "" {
		t.Skip("set MATRIXCLASS_TEST_MP4 to a playable MP4")
	}
	listener, err := transport.ListenKCP("127.0.0.1:0", transport.DefaultKCPConfig())
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	right, err := transport.DialKCP(listener.Addr().String(), transport.DefaultKCPConfig())
	if err != nil {
		t.Fatal(err)
	}
	student, err := transport.NewSmuxSession(right, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer student.Close()
	go func() {
		left, err := listener.Accept()
		if err != nil {
			return
		}
		teacher, err := transport.NewSmuxSession(left, true, nil)
		if err != nil {
			return
		}
		defer teacher.Close()
		for {
			_, stream, err := teacher.AcceptStream()
			if err != nil {
				return
			}
			go transport.ServeTheatreStream(stream, func(w http.ResponseWriter, req *http.Request) {
				http.ServeFile(w, req, path)
			})
		}
	}()
	url, stop, err := transport.StartTheatreRelay(student)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	app := newTestStudentApp()
	app.mode = ModeTheatre
	player, err := video.OpenURL(url)
	if err != nil {
		t.Fatal(err)
	}
	defer player.Close()
	app.theatrePlayer = player.SetMuted(true).SetLoop(false)
	player.Play()
	tester := ui.NewTester(app.View, 720, 460)
	for deadline := time.Now().Add(8 * time.Second); time.Now().Before(deadline); {
		tester.Frame()
		if err := player.Err(); err != nil {
			t.Fatal(err)
		}
		if player.Ready() {
			pixel := tester.Image().RGBAAt(360, 230)
			if max(pixel.R, pixel.G, pixel.B) < 100 {
				t.Fatalf("expected a colored video frame, got %v", pixel)
			}
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("video did not produce a first frame")
}

func TestTheatreMissingURLIsVisible(t *testing.T) {
	app := newTestStudentApp()
	app.SetTheatreState(core.TheatreState{Playing: true, Media: "lesson.mp4"})
	tester := ui.NewTester(app.View, 720, 460)
	tester.Frame()
	if !tester.HasText("教师端未提供视频流地址，请重新播放") {
		t.Fatal("missing stream URL must not leave a blank player")
	}
}

func TestStudentTheatreStateUsesDedicatedMode(t *testing.T) {
	app := newTestStudentApp()
	app.SetTheatreState(core.TheatreState{Media: "lesson.mp4", StreamURL: "http://teacher/video", Position: 20})
	if app.Mode() != ModeTheatre {
		t.Fatal("rejoining a paused theatre must open the theatre viewer")
	}
	app.SetTheatreState(core.TheatreState{Playing: true, Media: `C:\lesson\network-theatre.mp4`})
	if app.Mode() != ModeTheatre {
		t.Fatalf("expected dedicated theatre mode, got %d", app.Mode())
	}
	if strings.Contains(app.statusNote, "屏幕广播") {
		t.Fatalf("theatre status must not be presented as screen broadcast: %q", app.statusNote)
	}

	app.SetTheatreState(core.TheatreState{Playing: false, Media: `C:\lesson\network-theatre.mp4`})
	if app.Mode() != ModeTheatre {
		t.Fatalf("expected theatre window to remain open while paused, got %d", app.Mode())
	}

	app.SetTheatreState(core.TheatreState{Stopped: true, Media: `C:\lesson\network-theatre.mp4`})
	if app.Mode() != ModeBar {
		t.Fatalf("expected floating bar after theatre stops, got %d", app.Mode())
	}
}

type testLockBackend struct{}

func (testLockBackend) EnableLock(string) error    { return nil }
func (testLockBackend) DisableLock() error         { return nil }
func (testLockBackend) UpdateMessage(string) error { return nil }

func TestStudentEmergencyUnlockWithRealControlManager(t *testing.T) {
	ctrl := control.NewManager(control.ManagerOptions{
		Lock: control.LockOptions{
			Backend: testLockBackend{},
		},
	})
	defer ctrl.Close()
	app := New(Options{
		StudentID:        "stu-real",
		ExitPasswordPath: filepath.Join(t.TempDir(), "exit.sha256"),
		Services: Services{
			Control: ctrl,
		},
	})
	if err := app.saveExitPassword("secret-pass"); err != nil {
		t.Fatal(err)
	}
	app.SetLocked(true, "locked")
	app.unlockPassInput = "secret-pass"
	app.tryEmergencyUnlock()
	if app.ScreenLocked() {
		t.Fatalf("expected installed student password to unlock")
	}
	if ctrl.LockState().Locked {
		t.Fatalf("expected control manager lock released")
	}
}

func TestStudentToastNoticeView(t *testing.T) {
	app := newTestStudentApp()
	app.ShowTeacherNotice("教师端", "请打开实验三文档")
	tester := ui.NewTester(app.ToastView, 320, 116)
	tester.Frame()
	if !tester.HasText("课堂通知") || !tester.HasText("请打开实验三文档") {
		t.Fatalf("expected toast notification to render teacher notice")
	}
}

func TestStudentConcurrentStateTransitionsAndView(t *testing.T) {
	app := newTestStudentApp()
	tester := ui.NewTester(app.View, 920, 560)
	tester.Frame()

	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 40; i++ {
			app.StartBroadcast(i%2 == 0)
			app.SetBroadcastWindowed(i%3 == 0)
			app.OpenMode(ModeCheckIn)
			app.ShowFloatingBar()
			app.SetLocked(i%5 == 0, "lock")
		}
	}()

	go func() {
		wg.Wait()
		close(done)
	}()

	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for {
		select {
		case <-done:
			return
		case <-deadline.C:
			t.Fatalf("timed out during concurrent student state transitions and View()")
		default:
			tester.Frame()
			runtime.Gosched()
		}
	}
}

func TestStudentFileReceiveWindowAndRetry(t *testing.T) {
	tr := demo.NewTransport("1", 1)
	app := New(Options{
		StudentID:   "stu-01",
		StudentNo:   "202601",
		MachineName: "LAB-PC01",
		Channel:     "1",
		Services: Services{
			Transport: tr,
			Media:     demo.NewMedia(),
			Control:   demo.NewControl(),
			Classroom: demo.NewClassroom(),
			Files:     demo.NewFileTransfer(),
			Exam:      demo.NewExam(),
		},
	})

	app.RecordIncomingFile(core.TransferTask{
		ID:         "rx-1",
		Direction:  core.TransferSend,
		FileName:   "lesson1.pdf",
		LocalPath:  `C:\Users\Student\Desktop\lesson1.pdf`,
		RemotePath: "Desktop",
		TotalBytes: 1000,
		DoneBytes:  400,
		SHA256:     "abc123",
		Status:     "running",
	})
	app.RecordIncomingFile(core.TransferTask{
		ID:         "rx-2",
		Direction:  core.TransferSend,
		FileName:   "slides.pptx",
		LocalPath:  `C:\Users\Student\Desktop\slides.pptx`,
		RemotePath: "Desktop",
		TotalBytes: 2000,
		DoneBytes:  500,
		SHA256:     "def456",
		Status:     "failed",
		Error:      "connection reset",
	})

	tester := ui.NewTester(app.FileReceiveView, 520, 420)
	tester.Frame()

	if _, ok := tester.Find("lesson1.pdf"); !ok {
		t.Fatalf("expected lesson1.pdf in FileReceiveView")
	}
	if _, ok := tester.Find("slides.pptx"); !ok {
		t.Fatalf("expected slides.pptx in FileReceiveView")
	}
	if err := tester.Click("重试"); err != nil {
		t.Fatalf("expected clickable 重试 button, got err: %v", err)
	}
	tester.Frame()

	foundRetry := false
	for _, env := range tr.Broadcasts() {
		if env.Type == protocol.MsgFileRetryReq {
			foundRetry = true
			break
		}
	}
	if !foundRetry {
		t.Fatalf("expected MsgFileRetryReq sent when clicking 重试")
	}

	// Subsequent retry task with same FileName+RemotePath should replace failed entry
	app.RecordIncomingFile(core.TransferTask{
		ID:         "rx-2-retry",
		Direction:  core.TransferSend,
		FileName:   "slides.pptx",
		LocalPath:  `C:\Users\Student\Desktop\slides.pptx`,
		RemotePath: "Desktop",
		TotalBytes: 2000,
		DoneBytes:  2000,
		SHA256:     "def456",
		Status:     "completed",
	})
	tester.Frame()

	app.mu.Lock()
	count := len(app.fileReceiveItems)
	app.mu.Unlock()
	if count != 2 {
		t.Fatalf("expected failed item replaced by retry task (total 2 items), got %d", count)
	}
}

func TestStudentFloatingBarHiddenUntilHover(t *testing.T) {
	app := newTestStudentApp()
	tester := ui.NewTester(app.View, 640, 88)
	tester.Frame()
	if tester.HasText("举手") {
		t.Fatalf("expected floating bar to start hidden")
	}

	// Hovering the trigger strip unfolds the bar.
	app.setBarHovered(true)
	tester.Frame()
	if app.barDocked {
		t.Fatalf("expected barDocked=false when hovered")
	}
	if !tester.HasText("举手") {
		t.Fatalf("expected expanded floating bar after hover")
	}

	// Staying inside the bar keeps it still.
	app.setBarHovered(true)
	tester.Frame()
	if app.barDocked {
		t.Fatalf("expected bar to stay shown while hovered")
	}

	// Leaving folds it back immediately.
	app.setBarHovered(false)
	tester.Frame()
	if !app.barDocked {
		t.Fatalf("expected barDocked=true after pointer leaves")
	}
	if tester.HasText("举手") {
		t.Fatalf("expected docked trigger strip after pointer leaves")
	}
}

func TestStudentSeparateHomeworkAndChatPages(t *testing.T) {
	app := newTestStudentApp()
	app.setBarHovered(true)
	tester := ui.NewTester(app.View, 740, 480)
	tester.Frame()

	if !tester.HasText("作业") || !tester.HasText("消息") {
		t.Fatalf("expected separate 作业 and 消息 buttons on floating bar")
	}

	if err := tester.Click("作业"); err != nil {
		t.Fatalf("failed to click 作业: %v", err)
	}
	tester.Frame()
	if !tester.HasText("作业提交") || !tester.HasText("上传作业") || tester.HasText("发送消息") {
		t.Fatalf("expected standalone homework page without chat controls")
	}

	if err := tester.Click("返回"); err != nil {
		t.Fatalf("failed to click 返回 from homework: %v", err)
	}
	tester.Frame()

	if err := tester.Click("消息"); err != nil {
		t.Fatalf("failed to click 消息: %v", err)
	}
	tester.Frame()
	if !tester.HasText("课堂消息") || !tester.HasText("发送消息") || tester.HasText("上传作业") {
		t.Fatalf("expected standalone chat page without homework controls")
	}
}

func TestExamMultiSelectAnswers(t *testing.T) {
	raw := toggleExamAnswer("", "A")
	raw = toggleExamAnswer(raw, "C")
	if !examAnswerHas(raw, "A") || !examAnswerHas(raw, "C") || examAnswerHas(raw, "B") {
		t.Fatalf("unexpected multi answer state %q", raw)
	}
	raw = toggleExamAnswer(raw, "A")
	if got := splitExamAnswer(raw); len(got) != 1 || got[0] != "C" {
		t.Fatalf("expected only C after toggling A off, got %v", got)
	}
	if got := splitExamAnswer("包含, 逗号的简答"); len(got) != 1 {
		t.Fatalf("essay answers must not be split on commas, got %v", got)
	}
}

func TestStudentUpdatesAreManualOnly(t *testing.T) {
	opts := Options{ExitPasswordPath: filepath.Join(t.TempDir(), "password.sha256"), OnNetworkConfigComplete: func(_ transport.NetworkConfig) { t.Fatal("update preference reconnected classroom") }}
	app := New(opts)
	defer app.Close()
	tester := ui.NewTester(app.SettingsView, 480, 540)
	tester.Frame()
	if tester.HasText("自动检查更新") || tester.HasText("正在检查更新") {
		t.Fatal("student settings must not offer or start automatic checks")
	}
	if err := tester.Click("检查更新"); err != nil {
		t.Fatal(err)
	}
	if err := tester.Click("GitHub 直连"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if err := tester.Click("镜像 · gh-proxy.com"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if !tester.HasText("更新代理") {
		t.Fatal("student update settings lack the proxy field")
	}
	app.updateProxyDraft = "127.0.0.1:7890"
	defer updatepkg.SetProxy("")
	if err := tester.Click("保存"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if err := updatepkg.SetProxy(""); err != nil || updatepkg.HTTPClient() != http.DefaultClient {
		t.Fatal("proxy not cleared before reopening")
	}
	reopened := New(opts)
	defer reopened.Close()
	if reopened.updatePrefix != "https://gh-proxy.com/" || reopened.updateProxy != "http://127.0.0.1:7890" {
		t.Fatal("update source lost")
	}
	if updatepkg.HTTPClient() == http.DefaultClient {
		t.Fatal("saved update proxy not applied on startup")
	}
}

func TestStudentWindowTaskbarButtonOnlyForWindowedBroadcastAndTheatre(t *testing.T) {
	cases := []struct {
		mode     int
		windowed bool
		want     bool
	}{
		{ModeBar, true, false},
		{ModeBroadcast, true, true},
		{ModeBroadcast, false, false},
		{ModeTheatre, true, true},
		{ModeTheatre, false, false},
		{ModeChat, true, false},
		{ModeLock, true, false},
	}
	for _, tc := range cases {
		if got := windowShowsInTaskbar(tc.mode, tc.windowed); got != tc.want {
			t.Fatalf("windowShowsInTaskbar(%d, %v) = %v, want %v", tc.mode, tc.windowed, got, tc.want)
		}
	}
}

func TestStudentDialogModesGetTheirOwnFramedWindow(t *testing.T) {
	for _, m := range []int{ModeExam, ModeCheckIn, ModeChat, ModeHomeworkSubmit} {
		if !isPanelMode(m) {
			t.Fatalf("mode %d must show in the framed dialog window", m)
		}
	}
	for _, m := range []int{ModeBar, ModeBroadcast, ModeLock, ModeTheatre} {
		if isPanelMode(m) {
			t.Fatalf("mode %d must stay in the frameless bar/broadcast window", m)
		}
	}
	cases := []struct {
		mode                   int
		windowed, forced, want bool
	}{
		{ModeBroadcast, true, false, true},
		{ModeTheatre, true, false, true},
		{ModeBroadcast, false, false, false},
		{ModeBroadcast, false, true, false},
		{ModeBroadcast, true, true, false},
		{ModeBar, true, false, false},
		{ModeLock, true, false, false},
	}
	for _, tc := range cases {
		if got := framedMode(tc.mode, tc.windowed, tc.forced); got != tc.want {
			t.Fatalf("framedMode(%d, %v, %v) = %v, want %v", tc.mode, tc.windowed, tc.forced, got, tc.want)
		}
	}
}

func TestStudentTheatreStateBeforeWindowIsKept(t *testing.T) {
	app := newTestStudentApp()
	app.SetTheatreState(core.TheatreState{Playing: true, Position: 12, StreamURL: "http://127.0.0.1:1/video", SessionStream: true})
	app.mu.Lock()
	pending := app.theatrePending
	app.mu.Unlock()
	if pending == nil || !pending.Playing || pending.Position != 12 {
		t.Fatalf("expected the state to wait for the window, got %+v", pending)
	}
}

func TestStudentBroadcastWarningsAndStaleSignal(t *testing.T) {
	app := newTestStudentApp()
	app.StartBroadcast(false)
	defer app.StopBroadcast()

	app.SetBroadcastHealth(core.BroadcastHealth{Active: true, Healthy: false, Message: "屏幕采集失败：test"})
	tester := ui.NewTester(app.View, 720, 420)
	tester.Frame()
	if !tester.HasText("教师端告警：屏幕采集失败：test") {
		t.Fatal("expected teacher broadcast failure banner on student view")
	}
	if tester.HasText("超过 3 秒未收到教师端画面") {
		t.Fatal("fresh broadcast should not show local stale warning yet")
	}

	app.mu.Lock()
	app.lastFrameAt = time.Now().Add(-4 * time.Second)
	app.mu.Unlock()
	tester.Frame()
	if !tester.HasText("超过 3 秒未收到教师端画面，信号可能中断，请检查课堂网络或等待教师端恢复") {
		t.Fatal("expected local stale-signal warning after missing frames")
	}

	app.SetBroadcastHealth(core.BroadcastHealth{Active: true, Healthy: true, Message: "屏幕广播正常"})
	app.UpdateVideoFrame(&core.VideoFrame{Width: 2, Height: 2, Data: make([]byte, 16)})
	tester.Frame()
	if tester.HasText("教师端告警：屏幕采集失败：test") || tester.HasText("超过 3 秒未收到教师端画面") {
		t.Fatal("warnings should clear after healthy status and a fresh frame")
	}
	if !tester.HasText("等待教师端屏幕") && !tester.HasText("屏幕广播") {
		// Incoming frame makes a bitmap visible; only ensure the broadcast page still renders.
		if !tester.HasText("窗口模式") && !tester.HasText("全屏演示") {
			t.Fatal("broadcast page no longer rendered")
		}
	}

	app.StopBroadcast()
	if h := app.broadcastHealth; h.Active || h.Message != "" {
		t.Fatalf("broadcast health not cleared on stop: %+v", h)
	}
}

func TestStudentFirstRunSetupAsksOnceForChannelAndTeacherIP(t *testing.T) {
	dir := t.TempDir()
	opts := Options{
		ChannelPath:       filepath.Join(dir, "student-channel-id"),
		NetworkConfigPath: filepath.Join(dir, "student-network.json"),
		ExitPasswordPath:  filepath.Join(dir, "student-exit-password.sha256"),
		OnSetupComplete:   func(string) {},
	}
	app := New(opts)
	defer app.Close()
	if !app.InitialSetupRequired() {
		t.Fatal("a fresh install must ask for the channel once")
	}
	app.EnsureExitPasswordConfigured()

	app.channelInput = "007"
	app.teacherIP = "192.168.5.20"
	app.exitPasswordInput = "secret-123"
	app.exitPasswordConfirm = "secret-123"
	tester := ui.NewTester(app.ExitPasswordView, 420, 420)
	tester.Frame()
	if !tester.HasText("首次启动：设置学生端参数") {
		t.Fatal("expected the first run dialog")
	}
	if err := tester.Click("保存并连接"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if app.InitialSetupRequired() {
		t.Fatalf("setup should be finished, error=%q", app.exitPasswordError)
	}

	reopened := New(opts)
	defer reopened.Close()
	if reopened.Channel() != "7" {
		t.Fatalf("channel = %q, want 7", reopened.Channel())
	}
	if reopened.NetworkConfig().TeacherIP != "192.168.5.20" {
		t.Fatalf("teacher ip = %q, want 192.168.5.20", reopened.NetworkConfig().TeacherIP)
	}
	if reopened.InitialSetupRequired() {
		t.Fatal("the second start must not ask again")
	}
}

func TestStudentFirstRunSetupLeavesDiscoveryWhenAddressBlank(t *testing.T) {
	dir := t.TempDir()
	netPath := filepath.Join(dir, "student-network.json")
	setups := 0
	opts := Options{
		ChannelPath:       filepath.Join(dir, "student-channel-id"),
		NetworkConfigPath: netPath,
		ExitPasswordPath:  filepath.Join(dir, "student-exit-password.sha256"),
		OnSetupComplete:   func(string) { setups++ },
	}
	app := New(opts)
	defer app.Close()
	if !app.InitialSetupRequired() {
		t.Fatal("a fresh install must ask for the channel once")
	}
	app.EnsureExitPasswordConfigured()

	app.channelInput = "12"
	app.exitPasswordInput = "secret-123"
	app.exitPasswordConfirm = "secret-123"
	tester := ui.NewTester(app.ExitPasswordView, 420, 420)
	tester.Frame()
	if err := tester.Click("保存并连接"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if setups != 1 {
		t.Fatalf("blank address should connect through the setup callback once, got %d", setups)
	}
	if app.NetworkConfig().TeacherIP != "" {
		t.Fatalf("blank address must keep auto discovery, got %q", app.NetworkConfig().TeacherIP)
	}
	if _, err := os.Stat(netPath); !os.IsNotExist(err) {
		t.Fatal("blank address should not write a network config file")
	}
}

func TestStudentFirstRunSetupRejectsInvalidTeacherIP(t *testing.T) {
	app := New(Options{ChannelPath: filepath.Join(t.TempDir(), "student-channel-id")})
	defer app.Close()
	app.EnsureExitPasswordConfigured()
	app.channelInput = "3"
	app.teacherIP = "not-an-ip"
	app.exitPasswordInput = "secret-123"
	app.exitPasswordConfirm = "secret-123"
	tester := ui.NewTester(app.ExitPasswordView, 420, 420)
	tester.Frame()
	if err := tester.Click("保存并连接"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if !app.InitialSetupRequired() {
		t.Fatal("an invalid address must keep the dialog open")
	}
	if !tester.HasText("请填写有效的教师机局域网 IPv4 地址，或留空自动发现") {
		t.Fatalf("expected an address error, texts=%v", tester.Texts())
	}
}
