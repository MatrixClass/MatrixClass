package student

import (
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"

	"nexlab/internal/core"
	"nexlab/internal/ui/demo"
)

type fakeFocusGuard struct {
	mu      sync.Mutex
	enabled bool
	enable  int
	disable int
}

func (g *fakeFocusGuard) Enable() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.enabled = true
	g.enable++
	return nil
}

func (g *fakeFocusGuard) Disable() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.enabled = false
	g.disable++
	return nil
}

func (g *fakeFocusGuard) state() (enabled bool, enable, disable int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.enabled, g.enable, g.disable
}

func newMultiScreenStudentApp() (*App, *fakeFocusGuard) {
	guard := &fakeFocusGuard{}
	app := New(Options{
		StudentID:   "stu-01",
		StudentNo:   "202601",
		MachineName: "LAB-PC01",
		Channel:     "301机房",
		FocusGuard:  guard,
		Services: Services{
			Transport: demo.NewTransport("301机房", 1),
			Media:     demo.NewMedia(),
			Control:   demo.NewControl(),
			Classroom: demo.NewClassroom(),
			Files:     demo.NewFileTransfer(),
			Exam:      demo.NewExam(),
		},
	})
	return app, guard
}

func solidFrame(w, h, screen int) *core.VideoFrame {
	return &core.VideoFrame{Width: w, Height: h, Data: make([]byte, w*h*4), ScreenIndex: screen}
}

func TestStudentMultiScreenRoutesFramesByIndex(t *testing.T) {
	app, _ := newMultiScreenStudentApp()
	app.StartBroadcastWithConfig(core.BroadcastConfig{
		Mode:            core.BroadcastFullScreen,
		Screens:         []int{0, 1},
		ForceFullscreen: true,
	})
	defer app.StopBroadcast()

	if got := app.BroadcastScreens(); len(got) != 2 || got[0] != 0 || got[1] != 1 {
		t.Fatalf("BroadcastScreens = %v, want [0 1]", got)
	}
	if !app.BroadcastForcedFullscreen() {
		t.Fatal("force fullscreen flag was not applied")
	}

	app.UpdateVideoFrame(solidFrame(4, 2, 0))
	app.UpdateVideoFrame(solidFrame(8, 4, 1))
	if app.ScreenBitmap(0) == nil || app.ScreenBitmap(1) == nil {
		t.Fatal("both displays should receive a bitmap")
	}
	if app.ScreenBitmap(0) == app.ScreenBitmap(1) {
		t.Fatal("each display needs its own bitmap")
	}
	if !app.HasVideoFrame() {
		t.Fatal("HasVideoFrame should report frames from any display")
	}
}

func TestStudentLegacySingleScreenStillWorks(t *testing.T) {
	app, guard := newMultiScreenStudentApp()
	// Old teacher clients send no Screens and no ForceFullscreen.
	app.StartBroadcastWithConfig(core.BroadcastConfig{Mode: core.BroadcastFullScreen})
	defer app.StopBroadcast()

	if got := app.BroadcastScreens(); got != nil {
		t.Fatalf("BroadcastScreens = %v, want nil for a legacy stream", got)
	}
	if app.BroadcastForcedFullscreen() {
		t.Fatal("legacy broadcast must not force full screen")
	}
	if enabled, _, _ := guard.state(); enabled {
		t.Fatal("legacy broadcast must not grab the keyboard")
	}

	// A frame without a screen header (screenIndex 0) lands on the main window.
	app.UpdateVideoFrame(solidFrame(6, 4, 0))
	if app.ScreenBitmap(0) == nil {
		t.Fatal("legacy frame should fill the primary bitmap")
	}
	if app.ScreenBitmap(1) != nil {
		t.Fatal("legacy frame must not create a secondary bitmap")
	}
}

func TestStudentBogusScreenIndexFallsBackToPrimary(t *testing.T) {
	app, _ := newMultiScreenStudentApp()
	app.StartBroadcastWithConfig(core.BroadcastConfig{Screens: []int{0, 1}})
	defer app.StopBroadcast()

	app.UpdateVideoFrame(solidFrame(4, 4, 99))
	if app.ScreenBitmap(0) == nil {
		t.Fatal("out-of-range screen index should fall back to the primary display")
	}
	app.mu.Lock()
	_, hasBad := app.screenBitmaps[99]
	app.mu.Unlock()
	if hasBad {
		t.Fatal("out-of-range screen index must not allocate a bitmap")
	}
}

func TestStudentForcedFullscreenHidesControls(t *testing.T) {
	app, guard := newMultiScreenStudentApp()
	// Windowed mode requested but forced full screen wins: this is the whole
	// point of the flag, a student must not be able to shrink the broadcast.
	app.StartBroadcastWithConfig(core.BroadcastConfig{
		Mode:            core.BroadcastWindowed,
		Screens:         []int{0, 1},
		ForceFullscreen: true,
	})
	defer app.StopBroadcast()

	app.mu.Lock()
	windowed := app.broadcastWindow
	app.mu.Unlock()
	if windowed {
		t.Fatal("forced full screen must override the windowed mode request")
	}
	if enabled, _, _ := guard.state(); !enabled {
		t.Fatal("forced full screen should enable the focus guard")
	}
	if !app.windowForcedFullscreen() {
		t.Fatal("expected windowShowsInTaskbar style suppression of closing")
	}

	tester := ui.NewTester(app.View, 900, 560)
	tester.Frame()
	if tester.HasText("返回悬浮条") {
		t.Fatal("forced full screen must not offer 返回悬浮条")
	}
	if tester.HasText("切换窗口/全屏") {
		t.Fatal("forced full screen must not offer 切换窗口/全屏")
	}
	if !tester.HasText("教师端正在多屏全屏广播（共 2 屏），结束后自动回到悬浮条") {
		t.Fatal("expected a multi-screen hint so the frozen view does not look broken")
	}
}

