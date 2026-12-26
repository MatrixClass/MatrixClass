package teacher

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"nexlab/internal/core"
	"nexlab/internal/ui/demo"
)

func newScreenTestApp(screens []core.ScreenInfo) *App {
	tr := demo.NewTransport("301机房", 8)
	app := New(Options{
		TeacherID:   "teacher-01",
		TeacherName: "教师端",
		Channel:     "301",
		ScreenLister: func() ([]core.ScreenInfo, error) {
			return screens, nil
		},
		Services: Services{
			Transport: tr,
			Media:     demo.NewMedia(),
			Control:   demo.NewControl(),
			Classroom: demo.NewClassroom(),
			Files:     demo.NewFileTransfer(),
			Exam:      demo.NewExam(),
		},
	})
	app.Start(context.Background())
	deadline := time.Now().Add(2 * time.Second)
	for len(tr.Broadcasts()) == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	return app
}

func dualScreens() []core.ScreenInfo {
	return []core.ScreenInfo{
		{Index: 0, Name: "投影", Width: 1920, Height: 1080, Primary: true},
		{Index: 1, Name: "副屏", X: 1920, Width: 1280, Height: 1024},
	}
}

func TestAvailableScreensFallsBackToPrimary(t *testing.T) {
	app := New(Options{TeacherID: "teacher-01", Services: Services{
		Transport: demo.NewTransport("301机房", 4),
		Media:     demo.NewMedia(),
		Control:   demo.NewControl(),
		Classroom: demo.NewClassroom(),
		Files:     demo.NewFileTransfer(),
		Exam:      demo.NewExam(),
	}})
	screens := app.AvailableScreens()
	if len(screens) != 1 || !screens[0].Primary || screens[0].Width != 0 {
		t.Fatalf("unexpected fallback screens: %+v", screens)
	}
}

func TestSingleScreenKeepsLegacyConfig(t *testing.T) {
	app := New(Options{TeacherID: "teacher-01", Services: Services{
		Transport: demo.NewTransport("301机房", 4),
		Media:     demo.NewMedia(),
		Control:   demo.NewControl(),
		Classroom: demo.NewClassroom(),
		Files:     demo.NewFileTransfer(),
		Exam:      demo.NewExam(),
	}})
	cfg := app.CurrentBroadcastConfig()
	if len(cfg.Screens) != 0 {
		t.Fatalf("single screen must not set Screens, got %v", cfg.Screens)
	}
	if !cfg.ForceFullscreen {
		t.Fatal("force fullscreen must default to on")
	}
	if cfg.Mode != core.BroadcastFullScreen {
		t.Fatalf("force fullscreen must override windowed mode, got %v", cfg.Mode)
	}
	if got := app.BroadcastScreens(); got != nil {
		t.Fatalf("BroadcastScreens = %v, want nil for single display", got)
	}
}

func TestWindowedBroadcastTurnsOffForcedFullscreen(t *testing.T) {
	app := New(Options{TeacherID: "teacher-01", Services: Services{
		Transport: demo.NewTransport("301机房", 4),
		Media:     demo.NewMedia(),
		Control:   demo.NewControl(),
		Classroom: demo.NewClassroom(),
		Files:     demo.NewFileTransfer(),
		Exam:      demo.NewExam(),
	}})
	if cfg := app.CurrentBroadcastConfig(); cfg.Mode != core.BroadcastFullScreen || !cfg.ForceFullscreen {
		t.Fatalf("default broadcast must be full screen and forced: %+v", cfg)
	}
	app.broadcastWindowed = true
	app.syncRuntimeFlags()
	if cfg := app.CurrentBroadcastConfig(); cfg.Mode != core.BroadcastWindowed || cfg.ForceFullscreen {
		t.Fatalf("windowed broadcast must not force full screen: %+v", cfg)
	}
}

