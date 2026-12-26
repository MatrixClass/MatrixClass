//go:build windows

package main

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"

	"nexlab/internal/apppaths"
	"nexlab/internal/exitpass"
	"nexlab/internal/guard"
	"nexlab/internal/logging"
)

// The same matrixclass-student.exe is the Windows service host. The service
// runs as LocalSystem, starts the interactive client in the active console
// session at boot and brings it back when it is killed or crashes, so ending
// matrixclass-student.exe from Task Manager does not end the classroom session.
const (
	windowsServiceName        = "MatrixClassStudent"
	windowsServiceDisplayName = "矩联电子教室 MatrixClass 学生端"
	windowsServiceDescription = "矩联电子教室 MatrixClass 学生端守护：在用户桌面启动学生端，并在学生端被结束、崩溃或停止刷新心跳时自动重新拉起。"
)

const (
	// studentServiceSDDL leaves stop/delete/reconfigure to SYSTEM only;
	// Administrators and interactive users may query and start, and
	// Administrators keep WRITE_DAC so the installer's -service uninstall can
	// reset this DACL (reopenServiceACL). This is what makes sc stop /
	// sc delete / sc config / services.msc / Task Manager 服务页 fail with
	// access denied; an administrator who writes their own sdset can still
	// undo it, so it raises the bar instead of blocking one.
	studentServiceSDDL = "D:(A;;CCDCLCSWRPWPDTLOCRSDRCWDWO;;;SY)(A;;CCLCSWRPLOCRRCWD;;;BA)(A;;CCLCSWLOCRRC;;;IU)(A;;CCLCSWLOCRRC;;;SU)"
	// defaultServiceSDDL is the SCM default DACL; stop/uninstall reset to it so
	// the installer's own sc-equivalent calls keep working.
	defaultServiceSDDL = "D:(A;;CCLCSWRPWPDTLOCRRC;;;SY)(A;;CCDCLCSWRPWPDTLOCRSDRCWDWO;;;BA)(A;;CCLCSWLOCRRC;;;IU)(A;;CCLCSWLOCRRC;;;SU)"
)

var (
	advapi32                     = windows.NewLazySystemDLL("advapi32.dll")
	procConvertStringSDToSD      = advapi32.NewProc("ConvertStringSecurityDescriptorToSecurityDescriptorW")
	procSetServiceObjectSecurity = advapi32.NewProc("SetServiceObjectSecurity")
)

func parseSDDL(sddl string) (*windows.SECURITY_DESCRIPTOR, error) {
	p, err := windows.UTF16PtrFromString(sddl)
	if err != nil {
		return nil, err
	}
	var sd *windows.SECURITY_DESCRIPTOR
	ok, _, callErr := procConvertStringSDToSD.Call(uintptr(unsafe.Pointer(p)), 1, uintptr(unsafe.Pointer(&sd)), 0)
	if ok == 0 {
		return nil, fmt.Errorf("解析 SDDL %q 失败: %w", sddl, callErr)
	}
	return sd, nil
}

func freeSD(sd *windows.SECURITY_DESCRIPTOR) {
	if sd != nil {
		_, _ = windows.LocalFree(windows.Handle(unsafe.Pointer(sd)))
	}
}

// setServiceSDDL replaces the service DACL; needs WRITE_DAC (sc sdset uses
// the same call).
func setServiceSDDL(h windows.Handle, sddl string) error {
	sd, err := parseSDDL(sddl)
	if err != nil {
		return err
	}
	defer freeSD(sd)
	ok, _, callErr := procSetServiceObjectSecurity.Call(uintptr(h), windows.DACL_SECURITY_INFORMATION, uintptr(unsafe.Pointer(sd)))
	if ok == 0 {
		return callErr
	}
	return nil
}

// reopenServiceACL restores the default DACL so an elevated installer can
// open the service with stop/delete rights again. The owner (Administrators)
// is implicitly allowed WRITE_DAC, which is all this needs.
func reopenServiceACL() {
	m, err := mgr.Connect()
	if err != nil {
		return
	}
	defer m.Disconnect()
	name, err := windows.UTF16PtrFromString(windowsServiceName)
	if err != nil {
		return
	}
	h, err := windows.OpenService(m.Handle, name, windows.READ_CONTROL|windows.WRITE_DAC)
	if err != nil {
		return
	}
	defer windows.CloseServiceHandle(h)
	_ = setServiceSDDL(h, defaultServiceSDDL)
}

