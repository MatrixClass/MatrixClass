package student

import (
	"context"
	"errors"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"nexlab/internal/core"
	"nexlab/internal/exitpass"
	"nexlab/internal/transport"
	"nexlab/internal/ui/theme"
	"nexlab/internal/ui/winfit"
	"nexlab/internal/updates"
)

type Services struct {
	Transport core.TransportManager
	Media     core.MediaEngine
	Control   core.ControlEngine
	Classroom core.ClassroomService
	Files     core.FileTransferService
	Exam      core.ExamService
}

type Options struct {
	Version                 string
	StudentID               string
	StudentName             string
	StudentNo               string
	MachineName             string
	Channel                 string
	Dark                    bool
	ExitPasswordPath        string
	ExitPasswordSecurePath  string
	ChannelPath             string
	InitialSetup            bool
	OnSetupComplete         func(string)
	NetworkConfigPath       string
	OnNetworkConfigComplete func(transport.NetworkConfig)
	// Trust stores the pinned teacher fingerprint; nil hides the setting.
	Trust *transport.FileTrust
	// FocusGuard swallows Alt+Tab style shortcuts during a forced full-screen
	// broadcast; nil means the shortcuts are left alone.
	FocusGuard FocusGuard
	Services   Services
}

const (
	ModeBar = iota
	ModeBroadcast
	ModeLock
	ModeExam
	ModeCheckIn
	ModeChat
	ModeHomeworkSubmit
	ModeTheatre
)

// App implements the MyGo native Student Client (tray + floating bar + broadcast/lock/exam/check-in views).
type App struct {
	mu               sync.Mutex
	lifecycleCtx     context.Context
	lifecycleCancel  context.CancelFunc
	lifecycleClosed  bool
	lifecycleStarted bool

	opts                Services
	win                 *mygo.Window
	panelWin            *mygo.Window // framed window that hosts the dialog modes
	toastWin            *mygo.Window
	connectionNoticeWin *mygo.Window
	tray                *mygo.Tray

	studentID   string
	studentNo   string
	hostName    string // hostname; the device name falls back to it
	machineName string
	channel     string
	dark        bool

	mode                int
	barCollapsed        bool
	barDocked           bool
	barWatchCancel      context.CancelFunc
	handRaised          bool
	connected           bool
	connectionReason    string
	broadcasting        bool
	broadcastWindow     bool
	remoteControlled    bool
	monitoringActive    bool
	screenLocked        bool
	disconnectLocked    bool
	lockMessage         string
	unlockPassInput     string
	unlockStatus        string
	unlockRevealed      bool
	unlockPromptOpen    bool
	unlockFailCount     int
	unlockBlockedUntil  time.Time
	lockTapCount        int
	lockTapAt           time.Time
	checkInNo           string
	checkInClass        string
	checkInName         string
	checkInSubmitted    bool
	checkInRoster       []core.RosterEntry
	checkInPick         int
	checkInManual       bool
	homeworkPath        string
	homeworkSubmitting  bool
	homeworkQueue       []string
	homeworkSubmitWin   *mygo.Window
	homeworkCollecting  bool
	homeworkQueueBusy   bool
	homeworkSubmitNote  string
	fileReceiveWin      *mygo.Window
	exitPasswordWin     *mygo.Window
	settingsWin         *mygo.Window
	updateChecker       *updates.Checker
	updatePrefix        string
	updateDraft         updates.Source
	updateVersion       string
	exitPasswordPath    string
	exitPasswordStore   *exitpass.Store
	channelPath         string
	exitPasswordHash    string
	exitPasswordInput   string
	exitPasswordConfirm string
	exitPasswordError   string
	exitPasswordSetup   bool
	passwordMode        string
	channelInput        string
	deviceNameInput     string
	settingsError       string
	trust               *transport.FileTrust
	trustInput          string
	initialTrustInput   string
	networkConfigPath   string
	networkConfig       transport.NetworkConfig
	networkInterface    string
	teacherIP           string
	networkMode         string
	ignoreVirtual       bool
	ignoreVPN           bool
	onNetworkConfig     func(transport.NetworkConfig)
	onSetupComplete     func(string)
	exitAuthorized      bool
	fileReceiveItems    []receiveFileItem
	fileReceiveNote     string
	chatInput           string
	statusNote          string
	volume              float64

	lastWinMode      int
	lastPanelMode    int
	lastWinCollapsed bool
	lastWinBcastWin  bool
	lastWinDocked    bool
	lastWinForce     bool
	winSyncedOnce    bool

	videoBitmap       *ui.Bitmap
	screenBitmaps     map[int]*ui.Bitmap
	screenWins        map[int]*mygo.Window
	broadcastScreens  []int
	broadcastForce    bool
	focusGuard        FocusGuard
	focusGuardActive  bool
	broadcastActive   bool
	theatrePlayer     *ui.VideoPlayer
	theatreMedia      string
	theatreStreamURL  string
	theatrePlaying    bool
	theatreError      string
	theatreStarted    time.Time
	theatrePending    *core.TheatreState
	lastFrameAt       time.Time
	broadcastHealth   core.BroadcastHealth
	broadcastWatchSeq uint64
	pendingFrame      *core.VideoFrame
	frameScheduled    atomic.Bool

	activePaper       *core.ExamPaper
	examAnswers       map[string]string
	lastChatCount     int
	examResult        *core.ExamSubmission
	examGraded        bool
	// examRejected holds the teacher's rejection code ("closed" / "rejected")
	// for the current paper; empty once a submission was accepted.
	examRejected string
	examReopened      bool
	examSubmitting    bool
	examDeadline      time.Time
	examDeadlinePaper string
	examTimer         *time.Timer
	recentNotices     []string

	toastSender  string
	toastText    string
	toastVisible bool
	toastSeq     uint64
}