func TestToggleScreensProducesMultiScreenConfig(t *testing.T) {
	app := newScreenTestApp(dualScreens())
	if len(app.AvailableScreens()) != 2 {
		t.Fatalf("expected 2 screens, got %+v", app.AvailableScreens())
	}

	app.SelectAllScreens()
	cfg := app.CurrentBroadcastConfig()
	if len(cfg.Screens) != 2 || cfg.Screens[0] != 0 || cfg.Screens[1] != 1 {
		t.Fatalf("expected screens [0 1], got %v", cfg.Screens)
	}
	if got := app.BroadcastScreens(); len(got) != 2 {
		t.Fatalf("BroadcastScreens = %v, want two displays", got)
	}

	// Toggling the secondary display off returns to the legacy single stream.
	app.ToggleScreen(1)
	if cfg := app.CurrentBroadcastConfig(); len(cfg.Screens) != 0 {
		t.Fatalf("single primary must clear Screens, got %v", cfg.Screens)
	}
	if got := app.BroadcastScreens(); len(got) != 1 || got[0] != 0 {
		t.Fatalf("BroadcastScreens = %v, want [0]", got)
	}
}

func TestSelectOnlyPrimaryClearsSelection(t *testing.T) {
	app := newScreenTestApp(dualScreens())
	app.SelectAllScreens()
	app.SelectOnlyPrimary()
	if got := app.BroadcastScreens(); len(got) != 0 {
		t.Fatalf("BroadcastScreens = %v, want empty after 仅主屏", got)
	}
}

func TestScreenSelectionLabel(t *testing.T) {
	single := []core.ScreenInfo{{Index: 0, Primary: true}}
	if got := screenSelectionLabel(single, nil); got != "主屏" {
		t.Fatalf("single label = %q", got)
	}
	dual := dualScreens()
	if got := screenSelectionLabel(dual, []int{0}); got != "仅主屏" {
		t.Fatalf("primary only label = %q", got)
	}
	if got := screenSelectionLabel(dual, []int{0, 1}); got != "全部 2 屏" {
		t.Fatalf("all label = %q", got)
	}
	if got := screenSelectionLabel(dual, []int{1}); got != "屏2" {
		t.Fatalf("secondary label = %q", got)
	}
}

func TestScreenPickerVisibleOnlyWithMultipleScreens(t *testing.T) {
	app := newScreenTestApp(dualScreens())
	tester := ui.NewTester(app.View, 1440, 900)
	tester.Frame()
	if !tester.HasText("选择屏幕") {
		t.Fatal("multi-display teacher console should offer 选择屏幕")
	}

	single := newScreenTestApp([]core.ScreenInfo{{Index: 0, Primary: true}})
	one := ui.NewTester(single.View, 1440, 900)
	one.Frame()
	if one.HasText("选择屏幕") {
		t.Fatal("single-display teacher console should hide 选择屏幕")
	}
}

func TestScreenPickerModalTogglesSelection(t *testing.T) {
	app := newScreenTestApp(dualScreens())
	app.OpenScreenPicker()
	if !app.screenPickOpen {
		t.Fatal("picker should open with multiple displays")
	}
	tester := ui.NewTester(app.View, 1440, 900)
	tester.Frame()
	if !tester.HasText("选择广播屏幕") {
		t.Fatal("picker modal did not render")
	}
	if !tester.HasText("1920×1080") {
		t.Fatal("picker should show the primary resolution")
	}
	if !tester.HasText(fmt.Sprintf("屏 %d", 2)) {
		t.Fatal("picker should number the secondary display")
	}
	tester.Click("全部屏幕")
	tester.Frame()
	if len(app.BroadcastScreens()) != 2 {
		t.Fatalf("全部屏幕 should select both, got %v", app.BroadcastScreens())
	}
	tester.Click("仅主屏")
	tester.Frame()
	if len(app.BroadcastScreens()) != 0 {
		t.Fatalf("仅主屏 should clear the selection, got %v", app.BroadcastScreens())
	}
}

func TestScreenPickerSingleDisplayShowsHint(t *testing.T) {
	app := newScreenTestApp([]core.ScreenInfo{{Index: 0, Primary: true}})
	app.OpenScreenPicker()
	if app.screenPickOpen {
		t.Fatal("picker must not open for a single display")
	}
	if app.statusNote == "" {
		t.Fatal("expected a status hint for single display")
	}
}