// rehardenServiceACL runs as SYSTEM at service start: it repairs the DACL if
// an administrator loosened it.
func rehardenServiceACL() {
	m, err := mgr.Connect()
	if err != nil {
		return
	}
	defer m.Disconnect()
	name, err := windows.UTF16PtrFromString(windowsServiceName)
	if err != nil {
		return
	}
	h, err := windows.OpenService(m.Handle, name, windows.WRITE_DAC|windows.READ_CONTROL)
	if err != nil {
		log.Printf("service: 打开自身服务句柄失败: %v", err)
		return
	}
	defer windows.CloseServiceHandle(h)
	if err := setServiceSDDL(h, studentServiceSDDL); err != nil {
		log.Printf("service: 加固服务权限失败: %v", err)
	}
}

// detachProcessAttr starts the hidden "-watchdog" copy without a console window
// and outside the client's process group.
func detachProcessAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: windows.CREATE_NEW_PROCESS_GROUP | windows.DETACHED_PROCESS,
	}
}

// runServiceCommand implements "-service install|uninstall|stop|run".
func runServiceCommand(cmd string, paths apppaths.Paths) int {
	switch strings.ToLower(strings.TrimSpace(cmd)) {
	case "install":
		if err := installStudentService(); err != nil {
			log.Printf("service install: %v", err)
			return 1
		}
		return 0
	case "uninstall":
		if err := uninstallStudentService(); err != nil {
			log.Printf("service uninstall: %v", err)
			return 1
		}
		return 0
	case "stop":
		if err := stopStudentService(); err != nil {
			log.Printf("service stop: %v", err)
			return 1
		}
		return 0
	case "run":
		if logger, err := logging.New(logging.Config{Dir: paths.LogDir, Role: "guard"}); err == nil {
			defer logger.Close()
			log.SetOutput(logger)
			log.SetFlags(0)
		}
		if err := svc.Run(windowsServiceName, &studentService{}); err != nil {
			log.Printf("service run: %v", err)
			return 1
		}
		return 0
	default:
		log.Printf("service: 未知的 -service 参数 %q（支持 install / uninstall / stop / run）", cmd)
		return 2
	}
}

// installStudentService registers (or updates) the service to point at this
// executable and starts it. Running it twice is harmless (upgrade path).
func installStudentService() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	binaryPath := syscall.EscapeArg(exe) + " -service run"
	// An installed service has its DACL hardened; reset it so this upgrade can
	// open the service with stop/config rights.
	reopenServiceACL()
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("连接服务管理器失败: %w", err)
	}
	defer m.Disconnect()

	s, err := m.OpenService(windowsServiceName)
	if err != nil {
		s, err = m.CreateService(windowsServiceName, exe, mgr.Config{
			DisplayName: windowsServiceDisplayName,
			Description: windowsServiceDescription,
			StartType:   mgr.StartAutomatic,
			ServiceType: windows.SERVICE_WIN32_OWN_PROCESS,
		}, "-service", "run")
		if err != nil {
			return fmt.Errorf("创建服务失败: %w", err)
		}
	}
	defer s.Close()

	// Keep BinaryPathName/DisplayName/Description current after an upgrade.
	cfg, err := s.Config()
	if err != nil {
		return fmt.Errorf("读取服务配置失败: %w", err)
	}
	cfg.BinaryPathName = binaryPath
	cfg.DisplayName = windowsServiceDisplayName
	cfg.Description = windowsServiceDescription
	cfg.StartType = mgr.StartAutomatic
	if err := s.UpdateConfig(cfg); err != nil {
		return fmt.Errorf("更新服务配置失败: %w", err)
	}
	// If the service dies (bug, taskkill /svc by an administrator), Windows
	// restarts it on its own.
	_ = s.SetRecoveryActions([]mgr.RecoveryAction{
		{Type: mgr.ServiceRestart, Delay: 5 * time.Second},
		{Type: mgr.ServiceRestart, Delay: 5 * time.Second},
	}, 86400)
	// Stop/delete/reconfigure are left to SYSTEM only (see studentServiceSDDL).
	if err := setServiceSDDL(s.Handle, studentServiceSDDL); err != nil {
		log.Printf("service: 加固服务权限失败: %v", err)
	}
	if err := s.Start(); err != nil && !errors.Is(err, windows.ERROR_SERVICE_ALREADY_RUNNING) {
		return fmt.Errorf("启动服务失败: %w", err)
	}
	return nil
}