func TestStudentForcedFullscreenCoversWholeWindow(t *testing.T) {
	app, _ := newMultiScreenStudentApp()
	app.StartBroadcastWithConfig(core.BroadcastConfig{ForceFullscreen: true, Screens: []int{0}})
	defer app.StopBroadcast()

	// 16:10 纯红画面，在 900x560 的窗口里按等比缩放应当铺满。
	frame := &core.VideoFrame{Width: 160, Height: 100, Data: make([]byte, 160*100*4)}
	for i := 0; i < len(frame.Data); i += 4 {
		frame.Data[i], frame.Data[i+3] = 0xFF, 0xFF
	}
	app.UpdateVideoFrame(frame)

	tester := ui.NewTester(app.View, 900, 560)
	tester.Frame()
	img := tester.Image()
	red := 0
	for i := 0; i+3 < len(img.Pix); i += 4 {
		if img.Pix[i] > 200 && img.Pix[i+1] < 60 && img.Pix[i+2] < 60 {
			red++
		}
	}
	if ratio := float64(red) / float64(900*560); ratio < 0.95 {
		t.Fatalf("forced fullscreen broadcast covers %.0f%% of the window, want >= 95%%", ratio*100)
	}
}

func TestStudentWindowedBroadcastKeepsControls(t *testing.T) {
	app, guard := newMultiScreenStudentApp()
	app.StartBroadcastWithConfig(core.BroadcastConfig{Mode: core.BroadcastWindowed})
	defer app.StopBroadcast()

	if enabled, _, _ := guard.state(); enabled {
		t.Fatal("windowed broadcast must not grab the keyboard")
	}
	tester := ui.NewTester(app.View, 900, 560)
	tester.Frame()
	if !tester.HasText("返回悬浮条") {
		t.Fatal("windowed broadcast should keep its controls")
	}
}

func TestStudentForceFullscreenIgnoresWindowedRequest(t *testing.T) {
	app, _ := newMultiScreenStudentApp()
	app.StartBroadcastWithConfig(core.BroadcastConfig{ForceFullscreen: true})
	defer app.StopBroadcast()

	app.SetBroadcastWindowed(true)
	app.mu.Lock()
	windowed := app.broadcastWindow
	app.mu.Unlock()
	if windowed {
		t.Fatal("SetBroadcastWindowed must be ignored while forced full screen is on")
	}

	app.SetBroadcastWindowed(false)
	app.mu.Lock()
	windowed = app.broadcastWindow
	app.mu.Unlock()
	if windowed {
		t.Fatal("windowed flag should stay false")
	}
}

func TestStudentStopBroadcastReleasesScreensAndGuard(t *testing.T) {
	app, guard := newMultiScreenStudentApp()
	app.StartBroadcastWithConfig(core.BroadcastConfig{Screens: []int{0, 1}, ForceFullscreen: true})
	if enabled, _, _ := guard.state(); !enabled {
		t.Fatal("guard should be on while broadcasting")
	}

	app.StopBroadcast()
	if got := app.BroadcastScreens(); got != nil {
		t.Fatalf("BroadcastScreens = %v after stop, want nil", got)
	}
	if app.BroadcastForcedFullscreen() {
		t.Fatal("force flag should be cleared after stop")
	}
	if enabled, _, disables := guard.state(); enabled || disables == 0 {
		t.Fatal("stopping the broadcast must release the keyboard hook")
	}
}

func TestStudentTheatreClearsForcedFullscreen(t *testing.T) {
	app, guard := newMultiScreenStudentApp()
	app.StartBroadcastWithConfig(core.BroadcastConfig{Screens: []int{0, 1}, ForceFullscreen: true})
	app.StartTheatre(true)
	defer app.StopBroadcast()

	if app.BroadcastForcedFullscreen() {
		t.Fatal("network theatre must not keep the broadcast force flag")
	}
	if got := app.BroadcastScreens(); got != nil {
		t.Fatalf("BroadcastScreens = %v, want nil in theatre mode", got)
	}
	if enabled, _, _ := guard.state(); enabled {
		t.Fatal("theatre mode must release the keyboard hook")
	}
}

func TestStudentScreenPlanDefaultsToPrimary(t *testing.T) {
	app, _ := newMultiScreenStudentApp()
	app.mu.Lock()
	plan := app.screenPlanLocked()
	app.mu.Unlock()
	if len(plan) != 1 || plan[0] != 0 {
		t.Fatalf("default plan = %v, want [0]", plan)
	}

	app.mu.Lock()
	app.broadcastScreens = []int{1}
	plan = app.screenPlanLocked()
	app.mu.Unlock()
	if len(plan) != 1 || plan[0] != 0 {
		t.Fatalf("a single selected display keeps the legacy plan, got %v", plan)
	}
}

func TestStudentNormalizeScreenIndex(t *testing.T) {
	cases := map[int]int{-3: 0, 0: 0, 1: 1, maxBroadcastScreenIndex: maxBroadcastScreenIndex, maxBroadcastScreenIndex + 1: 0}
	for in, want := range cases {
		if got := normalizeScreenIndex(in); got != want {
			t.Fatalf("normalizeScreenIndex(%d) = %d, want %d", in, got, want)
		}
	}
}
