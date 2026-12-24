package main

import (
	"context"
	"errors"
	"log"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"

	"nexlab/internal/apppaths"
	"nexlab/internal/classroom"
	"nexlab/internal/control"
	"nexlab/internal/core"
	"nexlab/internal/exam"
	"nexlab/internal/exitpass"
	"nexlab/internal/filetransfer"
	"nexlab/internal/media"
	"nexlab/internal/remoteexec"
	"nexlab/internal/transport"
	"nexlab/internal/ui/student"
)

type Runtime struct {
	App       *student.App
	Transport *transport.Manager
	Media     *media.Manager
	Control   *control.Manager
	Classroom *classroom.Service
	Files     *filetransfer.Service
	Exam      *exam.Service
	Remote    *remoteexec.Service
	// DataDir is the per-user MatrixClass data dir (guard config lives in
	// <DataDir>/guard). Empty in bare test runtimes, where guard sync is skipped.
	DataDir string

	studentID      string
	studentNo      string
	machineName    string
	connectMu      sync.Mutex
	stopConnect    context.CancelFunc
	startMu        sync.Mutex
	theatreMu      sync.Mutex
	theatreSession string
	theatreURL     string
	closeTheatre   func()

	streamMu        sync.Mutex
	monitorStop     context.CancelFunc
	remoteStop      context.CancelFunc
	demoStop        context.CancelFunc
	demoActive      bool
	monitorCfg      monitorStreamConfig
	ctx             context.Context
	lifecycleCtx    context.Context
	bcastDecodeCh   chan []byte
	remoteMu        sync.Mutex
	remoteTasks     map[string]remoteexec.CommandTask
	lifecycleMu     sync.Mutex
	lifecycleStop   context.CancelFunc
	lifecycleWG     sync.WaitGroup
	lifecycleClosed bool
	closeOnce       sync.Once
	closeErr        error
	started         bool
}

type monitorStreamConfig struct {
	maxW    int
	maxH    int
	fps     int
	quality int
}

type videoStreamPacket struct {
	Kind string `json:"kind"`
	Data []byte `json:"data"`
}

func NewRuntime(channel, studentID, studentNo, teacherAddr, recvDir string) (*Runtime, error) {
	return NewRuntimeWithTrust(channel, studentID, studentNo, teacherAddr, recvDir, nil)
}

// NewRuntimeWithTrust builds a student runtime that only accepts teachers
// verified by trust; nil keeps the legacy unauthenticated protocol.
func NewRuntimeWithTrust(channel, studentID, studentNo, teacherAddr, recvDir string, trust *transport.FileTrust) (*Runtime, error) {
	var runtimeRef *Runtime
	host, _ := os.Hostname()
	if host == "" {
		host = "LAB-PC"
	}
	var opts []transport.ManagerOption
	if teacherAddr != "" {
		opts = append(opts, transport.WithTeacherAddr(teacherAddr))
	}
	if trust != nil {
		opts = append(opts, transport.WithTeacherTrust(trust))
	}
	tr := transport.NewManager(opts...)
	md, err := media.NewManager(media.ManagerOptions{PreferH264MFT: false})
	if err != nil {
		return nil, err
	}
	ctrl := control.NewManager(control.ManagerOptions{
		EnforceOnApply: true,
		// Auto-unlock if the teacher disappears (crash / network loss) so a
		// student machine is never left locked with no way out.
		Lock: control.LockOptions{
			DisconnectTimeout: 60 * time.Second,
		},
	})
	cr := classroom.NewService()
	ex := exam.NewService()
	remote := remoteexec.NewService()
	var appRef *student.App
	ft := filetransfer.NewService(filetransfer.Config{
		Role:       filetransfer.RoleStudent,
		ReceiveDir: recvDir,
		ArchiveDir: recvDir,
		OnProgress: func(task core.TransferTask) {
			if appRef != nil {
				if task.Direction == core.TransferSend {
					appRef.RecordIncomingFile(task)
					return
				}
				if task.Status == "completed" {
					appRef.SetStatusNote("文件传输完成: " + task.FileName)
				} else {
					appRef.Invalidate()
				}
			}
		},
		OnAutoOpen: func(path string) {
			_ = mygo.Shell.OpenPath(path)
		},
		SessionLookup: func(_ string) (core.Session, bool) {
			for _, s := range tr.Sessions() {
				return s, true
			}
			return nil, false
		},
	})

	app := student.New(student.Options{
		Version:                version,
		StudentID:              studentID,
		StudentNo:              studentNo,
		MachineName:            host,
		Channel:                channel,
		ExitPasswordPath:       filepath.Join(apppaths.Resolve("").DataDir, "student-exit-password.sha256"),
		ExitPasswordSecurePath: exitpass.SecurePath(),
		ChannelPath:            filepath.Join(apppaths.Resolve("").DataDir, "student-channel-id"),
		NetworkConfigPath:      filepath.Join(apppaths.Resolve("").DataDir, "student-network.json"),
		Trust:                  trust,
		FocusGuard:             control.NewFocusGuard(),
		OnNetworkConfigComplete: func(cfg transport.NetworkConfig) {
			tr.SetNetworkConfig(cfg)
			if runtimeRef != nil {
				runtimeRef.connect()
			}
		},
		OnSetupComplete: func(string) {
			if runtimeRef != nil {
				runtimeRef.connect()
			}
		},
		Services: student.Services{
			Transport: tr,
			Media:     md,
			Control:   ctrl,
			Classroom: cr,
			Files:     ft,
			Exam:      ex,
		},
	})
	appRef = app
	tr.SetNetworkConfig(app.NetworkConfig())
	tr.OnConnectionState(func(connected bool, reason string) {
		if connected {
			app.SetConnectionState(true, "")
			return
		}
		app.SetConnectionState(false, reason)
		if runtimeRef != nil {
			runtimeRef.stopTheatreRelay()
		}
	})
	ctrl.Lock().SetOnStateChange(func(st control.LockState) {
		// Keep the lock UI in sync with lock state changes made by the control
		// layer itself. This callback runs while the controller holds its lock,
		// so it must only update UI state (never call back into the controller).
		if st.Locked {
			if st.LockReason == control.LockReasonDisconnect {
				app.ApplyControllerLock(true, st.Message, true)
				app.SetStatusNote("与教师机的连接已断开，屏幕已锁定")
			}
			return
		}
		switch st.UnlockReason {
		case control.UnlockReasonDisconnectTimeout:
			app.ApplyControllerLock(false, "", false)
			app.SetStatusNote("与教师端失去连接，屏幕已自动解锁")
		case control.UnlockReasonConnectionRestored:
			app.ApplyControllerLock(false, "", false)
			app.SetStatusNote("已恢复与教师机的连接，屏幕已解锁")
		case control.UnlockReasonDisconnectLockDisabled:
			app.ApplyControllerLock(false, "", false)
			app.SetStatusNote("教师已关闭断线锁屏，屏幕已解锁")
		case control.UnlockReasonEmergencyPassword:
			app.ApplyControllerLock(false, "", false)
		}
	})

	rt := &Runtime{
		App:           app,
		Transport:     tr,
		Media:         md,
		Control:       ctrl,
		Classroom:     cr,
		Files:         ft,
		Exam:          ex,
		Remote:        remote,
		DataDir:       apppaths.Resolve("").DataDir,
		studentID:     studentID,
		studentNo:     studentNo,
		machineName:   host,
		ctx:           context.Background(),
		bcastDecodeCh: make(chan []byte, 16),
		remoteTasks:   make(map[string]remoteexec.CommandTask),
	}
	runtimeRef = rt
	rt.lifecycleCtx, rt.lifecycleStop = context.WithCancel(context.Background())
	rt.wireHandlers()
	rt.lifecycleWG.Add(1)
	go func() {
		defer rt.lifecycleWG.Done()
		rt.broadcastDecodeLoop()
	}()
	return rt, nil
}