// uninstallStudentService stops the service (which ends the client it started)
// and removes it from the service database.
func uninstallStudentService() error {
	reopenServiceACL()
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("连接服务管理器失败: %w", err)
	}
	defer m.Disconnect()
	s, err := m.OpenService(windowsServiceName)
	if err != nil {
		if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
			return nil
		}
		return fmt.Errorf("打开服务失败: %w", err)
	}
	defer s.Close()
	_, _ = s.Control(svc.Stop)
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		st, err := s.Query()
		if err != nil || st.State == svc.Stopped {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if err := s.Delete(); err != nil && !errors.Is(err, windows.ERROR_SERVICE_MARKED_FOR_DELETE) {
		return fmt.Errorf("删除服务失败: %w", err)
	}
	return nil
}

func stopStudentService() error {
	reopenServiceACL()
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("连接服务管理器失败: %w", err)
	}
	defer m.Disconnect()
	s, err := m.OpenService(windowsServiceName)
	if err != nil {
		if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
			return nil
		}
		return fmt.Errorf("打开服务失败: %w", err)
	}
	defer s.Close()
	_, _ = s.Control(svc.Stop)
	return nil
}

type studentService struct{}

type serviceSupervisor struct {
	stopOnce   sync.Once
	stopCh     chan struct{}
	doneCh     chan struct{}
	mu         sync.Mutex
	child      windows.Handle
	childPID   uint32
	heartbeats []string // where the supervised client may refresh its guard heartbeat
}

func newServiceSupervisor() *serviceSupervisor {
	return &serviceSupervisor{stopCh: make(chan struct{}), doneCh: make(chan struct{})}
}

// childProcessID is the supervised client pid; the exit-password pipe only
// accepts requests from this process.
func (s *serviceSupervisor) childProcessID() uint32 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.childPID
}
func (s *serviceSupervisor) start() { go s.loop() }

func (s *serviceSupervisor) stop() {
	s.stopOnce.Do(func() { close(s.stopCh) })
	<-s.doneCh
}

func (s *studentService) Execute(args []string, r <-chan svc.ChangeRequest, changes chan<- svc.Status) (bool, uint32) {
	changes <- svc.Status{State: svc.StartPending}
	rehardenServiceACL()
	sup := newServiceSupervisor()
	go exitpass.ServeAdminPipe(exitpass.New(exitpass.SecurePath(), ""), sup.childProcessID)
	sup.start()
	changes <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown | svc.AcceptSessionChange}
	for c := range r {
		switch c.Cmd {
		case svc.Interrogate:
			changes <- c.CurrentStatus
		case svc.SessionChange:
			sup.followConsoleSession(c.EventType)
		case svc.Stop, svc.Shutdown:
			changes <- svc.Status{State: svc.StopPending}
			sup.stop()
			return false, 0
		}
	}
	sup.stop()
	return false, 0
}

// followConsoleSession restarts the client in the session that just became the
// console session. Without it, 切换用户 (Win+L, another account) leaves the
// client running in the old, hidden session while the new desktop is free.
func (s *serviceSupervisor) followConsoleSession(eventType uint32) {
	if eventType != windows.WTS_CONSOLE_CONNECT && eventType != windows.WTS_SESSION_LOGON {
		return
	}
	active := windows.WTSGetActiveConsoleSessionId()
	s.mu.Lock()
	h, pid := s.child, s.childPID
	s.mu.Unlock()
	if h == 0 {
		return
	}
	var sid uint32
	if err := windows.ProcessIdToSessionId(pid, &sid); err != nil || sid == active {
		return
	}
	log.Printf("service: 控制台会话已切换到 %d（学生端在会话 %d），重新拉起学生端", active, sid)
	_ = windows.TerminateProcess(h, 1)
}

// heartbeatCandidates lists where the client may refresh its guard heartbeat:
// its data dir is the exe folder when the user can write there, otherwise
// %AppData%\MatrixClass (apppaths.Resolve). The service runs as SYSTEM and
// cannot resolve the logged-on user's folders itself.
func heartbeatCandidates(profileDir string) []string {
	var out []string
	if exe, err := os.Executable(); err == nil {
		out = append(out, guard.DefaultHeartbeatPath(filepath.Dir(exe)))
	}
	if profileDir != "" {
		out = append(out, guard.DefaultHeartbeatPath(filepath.Join(profileDir, "AppData", "Roaming", "MatrixClass")))
	}
	return out
}

