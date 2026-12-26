package student

import (
	"image"
	"log"
	"sort"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"nexlab/internal/core"
	"nexlab/internal/ui/theme"
	"nexlab/internal/ui/winfit"
)

// FocusGuard blocks the shortcuts used to leave a forced full-screen broadcast.
// The UI only needs the two lifecycle calls; concrete implementations live in
// internal/control and are injected through Options.
type FocusGuard interface {
	Enable() error
	Disable() error
}

// maxBroadcastScreenIndex matches protocol.screenFrameMaxIndex so a bogus frame
// header can never allocate an unbounded number of bitmaps.
const maxBroadcastScreenIndex = 15

func normalizeScreenIndex(idx int) int {
	if idx < 0 || idx > maxBroadcastScreenIndex {
		return 0
	}
	return idx
}

// screenBitmapLocked returns the bitmap that carries one display's frames,
// creating it on demand for the given frame size.
func (a *App) screenBitmapLocked(idx int, width, height int) *ui.Bitmap {
	idx = normalizeScreenIndex(idx)
	if a.screenBitmaps == nil {
		a.screenBitmaps = make(map[int]*ui.Bitmap)
	}
	bmp := a.screenBitmaps[idx]
	if bmp == nil {
		bmp = ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, width, height)))
		a.screenBitmaps[idx] = bmp
	}
	if idx == 0 {
		a.videoBitmap = bmp
	}
	return bmp
}

// ScreenBitmap exposes a display's last frame for tests and views.
func (a *App) ScreenBitmap(index int) *ui.Bitmap {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.screenBitmaps[normalizeScreenIndex(index)]
}

// BroadcastScreens reports the display indexes the running broadcast covers.
// An empty result means the legacy single-screen stream.
func (a *App) BroadcastScreens() []int {
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.broadcastScreens) == 0 {
		return nil
	}
	return append([]int(nil), a.broadcastScreens...)
}

// BroadcastForcedFullscreen reports whether the current broadcast may not be
// windowed or closed by the student.
func (a *App) BroadcastForcedFullscreen() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.broadcastForce
}

// windowForcedFullscreen reports whether the main window must stay full screen
// and unclosable because the teacher asked for a forced full-screen broadcast.
func (a *App) windowForcedFullscreen() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.broadcastForce && (a.mode == ModeBroadcast || a.mode == ModeTheatre)
}

// screenPlanLocked lists the displays to show: the teacher's selection when it
// has more than one entry, otherwise just the primary display.
func (a *App) screenPlanLocked() []int {
	if len(a.broadcastScreens) > 1 {
		out := append([]int(nil), a.broadcastScreens...)
		sort.Ints(out)
		return out
	}
	return []int{0}
}

// mainScreenIndexLocked is the display the main window renders. Usually 0; if
// the teacher broadcasts only secondary displays, the main window follows the
// first selected display so it never sits on an unused monitor showing nothing.
func (a *App) mainScreenIndexLocked() int {
	plan := a.screenPlanLocked()
	return plan[0]
}

// syncScreenWindowsOnMain mirrors the broadcast onto every selected display.
// Display 0 is the main window; the rest get their own full-screen windows.
func (a *App) syncScreenWindowsOnMain() {
	a.mu.Lock()
	plan := a.screenPlanLocked()
	windowed := a.broadcastWindow
	forced := a.broadcastForce
	active := a.broadcastActive && a.mode == ModeBroadcast
	wins := a.screenWins
	mainIdx := a.mainScreenIndexLocked()
	a.mu.Unlock()

	keep := make(map[int]bool, len(plan))
	for _, idx := range plan {
		if idx == mainIdx {
			keep[idx] = true
			continue
		}
		if !active {
			continue
		}
		if displayCount := attachedDisplayCount(); displayCount > 0 && idx >= displayCount {
			// The teacher broadcasts 3 screens but this machine only has 1.
			// Extra copies would just cover the same monitor, so skip them.
			continue
		}
		keep[idx] = true
		a.ensureScreenWindowOnMain(idx, windowed, forced)
	}
	for idx, w := range wins {
		if keep[idx] {
			continue
		}
		delete(wins, idx)
		if w != nil {
			w.Destroy()
		}
	}
}