func localPrimaryMAC() string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return ""
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		if len(iface.HardwareAddr) > 0 {
			return iface.HardwareAddr.String()
		}
	}
	return ""
}

// defaultStudentID returns an ID that is unique per machine and stable across
// restarts, so several students never collide on the teacher side.
func defaultStudentID() string {
	if mac := localPrimaryMAC(); mac != "" {
		return "stu-" + strings.ToLower(strings.ReplaceAll(mac, ":", ""))
	}
	host, _ := os.Hostname()
	host = strings.TrimSpace(host)
	if host == "" {
		host = "pc"
	}
	return "stu-" + strings.ToLower(host)
}

func (rt *Runtime) goLifecycle(task func(context.Context)) bool {
	rt.lifecycleMu.Lock()
	if rt.lifecycleClosed || rt.lifecycleCtx == nil {
		rt.lifecycleMu.Unlock()
		return false
	}
	ctx := rt.lifecycleCtx
	rt.lifecycleWG.Add(1)
	rt.lifecycleMu.Unlock()
	go func() {
		defer rt.lifecycleWG.Done()
		task(ctx)
	}()
	return true
}

func (rt *Runtime) connect() {
	rt.connectMu.Lock()
	defer rt.connectMu.Unlock()
	if rt.stopConnect != nil {
		rt.stopConnect()
	}
	ctx, cancel := context.WithCancel(rt.lifecycleCtx)
	rt.stopConnect = cancel
	rt.App.SetConnectionState(false, "正在搜索同频道教师端…")
	rt.goLifecycle(func(context.Context) {
		for ctx.Err() == nil {
			if err := rt.Start(ctx); err == nil || ctx.Err() != nil {
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(2 * time.Second):
			}
		}
	})
}

func (rt *Runtime) Start(ctx context.Context) error {
	rt.startMu.Lock()
	defer rt.startMu.Unlock()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if !rt.started {
		if _, err := rt.Control.Start(rt.lifecycleCtx); err != nil {
			return err
		}
		if _, err := rt.Control.StartDomainProxy(core.ClassroomProxyAddr); err != nil {
			log.Printf("课堂网站代理未启动: %v", err)
		}
		rt.started = true
	}
	return rt.Transport.ReconnectStudent(ctx, rt.App.Channel())
}

func joinRuntimeCloseErrors(errs ...error) error {
	return errors.Join(errs...)
}

func (rt *Runtime) Close() error {
	rt.closeOnce.Do(func() {
		rt.lifecycleMu.Lock()
		rt.lifecycleClosed = true
		rt.lifecycleMu.Unlock()
		if rt.lifecycleStop != nil {
			rt.lifecycleStop()
		}
		rt.stopMonitorStream()
		rt.stopRemoteStream()
		rt.stopDemoStream()
		rt.remoteMu.Lock()
		for id, task := range rt.remoteTasks {
			if task.Cancel != nil {
				task.Cancel()
			}
			delete(rt.remoteTasks, id)
		}
		rt.remoteMu.Unlock()
		var closeErrs []error
		if rt.Transport != nil {
			closeErrs = append(closeErrs, rt.Transport.Close())
		}
		rt.lifecycleWG.Wait()
		rt.stopTheatreRelay()

		if rt.Media != nil {
			closeErrs = append(closeErrs, rt.Media.Close())
		}
		if rt.Control != nil {
			closeErrs = append(closeErrs, rt.Control.Close())
		}
		rt.closeErr = joinRuntimeCloseErrors(closeErrs...)
	})
	return rt.closeErr
}