func New(opts Options) *App {
	if opts.StudentID == "" {
		opts.StudentID = "stu-01"
	}
	if opts.StudentNo == "" {
		opts.StudentNo = "202601"
	}
	if opts.MachineName == "" {
		opts.MachineName = "LAB-PC01"
	}
	if opts.Channel == "" {
		opts.Channel = "1"
	}
	app := &App{
		opts:              opts.Services,
		studentID:         opts.StudentID,
		studentNo:         opts.StudentNo,
		hostName:          opts.MachineName,
		machineName:       opts.MachineName,
		checkInPick:       -1,
		channel:           opts.Channel,
		dark:              opts.Dark,
		exitPasswordPath:  opts.ExitPasswordPath,
		exitPasswordStore: exitpass.New(opts.ExitPasswordSecurePath, opts.ExitPasswordPath),
		updateVersion:     opts.Version,
		updateChecker:     &updates.Checker{},
		channelPath:       opts.ChannelPath,
		focusGuard:        opts.FocusGuard,
		onSetupComplete:   opts.OnSetupComplete,
		networkConfigPath: opts.NetworkConfigPath,
		networkConfig:     transport.DefaultNetworkConfig(),
		onNetworkConfig:   opts.OnNetworkConfigComplete,
		trust:             opts.Trust,
		mode:              ModeBar,
		barDocked:         true,
		broadcastWindow:   true,
		connected:         true,
		lockMessage:       "课堂黑屏安静模式：请注意前方黑板或教师讲解。",
		checkInNo:         opts.StudentNo,
		checkInClass:      "",
		checkInName:       "",
		homeworkPath:      "",
		statusNote:        "已连接频道: " + opts.Channel,
		volume:            80,
		examAnswers:       make(map[string]string),
		recentNotices:     []string{"欢迎加入 矩联电子教室 MatrixClass"},
		lastWinMode:       -1,
		lastPanelMode:     -1,
	}
	app.loadNetworkConfig()
	app.loadUpdateSource()
	app.loadDeviceName()
	_ = app.exitPasswordStore.MigrateLegacy()
	app.exitPasswordHash = app.loadExitPasswordHash()
	if configured := app.loadChannel(); configured != "" {
		app.channel = configured
	}
	app.channelInput = app.channel
	if opts.InitialSetup || app.exitPasswordHash == "" || app.loadChannel() == "" {
		app.passwordMode = passwordModeSetup
	} else {
		app.passwordMode = passwordModeExit
	}
	_ = app.Start(context.Background())
	return app
}