func (a *App) ensureScreenWindowOnMain(idx int, windowed, forced bool) {
	a.mu.Lock()
	if a.screenWins == nil {
		a.screenWins = make(map[int]*mygo.Window)
	}
	w := a.screenWins[idx]
	a.mu.Unlock()

	if w == nil {
		index := idx
		w = mygo.NewWindow(winfit.Apply(mygo.WindowOptions{
			Title:       "屏幕广播",
			Width:       1280,
			Height:      720,
			Frameless:   true,
			AlwaysOnTop: true,
			Content:     ui.View(func(c *ui.Context) { a.buildScreenWindowView(c, index) }),
		}))
		w.OnClosed(func() {
			a.mu.Lock()
			if a.screenWins[index] == w {
				delete(a.screenWins, index)
			}
			a.mu.Unlock()
		})
		a.mu.Lock()
		a.screenWins[idx] = w
		a.mu.Unlock()
	}

	w.SetAlwaysOnTop(true)
	w.SetClosable(!forced)
	w.SetSkipTaskbar(!windowed)
	if windowed {
		w.SetFullScreen(false)
		w.SetResizable(true)
		w.SetSize(720, 460)
		if d := displayForScreenIndex(idx); d.Bounds.Width > 0 {
			w.SetPosition(d.Bounds.X+40, d.Bounds.Y+40)
		}
	} else {
		// Move onto the target display first: SetFullScreen covers whichever
		// monitor the window currently sits on.
		if d := displayForScreenIndex(idx); d.Bounds.Width > 0 {
			w.SetPosition(d.Bounds.X, d.Bounds.Y)
			w.SetSize(d.Bounds.Width, d.Bounds.Height)
		}
		w.SetResizable(false)
		w.SetFullScreen(true)
	}
	w.Show()
	w.Focus()
	w.Invalidate()
}

// attachedDisplayCount reports how many displays this machine actually has.
// It returns 0 on platforms or test setups without a display backend, which the
// callers treat as "unknown, do not restrict".
func attachedDisplayCount() (count int) {
	defer func() {
		if recover() != nil {
			count = 0
		}
	}()
	return len(mygo.Screen.Displays())
}

// displayForScreenIndex maps a media screen index onto a MyGo display. Both
// enumerate the primary display first, so indexes line up; anything out of
// range falls back to the primary display.
func displayForScreenIndex(idx int) mygo.Display {
	displays := mygo.Screen.Displays()
	if len(displays) == 0 {
		return mygo.Display{}
	}
	if idx >= 0 && idx < len(displays) {
		return displays[idx]
	}
	for _, d := range displays {
		if d.Primary {
			return d
		}
	}
	return displays[0]
}

// buildScreenWindowView draws one extra display's frames in its own window.
func (a *App) buildScreenWindowView(c *ui.Context, idx int) {
	a.mu.Lock()
	dark := a.dark
	bmp := a.screenBitmaps[idx]
	a.mu.Unlock()
	pal := theme.GetPalette(dark)
	c.SetTheme(theme.Theme(dark))
	c.Root().Background(pal.TheatreBg)
	ui.Column(c).Fill().Background(pal.TheatreBg).Center().Padding(4).Children(func() {
		if bmp != nil {
			ui.Image(c, bmp).Fill().Fit(ui.Contain).Radius(2)
			return
		}
		ui.Text(c, "等待教师端屏幕画面...").FontSize(14).TextColor(ui.Hex("#D4D4D4"))
	})
}

// StartBroadcastWithConfig starts the viewer with the teacher's broadcast
// settings: which displays to show and whether the student may leave the view.
func (a *App) StartBroadcastWithConfig(cfg core.BroadcastConfig) {
	force := cfg.ForceFullscreen
	windowed := cfg.Mode == core.BroadcastWindowed && !force
	screens := append([]int(nil), cfg.Screens...)
	if len(screens) < 2 {
		screens = nil
	}

	a.mu.Lock()
	a.broadcastScreens = screens
	a.broadcastForce = force
	w := a.win
	a.mu.Unlock()

	a.startBroadcastView(windowed)

	if w != nil {
		w.Update(func() { a.syncScreenWindowsOnMain() })
	}
	a.setFocusGuard(force)
}

// setFocusGuard enables or disables Alt+Tab style escape hatches. Failures are
// not fatal: the window is also unclosable and always on top.
func (a *App) setFocusGuard(enable bool) {
	a.mu.Lock()
	guard := a.focusGuard
	if guard == nil {
		a.mu.Unlock()
		return
	}
	if enable == a.focusGuardActive {
		a.mu.Unlock()
		return
	}
	a.focusGuardActive = enable
	a.mu.Unlock()

	var err error
	if enable {
		err = guard.Enable()
	} else {
		err = guard.Disable()
	}
	if err != nil {
		log.Printf("student: focus guard %v failed: %v", enable, err)
	}
}

// releaseScreenWindowsOnMain destroys the extra display windows, keeping the
// ones listed in keep.
func (a *App) releaseScreenWindowsOnMain(keep ...int) {
	keepSet := make(map[int]bool, len(keep))
	for _, idx := range keep {
		keepSet[idx] = true
	}
	a.mu.Lock()
	wins := a.screenWins
	a.screenWins = nil
	a.mu.Unlock()
	for idx, w := range wins {
		if keepSet[idx] {
			continue
		}
		if w != nil {
			w.Destroy()
		}
	}
}

// clearBroadcastDisplays forgets the multi-display plan.
func (a *App) clearBroadcastDisplays() {
	a.mu.Lock()
	a.broadcastScreens = nil
	a.broadcastForce = false
	wins := a.screenWins
	a.screenWins = nil
	a.mu.Unlock()
	for _, w := range wins {
		if w != nil {
			w.Destroy()
		}
	}
	a.setFocusGuard(false)
}