// heartbeatAlive reports whether the client still refreshes any heartbeat file.
func heartbeatAlive(paths []string, now time.Time, staleAfter time.Duration) bool {
	for _, p := range paths {
		if guard.HeartbeatFresh(p, now, staleAfter) {
			return true
		}
	}
	return false
}

// loop launches the interactive client when none is running (session owned by
// this service) and relaunches it after a crash or kill. A clean exit after
// the exit password pauses the loop until the service is restarted (reboot),
// so the teacher's exit password still works.
func (s *serviceSupervisor) loop() {
	defer close(s.doneCh)
	const authorizedExitAfter = 3 * time.Second

	var (
		child      windows.Handle
		launchedAt time.Time
		backoff    = 2 * time.Second
		authorized bool
	)
	dropChild := func() {
		if child == 0 {
			return
		}
		s.mu.Lock()
		s.child = 0
		s.childPID = 0
		s.mu.Unlock()
		windows.CloseHandle(child)
		child = 0
	}
	killChild := func() {
		if child == 0 {
			return
		}
		s.mu.Lock()
		s.child = 0
		s.childPID = 0
		s.mu.Unlock()
		_ = windows.TerminateProcess(child, 1)
		windows.CloseHandle(child)
		child = 0
	}
	defer killChild()

	for {
		select {
		case <-s.stopCh:
			return
		default:
		}

		if child == 0 {
			if authorized {
				// Exit password was used: keep quiet until the service is
				// restarted by a reboot or by an administrator.
				if !sleepOrStop(s.stopCh, 30*time.Second) {
					return
				}
				continue
			}
			h, pid, profileDir, err := launchStudentInConsoleSession()
			if err != nil {
				// Nobody logged on yet, the session is switching, or the
				// desktop is not ready: try again shortly.
				log.Printf("service: 暂未能在交互式会话启动学生端（稍后重试）: %v", err)
				if !sleepOrStop(s.stopCh, 3*time.Second) {
					return
				}
				continue
			}
			child = h
			launchedAt = time.Now()
			s.mu.Lock()
			s.child = h
			s.childPID = pid
			s.heartbeats = heartbeatCandidates(profileDir)
			s.mu.Unlock()
			log.Printf("service: 已在用户会话启动学生端 pid=%d", pid)
			continue
		}

		event, err := windows.WaitForSingleObject(child, 1000)
		if err != nil {
			log.Printf("service: 等待学生端进程失败: %v", err)
			dropChild()
			continue
		}
		if event == uint32(windows.WAIT_TIMEOUT) {
			// A suspended or frozen client is still alive: restart it once its
			// heartbeat goes stale, the same rule the embedded watchdog uses.
			if time.Since(launchedAt) >= guard.DefaultStaleAfter {
				s.mu.Lock()
				hbs := s.heartbeats
				s.mu.Unlock()
				if len(hbs) > 0 && !heartbeatAlive(hbs, time.Now(), guard.DefaultStaleAfter) {
					log.Printf("service: 学生端心跳已失效（被挂起或卡死），结束进程后重新拉起")
					killChild()
				}
			}
			continue
		}
		var code uint32
		_ = windows.GetExitCodeProcess(child, &code)
		dropChild()
		lifetime := time.Since(launchedAt)
		switch {
		case code == 0 && lifetime >= authorizedExitAfter:
			authorized = true
			log.Printf("service: 学生端以退出密码正常退出（运行 %s），本次开机内不再自动拉起", lifetime.Round(time.Second))
		case code == 0:
			// Another instance already holds the single-instance lock; do not
			// fight with it.
			log.Printf("service: 已有学生端实例在运行（%s），稍后重试", lifetime.Round(time.Second))
			if !sleepOrStop(s.stopCh, 10*time.Second) {
				return
			}
		default:
			if lifetime >= time.Minute {
				backoff = 2 * time.Second
			}
			log.Printf("service: 学生端已退出（exit=%d，运行 %s），%s 后重新拉起", code, lifetime.Round(time.Second), backoff)
			if !sleepOrStop(s.stopCh, backoff) {
				return
			}
			if backoff < 30*time.Second {
				backoff *= 2
			}
		}
	}
}