// Start begins UI-owned background work. Repeated calls are harmless.
func (a *App) Start(parent context.Context) error {
	if parent == nil {
		parent = context.Background()
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.lifecycleClosed {
		return errors.New("student ui app is closed")
	}
	if a.lifecycleStarted {
		return nil
	}
	a.lifecycleCtx, a.lifecycleCancel = context.WithCancel(parent)
	a.lifecycleStarted = true
	return nil
}

// Close cancels UI-owned work and closes standalone windows. It is idempotent.
func (a *App) Close() error {
	a.mu.Lock()
	if a.lifecycleClosed {
		a.mu.Unlock()
		return nil
	}
	a.lifecycleClosed = true
	cancel := a.lifecycleCancel
	barCancel := a.barWatchCancel
	a.barWatchCancel = nil
	panel := a.panelWin
	a.panelWin = nil
	toast := a.toastWin
	connectionNotice := a.connectionNoticeWin
	fileWin := a.fileReceiveWin
	homeworkWin := a.homeworkSubmitWin
	exitWin := a.exitPasswordWin
	settingsWin := a.settingsWin
	screenWins := a.screenWins
	a.screenWins = nil
	a.toastWin = nil
	a.connectionNoticeWin = nil
	a.fileReceiveWin = nil
	a.homeworkSubmitWin = nil
	a.exitPasswordWin = nil
	a.settingsWin = nil
	a.win = nil
	a.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if barCancel != nil {
		barCancel()
	}
	for _, w := range []*mygo.Window{panel, toast, connectionNotice, fileWin, homeworkWin, exitWin} {
		if w != nil {
			w.Destroy()
		}
	}
	for _, w := range screenWins {
		if w != nil {
			w.Destroy()
		}
	}
	a.setFocusGuard(false)
	if settingsWin != nil {
		settingsWin.Destroy()
	}
	return nil
}

func (a *App) lifecycleContext() (context.Context, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.lifecycleClosed {
		return nil, false
	}
	if a.lifecycleCtx == nil {
		a.lifecycleCtx, a.lifecycleCancel = context.WithCancel(context.Background())
	}
	return a.lifecycleCtx, true
}

// AttachWindow binds the floating/main window.
func (a *App) AttachWindow(w *mygo.Window) {
	var watchCtx context.Context
	var watchCancel context.CancelFunc
	a.mu.Lock()
	a.win = w
	if a.barWatchCancel != nil {
		a.barWatchCancel()
		a.barWatchCancel = nil
	}
	if w != nil {
		watchCtx, watchCancel = context.WithCancel(context.Background())
		a.barWatchCancel = watchCancel
	}
	a.mu.Unlock()
	if w != nil {
		_ = w.SetIcon(theme.AppIconPNG(false))
		a.positionBarTopCenter(w)
		w.SetAlwaysOnTop(true)
		w.OnClose(func(e *mygo.CloseEvent) {
			if a.ExitAuthorized() {
				return
			}
			e.PreventDefault()
			a.RequestExit()
		})
		w.OnClosed(func() {
			watchCancel()
			a.mu.Lock()
			tw := a.toastWin
			a.toastWin = nil
			a.mu.Unlock()
			if tw != nil {
				tw.Destroy()
			}
		})
		a.mu.Lock()
		showConnectionNotice := !a.connected
		a.mu.Unlock()
		if showConnectionNotice {
			a.showConnectionNotice()
		}
		w.Update(func() {
			a.syncWindowOnMain(w, true, false)
		})
		a.mu.Lock()
		pendingTheatre := a.theatrePending
		a.theatrePending = nil
		a.mu.Unlock()
		if pendingTheatre != nil {
			a.SetTheatreState(*pendingTheatre)
		}
		go a.watchBarHover(watchCtx, w)
	}
}

// BuildTrayMenu creates the native context menu for the student tray icon.
func (a *App) BuildTrayMenu() *mygo.Menu {
	return mygo.NewMenu([]*mygo.MenuItem{
		{Label: "显示/隐藏悬浮条", Click: func(_ *mygo.MenuItem, _ *mygo.Window) { a.ShowFloatingBar() }},
		{Label: "举手提问", Click: func(_ *mygo.MenuItem, _ *mygo.Window) { a.ToggleHandRaise() }},
		{Label: "作业提交", Click: func(_ *mygo.MenuItem, _ *mygo.Window) { a.OpenMode(ModeHomeworkSubmit) }},
		{Label: "课堂消息", Click: func(_ *mygo.MenuItem, _ *mygo.Window) { a.OpenMode(ModeChat) }},
		{Label: "文件接收队列", Click: func(_ *mygo.MenuItem, _ *mygo.Window) { a.OpenFileReceiveWindow() }},
		{Label: "参数设置", Click: func(_ *mygo.MenuItem, _ *mygo.Window) { a.OpenParameterSettings() }},
		mygo.Separator(),
		{Label: "退出学生端", Click: func(_ *mygo.MenuItem, _ *mygo.Window) { a.RequestExit() }},
	})
}

// InstallTray creates the native system tray icon and menu for the student client.
func (a *App) InstallTray() {
	menu := a.BuildTrayMenu()
	tray, err := mygo.NewTray(mygo.TrayOptions{
		ID:      "nexlab-student",
		Icon:    theme.AppIconPNG(false),
		ToolTip: "矩联电子教室 MatrixClass 学生端 - " + a.channel,
	})
	if err == nil {
		if runtime.GOOS == "linux" {
			// AppIndicator primarily exposes a menu on Linux panels.
			tray.SetMenu(menu)
		} else {
			tray.OnClick(func() { a.ShowFloatingBar() })
			tray.OnRightClick(func() {
				tray.SetMenu(menu)
				defer tray.SetMenu(nil)
				tray.PopUpMenu()
			})
		}
		a.mu.Lock()
		a.tray = tray
		a.mu.Unlock()
	}
}

func (a *App) Invalidate() {
	a.mu.Lock()
	w := a.win
	pw := a.panelWin
	hw := a.homeworkSubmitWin
	a.mu.Unlock()
	if w != nil {
		w.Invalidate()
	}
	if pw != nil {
		pw.Invalidate()
	}
	if hw != nil {
		hw.Invalidate()
	}
}

func (a *App) OpenMode(m int) {
	a.mu.Lock()
	a.mode = m
	if m == ModeExam {
		a.loadActivePaper()
		if a.activePaper != nil && a.examDeadlinePaper != a.activePaper.ID {
			a.examDeadlinePaper = a.activePaper.ID
			a.examDeadline = time.Time{}
			if a.activePaper.DurationSec > 0 {
				a.examDeadline = time.Now().Add(time.Duration(a.activePaper.DurationSec) * time.Second)
			}
			a.scheduleExamDeadlineLocked(a.activePaper.ID)
		}
	} else if m == ModeCheckIn {
		a.checkInSubmitted = false
		a.checkInPick = -1
		a.checkInManual = len(a.checkInRoster) == 0
	}
	w := a.win
	a.mu.Unlock()
	if w != nil {
		w.Update(func() {
			a.syncWindowOnMain(w, true, true)
		})
	}
}

func (a *App) syncWindow() {
	a.mu.Lock()
	w := a.win
	a.mu.Unlock()
	if w != nil {
		w.Update(func() {
			a.syncWindowOnMain(w, false, false)
		})
	}
}

func (a *App) SetRemoteControlled(active bool) {
	a.mu.Lock()
	a.remoteControlled = active
	if active {
		a.statusNote = "教师正在远程控制本机"
	} else {
		a.statusNote = "教师已结束远程控制"
	}
	w := a.win
	a.mu.Unlock()
	if w != nil {
		w.Invalidate()
	}
}

func (a *App) SetMonitoring(active bool) {
	a.mu.Lock()
	a.monitoringActive = active
	w := a.win
	a.mu.Unlock()
	if w != nil {
		w.Invalidate()
	}
}

func (a *App) SetHandRaised(raised bool) {
	a.mu.Lock()
	a.handRaised = raised
	w := a.win
	a.mu.Unlock()
	if w != nil {
		w.Invalidate()
	}
}

// windowShowsInTaskbar: windowed broadcast and theatre are normal windows with
// a taskbar button; every other mode and full screen stay out of the taskbar.
func windowShowsInTaskbar(mode int, windowed bool) bool {
	return (mode == ModeBroadcast || mode == ModeTheatre) && windowed
}

func (a *App) syncWindowOnMain(w *mygo.Window, show, focus bool) {
	if w == nil {
		return
	}
	a.mu.Lock()
	mode := a.mode
	collapsed := a.barCollapsed
	bcastWin := a.broadcastWindow
	docked := a.barDocked
	forced := a.broadcastForce && (mode == ModeBroadcast || mode == ModeTheatre)
	firstSync := !a.winSyncedOnce
	prevMode := a.lastWinMode
	changed := firstSync || a.lastWinMode != mode || a.lastWinCollapsed != collapsed || a.lastWinBcastWin != bcastWin || a.lastWinDocked != docked || a.lastWinForce != forced
	if changed {
		a.winSyncedOnce = true
		a.lastWinMode = mode
		a.lastWinCollapsed = collapsed
		a.lastWinBcastWin = bcastWin
		a.lastWinDocked = docked
		a.lastWinForce = forced
	}
	panelWin := a.panelWin
	a.mu.Unlock()

	if framedMode(mode, bcastWin, forced) {
		// Dialog modes and the windowed broadcast viewer get a framed window
		// of their own; the bar hides.
		w.Hide()
		a.syncPanelWindow(mode, show, focus)
		return
	}
	if panelWin != nil && panelWin.IsVisible() {
		panelWin.Hide()
		a.mu.Lock()
		a.lastPanelMode = -1
		a.mu.Unlock()
		// Leaving the framed window shows the bar again even when the caller
		// did not ask for a show.
		show = true
	}

	if changed {
		// Resizing adds WS_THICKFRAME, which draws the Windows 7 Aero glass
		// frame around a frameless window.
		resizable := !updates.LegacyWindows()
		if mode != ModeBar {
			clearBarRegion(w)
		}

		w.SetSkipTaskbar(!windowShowsInTaskbar(mode, bcastWin))
		switch mode {
		case ModeLock:
			w.SetAlwaysOnTop(true)
			w.SetClosable(false)
			w.SetFullScreen(true)
			w.Focus()
		case ModeBroadcast:
			w.SetClosable(!forced)
			w.SetAlwaysOnTop(true)
			if forced {
				// Forced full screen: no title bar, no close box, no shrinking.
				// The teacher ends the broadcast; the student cannot.
				w.SetResizable(false)
				a.mu.Lock()
				mainIdx := a.mainScreenIndexLocked()
				a.mu.Unlock()
				if mainIdx != 0 {
					// Teacher broadcast secondary displays only; move this window
					// onto the first covered display before going full screen.
					if d := displayForScreenIndex(mainIdx); d.Bounds.Width > 0 {
						w.SetPosition(d.Bounds.X, d.Bounds.Y)
					}
				}
				w.SetFullScreen(true)
				break
			}
			if bcastWin {
				w.SetFullScreen(false)
				w.SetResizable(resizable)
				w.SetMinimumSize(480, 320)
				w.SetSize(720, 460)
				w.Center()
			} else {
				w.SetFullScreen(true)
			}
		case ModeTheatre:
			w.SetFullScreen(!bcastWin)
			w.SetClosable(!forced)
			w.SetAlwaysOnTop(true)
			w.SetResizable(resizable)
			w.SetMinimumSize(480, 320)
			if bcastWin {
				w.SetSize(720, 460)
				w.Center()
			}
		case ModeCheckIn:
			w.SetFullScreen(false)
			w.SetAlwaysOnTop(true)
			w.SetClosable(true)
			w.SetResizable(resizable)
			w.SetMinimumSize(380, 270)
			w.SetSize(420, 310)
			w.Center()
		case ModeExam:
			w.SetFullScreen(false)
			w.SetAlwaysOnTop(true)
			w.SetClosable(true)
			w.SetResizable(resizable)
			w.SetMinimumSize(520, 380)
			w.SetSize(640, 460)
			w.Center()
		case ModeChat, ModeHomeworkSubmit:
			w.SetFullScreen(false)
			w.SetAlwaysOnTop(false)
			w.SetClosable(true)
			w.SetResizable(resizable)
			w.SetMinimumSize(460, 340)
			w.SetSize(560, 420)
			w.Center()
		default: // ModeBar
			w.SetFullScreen(false)
			w.SetAlwaysOnTop(true)
			w.SetClosable(true)
			w.SetResizable(false)
			w.SetMinimumSize(560, 8)
			wa := mygo.Screen.PrimaryDisplay().WorkArea
			if docked {
				w.SetSize(740, 10)
				roundBarRegion(w, 740, 10, 5)
				curX, _ := w.Position()
				if firstSync || prevMode != ModeBar {
					curX = wa.X + (wa.Width-740)/2
				}
				if curX < wa.X {
					curX = wa.X
				}
				if wa.Width > 740 && curX > wa.X+wa.Width-740 {
					curX = wa.X + wa.Width - 740
				}
				w.SetPosition(curX, wa.Y)
			} else {
				h := 92
				if collapsed {
					h = 52
				}
				w.SetSize(740, h)
				roundBarRegion(w, 740, h, 10)
				if firstSync || prevMode != ModeBar {
					a.positionBarTopCenter(w)
				}
			}
		}
	}
	if show {
		w.Show()
	}
	if focus {
		w.Focus()
	}
}

// isPanelMode reports whether mode is a dialog shown in a framed window of its
// own rather than in the frameless floating bar.
func isPanelMode(mode int) bool {
	switch mode {
	case ModeExam, ModeCheckIn, ModeChat, ModeHomeworkSubmit:
		return true
	}
	return false
}

// framedMode reports whether the mode goes in the framed panel window: the
// dialog modes and the windowed broadcast/theatre viewer. The bar, the lock
// screen and the forced full-screen broadcast stay frameless.
func framedMode(mode int, windowed, forced bool) bool {
	if isPanelMode(mode) {
		return true
	}
	return (mode == ModeBroadcast || mode == ModeTheatre) && windowed && !forced
}

// syncPanelWindow shows a dialog mode in a normal framed window (title bar and
// borders) and keeps it sized for the mode. Main thread only.
func (a *App) syncPanelWindow(mode int, show, focus bool) {
	a.mu.Lock()
	pw := a.panelWin
	last := a.lastPanelMode
	a.mu.Unlock()
	if pw == nil {
		pw = mygo.NewWindow(winfit.Apply(mygo.WindowOptions{
			Title:         "矩联电子教室 MatrixClass - 学生端",
			Width:         560,
			Height:        420,
			Frameless:     false,
			AlwaysOnTop:   true,
			SkipTaskbar:   true,
			Content:       ui.View(a.View),
		}))
		pw.OnClose(func(e *mygo.CloseEvent) {
			if a.ExitAuthorized() {
				return
			}
			e.PreventDefault()
			a.OpenMode(ModeBar)
		})
		a.mu.Lock()
		a.panelWin = pw
		a.mu.Unlock()
	}
	a.mu.Lock()
	windowed := a.broadcastWindow
	a.mu.Unlock()
	if last != mode {
		pw.SetFullScreen(false)
		pw.SetClosable(true)
		pw.SetSkipTaskbar(!windowShowsInTaskbar(mode, windowed))
		switch mode {
		case ModeCheckIn:
			pw.SetTitle("课堂电子点名签到")
			pw.SetAlwaysOnTop(true)
			pw.SetMinimumSize(380, 270)
			pw.SetContentSize(420, 310)
		case ModeExam:
			pw.SetTitle("随堂测验")
			pw.SetAlwaysOnTop(true)
			pw.SetMinimumSize(520, 380)
			pw.SetContentSize(640, 460)
		case ModeChat:
			pw.SetTitle("课堂消息")
			pw.SetAlwaysOnTop(false)
			pw.SetMinimumSize(460, 340)
			pw.SetContentSize(560, 420)
		case ModeHomeworkSubmit:
			pw.SetTitle("作业提交")
			pw.SetAlwaysOnTop(false)
			pw.SetMinimumSize(460, 340)
			pw.SetContentSize(560, 420)
		case ModeBroadcast, ModeTheatre:
			title := "屏幕广播"
			if mode == ModeTheatre {
				title = "网络影院"
			}
			pw.SetTitle(title)
			pw.SetAlwaysOnTop(true)
			pw.SetMinimumSize(480, 320)
			pw.SetContentSize(720, 460)
		}
		pw.Center()
		a.mu.Lock()
		a.lastPanelMode = mode
		a.mu.Unlock()
	}
	if show || !pw.IsVisible() {
		pw.Show()
	}
	if focus {
		pw.Focus()
	}
}

// View builds the active student interface (floating bar, broadcast viewer, blackout lock, check-in, exam, or chat/homework).
func (a *App) View(c *ui.Context) {
	a.mu.Lock()
	dark := a.dark
	mode := a.mode
	a.mu.Unlock()

	pal := theme.GetPalette(dark)
	c.SetTheme(theme.Theme(dark))
	if mode == ModeBar {
		c.Root().Background(ui.Transparent)
	} else {
		c.Root().Background(pal.Canvas)
	}
	switch mode {
	case ModeLock:
		a.buildLockView(c, pal)
	case ModeBroadcast, ModeTheatre:
		a.buildBroadcastView(c, pal)
	case ModeExam:
		a.buildExamView(c, pal)
	case ModeCheckIn:
		a.buildCheckInView(c, pal)
	case ModeChat:
		a.buildChatView(c, pal)
	case ModeHomeworkSubmit:
		a.buildHomeworkView(c, pal)
	default:
		a.buildFloatingBarView(c, pal)
	}
}

// Accessors for testing.
func (a *App) Mode() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.mode
}
func (a *App) SetMode(m int)      { a.mode = m }
func (a *App) HandRaised() bool   { return a.handRaised }
func (a *App) ScreenLocked() bool { return a.screenLocked }
