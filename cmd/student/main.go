package main

import (
	"context"
	"flag"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"nexlab/internal/apppaths"
	"nexlab/internal/autostart"
	"nexlab/internal/control"
	"nexlab/internal/exitpass"
	"nexlab/internal/guard"
	"nexlab/internal/logging"
	"nexlab/internal/platform"
	"nexlab/internal/transport"
	"nexlab/internal/ui/demo"
	"nexlab/internal/ui/student"
	"nexlab/internal/ui/winfit"
)

var version = "0.1.0"

func main() {
	demoMode := flag.Bool("demo", false, "run student client with built-in demo data")
	verifyUninstall := flag.Bool("verify-uninstall", false, "verify the student exit password for uninstall")
	verifyUninstallPassword := flag.Bool("verify-uninstall-password", false, "internal: check the password supplied by the uninstaller password dialog")
	storeExitPassword := flag.String("store-exit-password", "", "internal: store a hashed exit password from a temp file (elevated helper)")
	clearExitPassword := flag.Bool("clear-exit-password", false, "internal: clear the stored exit password (elevated helper)")
	channel := flag.String("channel", "1", "classroom numeric channel ID")
	teacherAddr := flag.String("teacher", "", "optional explicit teacher KCP address (host:port)")
	studentID := flag.String("id", "", "student ID (defaults to a stable ID derived from this machine)")
	studentNo := flag.String("no", "", "student number (optional)")
	recvDir := flag.String("recv", "", "received files directory (defaults to Desktop)")
	teacherFP := flag.String("teacher-fingerprint", "", "pin the trusted teacher identity fingerprint (for unattended deployment)")
	bootStart := flag.Bool("autostart", false, "internal: started at logon, wait for the network before connecting")
	watchdog := flag.Bool("watchdog", false, "internal: run the embedded student watchdog (supervises this executable's client)")
	noWatchdog := flag.Bool("no-watchdog", false, "internal: do not start the embedded watchdog (set when the watchdog or Windows service launches the client)")
	serviceCmd := flag.String("service", "", "internal: Windows service control (install, uninstall, stop, run)")
	flag.Parse()
	if *studentID == "" {
		if *demoMode {
			*studentID = "stu-01"
		} else {
			*studentID = defaultStudentID()
		}
	}
	paths := apppaths.Resolve("")
	if *watchdog {
		os.Exit(runWatchdog(paths))
	}
	if *serviceCmd != "" {
		os.Exit(runServiceCommand(*serviceCmd, paths))
	}
	if *storeExitPassword != "" || *clearExitPassword {
		os.Exit(runExitPasswordMaintenance(filepath.Join(paths.DataDir, "student-exit-password.sha256"), *storeExitPassword, *clearExitPassword))
	}
	if *verifyUninstall {
		os.Exit(runUninstallPasswordVerification(exitpass.SecurePath(), filepath.Join(paths.DataDir, "student-exit-password.sha256")))
	}
	if *verifyUninstallPassword {
		os.Exit(runUninstallPasswordCheck(exitpass.SecurePath()))
	}
	appLogger, loggerErr := logging.New(logging.Config{Dir: paths.LogDir, Role: "student"})
	if loggerErr == nil {
		defer appLogger.Close()
		log.SetOutput(appLogger)
		log.SetFlags(0)
	}
	// Touch the guard heartbeat as soon as the client is up: the embedded
	// watchdog (the same executable started with -watchdog, or the Windows
	// service) treats a stale heartbeat as a hung or dead client.
	hbCtx, hbCancel := context.WithCancel(context.Background())
	defer hbCancel()
	guard.StartHeartbeat(hbCtx, guard.DefaultHeartbeatPath(paths.DataDir), guard.DefaultHeartbeatInterval)

	// A student killed or crashed while "禁止上网" was active leaves the
	// Windows system proxy pointing at our local filter. Put the original
	// settings back at startup; if the teacher still wants the block, the
	// policy (including BlockInternet) is re-applied on registration.
	if err := control.RestoreBlockProxy(paths.DataDir); err != nil {
		log.Printf("restore system proxy: %v", err)
	}
	log.Printf("student starting channel=%s id=%s", *channel, *studentID)
	capabilities := platform.Detect()
	log.Printf("platform capabilities: %s", capabilities.Summary())
	log.Printf("platform capabilities detail: %+v", capabilities)

	if !mygo.App.RequestSingleInstanceLock() {
		return
	}
	// The client carries its own watchdog: a hidden "-watchdog" copy of this
	// executable that relaunches it on crash, kill or stale heartbeat. Demo
	// mode, the watchdog itself and clients launched by the Windows service
	// (-no-watchdog, the service supervises) skip it.
	if !*noWatchdog && !*demoMode {
		if startEmbeddedWatchdog(os.Args[1:]) {
			go keepWatchdog(hbCtx, paths.DataDir, time.Now)
		}
	}

	if *recvDir == "" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			desktop := filepath.Join(home, "Desktop")
			if info, statErr := os.Stat(desktop); statErr == nil && info.IsDir() {
				*recvDir = desktop
			}
		}
		if *recvDir == "" {
			*recvDir = "received_files"
		}
	}

	if *bootStart {
		// At logon Wi-Fi association and DHCP can take a while; connecting
		// before the machine has an address only produces a "searching"
		// screen the teacher reads as a broken client.
		ctx, cancel := context.WithTimeout(context.Background(), autostart.DefaultBootWait)
		err := autostart.WaitForNetwork(ctx, autostart.DefaultBootWait, nil)
		cancel()
		if err != nil {
			log.Printf("autostart: 网络未就绪，直接进入搜索状态: %v", err)
		}
	}

	mygo.App.SetName("矩联电子教室 MatrixClass - 学生端")

	if restore := platform.PreferBasicTheme(); restore != nil {
		defer restore()
	}

	var app *student.App
	var cleanup func()

	if *demoMode {
		app = student.New(student.Options{
			Version:          version,
			StudentID:        *studentID,
			StudentNo:        *studentNo,
			Channel:          *channel,
			ExitPasswordPath: filepath.Join(paths.DataDir, "student-exit-password.sha256"),
			Services: student.Services{
				Transport: demo.NewTransport(*channel, 1),
				Media:     demo.NewMedia(),
				Control:   demo.NewControl(),
				Classroom: demo.NewClassroom(),
				Files:     demo.NewFileTransfer(),
				Exam:      demo.NewExam(),
			},
		})
	} else {
		trust := transport.NewFileTrust(filepath.Join(paths.DataDir, "trusted-teacher.txt"))
		if *teacherFP != "" {
			if err := trust.SetPinned(*teacherFP); err != nil {
				log.Fatalf("invalid -teacher-fingerprint: %v", err)
			}
		}
		rt, err := NewRuntimeWithTrust(*channel, *studentID, *studentNo, *teacherAddr, *recvDir, trust)
		if err != nil {
			log.Fatalf("init student runtime: %v", err)
		}
		if !rt.App.InitialSetupRequired() {
			rt.connect()
		}
		app = rt.App
		cleanup = func() { _ = rt.Close() }
	}
	if cleanup != nil {
		defer cleanup()
	}

	mygo.App.WhenReady(func() {
		wa := mygo.Screen.PrimaryDisplay().WorkArea
		barW := 740
		barX := wa.X + (wa.Width-barW)/2
		if barX < wa.X {
			barX = wa.X
		}
		win := mygo.NewWindow(winfit.Apply(mygo.WindowOptions{
			Title:         "矩联电子教室 MatrixClass - 学生端",
			Width:         barW,
			Height:        10, // folded trigger strip; the bar expands on hover
			X:             barX,
			Y:             wa.Y,
			MinWidth:      560,
			MinHeight:     8,
			Frameless:     true,
			Transparent:   true,
			DisableShadow: true,
			SkipTaskbar:   true,
			// Resizing adds WS_THICKFRAME, which on Windows 7 draws the Aero
			// glass frame around the frameless bar.
			DisableResize: true,
			AlwaysOnTop:   true,
			Content:       ui.View(app.View),
		}))
		app.AttachWindow(win)
		app.InstallTray()
		app.EnsureExitPasswordConfigured()
	})

	mygo.App.OnWindowAllClosed(func() {
		if app != nil && !app.ExitAuthorized() {
			app.RequestExit()
			return
		}
		mygo.App.Quit()
	})

	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