func sleepOrStop(stopCh <-chan struct{}, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-stopCh:
		return false
	case <-t.C:
		return true
	}
}

// launchStudentInConsoleSession starts this executable in the active console
// session under the logged-on user's ordinary (filtered) token with
// "-autostart -no-watchdog": the service (not the in-session watchdog)
// supervises this launch. Privileged work (exit-password storage) is done by
// the service itself, so the client stays a normal user like its UI peers.
func launchStudentInConsoleSession() (windows.Handle, uint32, string, error) {
	self, err := os.Executable()
	if err != nil {
		return 0, 0, "", err
	}
	sessionID := windows.WTSGetActiveConsoleSessionId()
	if sessionID == 0xFFFFFFFF {
		return 0, 0, "", errors.New("没有活动的控制台会话")
	}
	primary, err := consoleUserToken(sessionID)
	if err != nil {
		return 0, 0, "", err
	}
	defer primary.Close()
	profileDir, _ := primary.GetUserProfileDirectory()
	var env *uint16
	if err := windows.CreateEnvironmentBlock(&env, primary, false); err != nil {
		env = nil
	} else {
		defer windows.DestroyEnvironmentBlock(env)
	}

	cmdLine, err := windows.UTF16PtrFromString(syscall.EscapeArg(self) + " -autostart -no-watchdog")
	if err != nil {
		return 0, 0, "", err
	}
	desktop, err := windows.UTF16PtrFromString(`winsta0\default`)
	if err != nil {
		return 0, 0, "", err
	}
	si := windows.StartupInfo{
		Cb:      uint32(unsafe.Sizeof(windows.StartupInfo{})),
		Desktop: desktop,
	}
	var pi windows.ProcessInformation
	flags := uint32(windows.CREATE_UNICODE_ENVIRONMENT | windows.CREATE_NEW_PROCESS_GROUP)
	if err := windows.CreateProcessAsUser(primary, nil, cmdLine, nil, nil, false, flags, env, nil, &si, &pi); err != nil {
		return 0, 0, "", fmt.Errorf("CreateProcessAsUser: %w", err)
	}
	windows.CloseHandle(pi.Thread)
	return pi.Process, pi.ProcessId, profileDir, nil
}

// consoleUserToken returns a primary token for the logged-on user's desktop
// shell (explorer.exe). WTSQueryUserToken hands back the full administrator
// token when UAC is on; explorer's token is the filtered ordinary-user one.
func consoleUserToken(sessionID uint32) (windows.Token, error) {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err == nil {
		defer windows.CloseHandle(snap)
		var entry windows.ProcessEntry32
		entry.Size = uint32(unsafe.Sizeof(entry))
		for err = windows.Process32First(snap, &entry); err == nil; err = windows.Process32Next(snap, &entry) {
			if syscall.UTF16ToString(entry.ExeFile[:]) != "explorer.exe" {
				continue
			}
			var sid uint32
			if err := windows.ProcessIdToSessionId(entry.ProcessID, &sid); err != nil || sid != sessionID {
				continue
			}
			if tok, err := processPrimaryToken(entry.ProcessID); err == nil {
				return tok, nil
			}
		}
	}
	var userToken windows.Token
	if err := windows.WTSQueryUserToken(sessionID, &userToken); err != nil {
		return 0, fmt.Errorf("WTSQueryUserToken(session %d): %w", sessionID, err)
	}
	defer userToken.Close()
	var primary windows.Token
	if err := windows.DuplicateTokenEx(userToken, windows.MAXIMUM_ALLOWED, nil, windows.SecurityImpersonation, windows.TokenPrimary, &primary); err != nil {
		return 0, fmt.Errorf("DuplicateTokenEx: %w", err)
	}
	return primary, nil
}

func processPrimaryToken(pid uint32) (windows.Token, error) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return 0, err
	}
	defer windows.CloseHandle(h)
	var tok windows.Token
	if err := windows.OpenProcessToken(h, windows.TOKEN_DUPLICATE|windows.TOKEN_QUERY, &tok); err != nil {
		return 0, err
	}
	defer tok.Close()
	var primary windows.Token
	if err := windows.DuplicateTokenEx(tok, windows.MAXIMUM_ALLOWED, nil, windows.SecurityImpersonation, windows.TokenPrimary, &primary); err != nil {
		return 0, err
	}
	return primary, nil
}