// runExitPasswordMaintenance handles the elevated helper flags. It only
// accepts a correctly formatted salted hash and writes to apppaths' protected
// primary location; the temp file is content created by the parent process
// after UAC approval.
func runExitPasswordMaintenance(legacyPath, hashFile string, clear bool) int {
	store := exitpass.New(exitpass.SecurePath(), legacyPath)
	if clear {
		if err := store.ClearDirect(); err != nil {
			log.Printf("clear exit password: %v", err)
			return 1
		}
		return 0
	}
	b, err := os.ReadFile(hashFile)
	if err != nil {
		log.Printf("read exit password hash: %v", err)
		return 1
	}
	hash := strings.TrimSpace(string(b))
	if !exitpass.IsSecureHash(hash) {
		log.Printf("refusing invalid exit password hash")
		return 1
	}
	if err := store.SaveDirect(hash); err != nil {
		log.Printf("store exit password: %v", err)
		return 1
	}
	return 0
}

// uninstallPasswordEnv is how the NSIS uninstaller hands the password typed
// into its password page to the verifier. Using the environment keeps the
// password out of the process command line (visible to other users/tools).
const uninstallPasswordEnv = "MATRIXCLASS_UNINSTALL_PASSWORD"

// runUninstallPasswordCheck verifies the password collected by the Windows
// uninstaller's password dialog. Only the salted PBKDF2 hash in the protected
// location is accepted: a legacy unsalted SHA-256 file is refused instead of
// being verified, so an old downgraded hash cannot be used to bypass the gate.
//
// Exit codes: 0 accepted, 1 wrong password, 2 not configured/unreadable,
// 3 legacy hash that must be upgraded from the student client first.
func runUninstallPasswordCheck(securePath string) int {
	raw := os.Getenv(uninstallPasswordEnv)
	_ = os.Unsetenv(uninstallPasswordEnv)
	if raw == "" {
		log.Printf("uninstall password missing from %s", uninstallPasswordEnv)
		return 2
	}
	store := exitpass.New(securePath, "")
	hash, _, err := store.Load()
	if err != nil {
		log.Printf("load exit password hash: %v", err)
		return 2
	}
	if !exitpass.IsSecureHash(hash) {
		if exitpass.IsSupportedHash(hash) {
			log.Printf("refusing uninstall: exit password hash is a legacy unsalted digest")
			return 3
		}
		return 2
	}
	if ok, legacy := exitpass.Verify(hash, raw); ok && !legacy {
		return 0
	}
	return 1
}

func runUninstallPasswordVerification(securePath, passwordPath string) int {
	app := student.New(student.Options{
		ExitPasswordPath:       passwordPath,
		ExitPasswordSecurePath: securePath,
	})
	if !app.ExitPasswordConfigured() {
		return 2
	}
	mygo.App.SetName("矩联电子教室 MatrixClass - 卸载验证")

	mygo.App.WhenReady(func() {
		win := mygo.NewWindow(winfit.Apply(mygo.WindowOptions{
			Title:       "矩联电子教室 MatrixClass - 卸载验证",
			Width:       420,
			Height:      250,
			SkipTaskbar: true,
			Content:     ui.View(app.View),
		}))
		app.AttachWindow(win)
		win.Hide()
		app.RequestExit()
	})
	mygo.App.OnWindowAllClosed(func() {})
	if err := mygo.App.Run(); err != nil {
		return 2
	}
	if app.ExitAuthorized() {
		return 0
	}
	return 1
}
