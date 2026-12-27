package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"nexlab/internal/control"
	"nexlab/internal/core"
	"nexlab/internal/exam"
	"nexlab/internal/filetransfer"
	"nexlab/internal/media"
	"nexlab/internal/protocol"
	"nexlab/internal/store"
	"nexlab/internal/transport"
	"nexlab/internal/ui/student"
)

func requireDesktopCapture(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "linux" && os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		t.Skip("desktop capture integration test requires a Linux display session")
	}
}

func freeUDPAddr(t *testing.T) string {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("freeUDPAddr: %v", err)
	}
	addr := pc.LocalAddr().String()
	_ = pc.Close()
	return addr
}

func waitForTeacherCondition(t *testing.T, timeout time.Duration, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for {
		if condition() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("condition not met within %s", timeout)
		}
		<-ticker.C
	}
}

func TestSignedActiveDiscoveryPopulatesTeacherRoster(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	identity, err := transport.GenerateTeacherIdentity()
	if err != nil {
		t.Fatal(err)
	}
	teacher, err := NewRuntimeWithStore("7", "teacher-local", "教师端", t.TempDir(), nil, false, nil, identity)
	if err != nil {
		t.Fatal(err)
	}
	defer teacher.Close()
	defer teacher.App.Close()
	addr := freeUDPAddr(t)
	if err := teacher.Transport.StartTeacher(ctx, addr, protocol.DiscoveryBeacon{Channel: "7", TeacherID: "teacher-local"}); err != nil {
		t.Fatal(err)
	}
	trust := transport.NewFileTrust(filepath.Join(t.TempDir(), "trusted-teacher.txt"))
	discovery, err := net.ResolveUDPAddr("udp4", freeUDPAddr(t))
	if err != nil {
		t.Fatal(err)
	}
	client := transport.NewManager(transport.WithTeacherTrust(trust), transport.WithDiscoveryConfig(transport.DiscoveryConfig{Port: discovery.Port, ProbeAddr: addr}))
	defer client.Close()
	client.OnSession(func(session core.Session) {
		env, err := protocol.NewEnvelope(protocol.MsgStudentRegister, "stu-test", core.StudentInfo{ID: "stu-test", Channel: "7"})
		if err != nil {
			t.Fatal(err)
		}
		env.Channel = "7"
		if err := session.SendEnvelope(env); err != nil {
			t.Fatal(err)
		}
	})
	if err := client.StartStudent(ctx, "7"); err != nil {
		t.Fatal(err)
	}
	waitForTeacherCondition(t, 2*time.Second, func() bool {
		device, ok := teacher.Classroom.GetStudent("stu-test")
		return ok && device.Status == core.StatusOnline
	})
	if trust.Pinned() != "" {
		t.Fatal("session-only teacher was pinned")
	}
}

func TestEndToEndTeacherStudentKCPIntegration(t *testing.T) {
	requireDesktopCapture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	teacherAddr := freeUDPAddr(t)
	mcastAddr := freeUDPAddr(t)

	trRuntime, err := NewRuntime("Lab-E2E", "teacher-e2e", "教师端", t.TempDir())
	if err != nil {
		t.Fatalf("NewRuntime teacher failed: %v", err)
	}
	defer trRuntime.Close()

	if err := trRuntime.Start(ctx, teacherAddr, "教师端"); err != nil {
		t.Fatalf("teacher Start failed: %v", err)
	}

	// Build a student node connecting directly via KCP to teacherAddr
	stTransport := transport.NewManager(
		transport.WithTeacherAddr(teacherAddr),
		transport.WithMulticastListenAddr(mcastAddr),
	)
	defer stTransport.Close()

	stMedia, err := media.NewManager(media.ManagerOptions{})
	if err != nil {
		t.Fatalf("student media init: %v", err)
	}
	stControl := control.NewManager(control.ManagerOptions{})
	defer stControl.Close()
	stExam := exam.NewService()
	stApp := student.New(student.Options{
		StudentID: "stu-e2e-1",
		StudentNo: "202688",
		Channel:   "Lab-E2E",
		Services: student.Services{
			Transport: stTransport,
			Media:     stMedia,
			Control:   stControl,
			Exam:      stExam,
		},
	})

	stTransport.OnSession(func(sess core.Session) {
		env, _ := protocol.NewEnvelope(protocol.MsgStudentRegister, "stu-e2e-1", core.StudentInfo{
			ID:          "stu-e2e-1",
			StudentNo:   "202688",
			MachineName: "PC-88",
			Channel:     "Lab-E2E",
		})
		_ = sess.SendEnvelope(env)
	})

	stTransport.OnEnvelope(func(_ core.Session, env protocol.Envelope) {
		switch env.Type {
		case protocol.MsgBroadcastStart:
			var cfg core.BroadcastConfig
			_ = json.Unmarshal(env.Payload, &cfg)
			stApp.StartBroadcast(cfg.Mode == core.BroadcastWindowed)
		case protocol.MsgBroadcastStop:
			stApp.ShowFloatingBar()
		case protocol.MsgScreenLock:
			var req struct {
				Locked  bool   `json:"locked"`
				Message string `json:"message"`
			}
			if json.Unmarshal(env.Payload, &req) == nil {
				stApp.SetLocked(req.Locked, req.Message)
			}
		case protocol.MsgExamPublish:
			var p core.ExamPaper
			if json.Unmarshal(env.Payload, &p) == nil {
				stExam.PublishPaper(p)
			}
		}
	})

	if err := stTransport.StartStudent(ctx, "Lab-E2E"); err != nil {
		t.Fatalf("student StartStudent failed: %v", err)
	}

	// Wait for teacher roster to receive student registration over KCP
	waitForTeacherCondition(t, 4*time.Second, func() bool {
		return len(trRuntime.Classroom.ListStudents()) > 0
	})

	// Teacher locks student screen over KCP
	trRuntime.App.ToggleScreenLock()
	waitForTeacherCondition(t, 3*time.Second, stApp.ScreenLocked)

	// Teacher publishes exam -> student answers -> teacher grades
	paper := core.ExamPaper{
		ID:    "e2e-quiz",
		Title: "E2E KCP Quiz",
		Questions: []core.ExamQuestion{
			{ID: "q1", Kind: core.QuestionSingle, Prompt: "1+1=?", Options: []string{"1", "2"}, Answer: []string{"2"}, Points: 100},
		},
	}
	trRuntime.Exam.PublishPaper(paper)
	env, _ := protocol.NewEnvelope(protocol.MsgExamPublish, "teacher-e2e", paper)
	_ = trRuntime.Transport.BroadcastControl(env, nil)

	waitForTeacherCondition(t, 3*time.Second, func() bool {
		return stExam.GetActivePaper() != nil
	})
	sub := stExam.SubmitAnswer(core.ExamSubmission{
		PaperID:   "e2e-quiz",
		StudentID: "stu-e2e-1",
		Answers:   map[string][]string{"q1": {"2"}},
	})
	subEnv, _ := protocol.NewEnvelope(protocol.MsgExamAnswer, "stu-e2e-1", sub)
	_ = stTransport.BroadcastControl(subEnv, nil)

	waitForTeacherCondition(t, 3*time.Second, func() bool {
		return trRuntime.Exam.ComputeStats("e2e-quiz").TotalSubmitted > 0
	})
	stats := trRuntime.Exam.ComputeStats("e2e-quiz")
	if stats.TotalSubmitted != 1 || stats.AverageScore != 100 {
		t.Fatalf("unexpected teacher exam stats: %+v", stats)
	}

	// Media capture + encode + decode smoke test
	frame, err := trRuntime.Media.CaptureScreen()
	if err != nil {
		t.Fatalf("teacher CaptureScreen failed: %v", err)
	}
	pkt, err := trRuntime.Media.EncodeFrame(frame, 75)
	if err != nil {
		t.Fatalf("teacher EncodeFrame failed: %v", err)
	}
	decoded, err := stMedia.DecodeFrame(pkt)
	if err != nil || decoded.Width != frame.Width || decoded.Height != frame.Height {
		t.Fatalf("student DecodeFrame failed: err=%v decoded=%+v", err, decoded)
	}

	// Monitor frame round-trip from student to teacher over KCP
	monFrame, err := stMedia.CaptureScreenMax(320, 180)
	if err != nil {
		t.Fatalf("student CaptureScreenMax failed: %v", err)
	}
	monBytes, err := stMedia.EncodeFrame(monFrame, 70)
	if err != nil {
		t.Fatalf("student EncodeFrame failed: %v", err)
	}
	monEnv, err := protocol.NewEnvelope(protocol.MsgVideoFrame, "stu-e2e-1", videoStreamPacket{
		Kind: "monitor",
		Data: monBytes,
	})
	if err != nil {
		t.Fatalf("NewEnvelope MsgVideoFrame failed: %v", err)
	}
	if err := stTransport.BroadcastControl(monEnv, nil); err != nil {
		t.Fatalf("BroadcastControl MsgVideoFrame failed: %v", err)
	}

	// File distribution over real KCP StreamFile
	srcDir := t.TempDir()
	dstDir := t.TempDir()
	srcFile := filepath.Join(srcDir, "lab_handout.txt")
	fileBytes := []byte("NexLab KCP real file transfer verification payload\n")
	if err := os.WriteFile(srcFile, fileBytes, 0o644); err != nil {
		t.Fatalf("write srcFile: %v", err)
	}
	stFiles := filetransfer.NewService(filetransfer.Config{
		ReceiveDir: dstDir,
		ArchiveDir: dstDir,
	})
	stSess := stTransport.Sessions()[0]
	stFiles.SetTeacherSession(stSess)
	go func() {
		type accepter interface {
			AcceptStream() (protocol.StreamKind, io.ReadWriteCloser, error)
		}
		ac, ok := stSess.(accepter)
		if !ok {
			return
		}
		for {
			kind, stream, err := ac.AcceptStream()
			if err != nil {
				return
			}
			if kind == protocol.StreamFile {
				go func() { _ = stFiles.HandleStream(ctx, stream) }()
			} else {
				_ = stream.Close()
			}
		}
	}()

	task, err := trRuntime.Files.DistributeFile(ctx, srcFile, "", []string{"stu-e2e-1"}, false)
	if err != nil {
		t.Fatalf("DistributeFile over KCP failed: %v", err)
	}
	if task.Status != "completed" {
		t.Fatalf("expected completed task, got %+v", task)
	}
	gotFile, err := os.ReadFile(filepath.Join(dstDir, "lab_handout.txt"))
	if err != nil {
		t.Fatalf("read received file: %v", err)
	}
	sumA := sha256.Sum256(fileBytes)
	sumB := sha256.Sum256(gotFile)
	if hex.EncodeToString(sumA[:]) != hex.EncodeToString(sumB[:]) {
		t.Fatalf("received file SHA-256 mismatch")
	}
}

func TestEndToEndScreenBroadcastOverKCPFallback(t *testing.T) {
	requireDesktopCapture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	teacherAddr := freeUDPAddr(t)
	trRuntime, err := NewRuntime("Lab-Bcast", "teacher-bcast", "教师端", t.TempDir())
	if err != nil {
		t.Fatalf("NewRuntime teacher failed: %v", err)
	}
	defer trRuntime.Close()

	if err := trRuntime.Start(ctx, teacherAddr, "教师端"); err != nil {
		t.Fatalf("teacher Start failed: %v", err)
	}

	// Connect student using --teacher explicit address (no WithMulticastListenAddr, no discovery),
	// matching `nexlab-student.exe --teacher 127.0.0.1:39100`.
	stTransport := transport.NewManager(
		transport.WithDiscoveryConfig(transport.DiscoveryConfig{Port: 0}),
		transport.WithTeacherAddr(teacherAddr),
	)
	defer stTransport.Close()

	stMedia, err := media.NewManager(media.ManagerOptions{PreferH264MFT: false})
	if err != nil {
		t.Fatalf("student media init: %v", err)
	}
	defer stMedia.Close()

	stApp := student.New(student.Options{
		StudentID: "stu-bcast-1",
		StudentNo: "202601",
		Channel:   "Lab-Bcast",
		Services: student.Services{
			Transport: stTransport,
			Media:     stMedia,
		},
	})

	stTransport.OnSession(func(sess core.Session) {
		env, _ := protocol.NewEnvelope(protocol.MsgStudentRegister, "stu-bcast-1", core.StudentInfo{
			ID:          "stu-bcast-1",
			StudentNo:   "202601",
			MachineName: "PC-BCAST",
			Channel:     "Lab-Bcast",
		})
		_ = sess.SendEnvelope(env)
	})

	stTransport.OnMulticastData(func(data []byte) {
		if frame, err := stMedia.DecodeFrame(data); err == nil && frame != nil {
			stApp.UpdateVideoFrame(frame)
		}
	})

	stTransport.OnEnvelope(func(_ core.Session, env protocol.Envelope) {
		switch env.Type {
		case protocol.MsgBroadcastStart:
			var cfg core.BroadcastConfig
			_ = json.Unmarshal(env.Payload, &cfg)
			stApp.StartBroadcast(cfg.Mode == core.BroadcastWindowed)
		case protocol.MsgBroadcastStop:
			stApp.ShowFloatingBar()
		}
	})

	if err := stTransport.StartStudent(ctx, "Lab-Bcast"); err != nil {
		t.Fatalf("student StartStudent failed: %v", err)
	}

	waitForTeacherCondition(t, 4*time.Second, func() bool {
		return len(trRuntime.Classroom.ListStudents()) > 0
	})

	// Start teacher screen broadcast -> student must switch to ModeBroadcast and decode a real frame
	trRuntime.App.ToggleBroadcast()
	waitForTeacherCondition(t, 5*time.Second, func() bool {
		return stApp.Mode() == student.ModeBroadcast && stApp.HasVideoFrame()
	})

	// Stop teacher screen broadcast -> student returns to floating bar
	trRuntime.App.ToggleBroadcast()
	waitForTeacherCondition(t, 3*time.Second, func() bool {
		return stApp.Mode() == student.ModeBar
	})
}

func TestEndToEndBroadcastBurstLatestFrameOverKCP(t *testing.T) {
	requireDesktopCapture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	teacherAddr := freeUDPAddr(t)
	trRuntime, err := NewRuntime("Lab-Burst", "teacher-burst", "教师端", t.TempDir())
	if err != nil {
		t.Fatalf("NewRuntime teacher failed: %v", err)
	}
	defer trRuntime.Close()

	if err := trRuntime.Start(ctx, teacherAddr, "教师端"); err != nil {
		t.Fatalf("teacher Start failed: %v", err)
	}

	stTransport := transport.NewManager(
		transport.WithDiscoveryConfig(transport.DiscoveryConfig{Port: 0}),
		transport.WithTeacherAddr(teacherAddr),
	)
	defer stTransport.Close()

	stMedia, err := media.NewManager(media.ManagerOptions{PreferH264MFT: false})
	if err != nil {
		t.Fatalf("student media init: %v", err)
	}
	defer stMedia.Close()

	receivedPayloads := make(chan []byte, 64)
	stTransport.OnSession(func(sess core.Session) {
		env, _ := protocol.NewEnvelope(protocol.MsgStudentRegister, "stu-burst-1", core.StudentInfo{
			ID:          "stu-burst-1",
			StudentNo:   "202699",
			MachineName: "PC-BURST",
			Channel:     "Lab-Burst",
		})
		_ = sess.SendEnvelope(env)
	})
	stTransport.OnMulticastData(func(data []byte) {
		cp := make([]byte, len(data))
		copy(cp, data)
		select {
		case receivedPayloads <- cp:
		default:
		}
	})

	if err := stTransport.StartStudent(ctx, "Lab-Burst"); err != nil {
		t.Fatalf("student StartStudent failed: %v", err)
	}

	waitForTeacherCondition(t, 4*time.Second, func() bool {
		return len(trRuntime.Classroom.ListStudents()) > 0
	})

	// Prepare a valid encoded video frame and send a rapid burst with unique markers.
	baseFrame, err := trRuntime.Media.CaptureScreenMax(320, 180)
	if err != nil {
		t.Fatalf("CaptureScreenMax failed: %v", err)
	}
	encoded, err := trRuntime.Media.EncodeFrame(baseFrame, 70)
	if err != nil {
		t.Fatalf("EncodeFrame failed: %v", err)
	}

	const burstCount = 24
	const markerPrefix = "BURST-SEQ-"
	// The first multicast send enumerates the host's interfaces and builds the
	// per-interface senders, which can take hundreds of ms on a machine with
	// virtual adapters; send once outside the timed burst so the bound below
	// measures the send path only.
	if err := trRuntime.Transport.BroadcastMulticast(encoded); err != nil {
		t.Fatalf("BroadcastMulticast warm-up failed: %v", err)
	}
	start := time.Now()
	for i := 1; i <= burstCount; i++ {
		pkt := make([]byte, len(encoded)+14)
		copy(pkt, encoded)
		copy(pkt[len(encoded):], []byte(markerPrefix))
		pkt[len(encoded)+10] = byte(i/10 + '0')
		pkt[len(encoded)+11] = byte(i%10 + '0')
		pkt[len(encoded)+12] = '!'
		pkt[len(encoded)+13] = '!'
		if err := trRuntime.Transport.BroadcastMulticast(pkt); err != nil {
			t.Fatalf("BroadcastMulticast frame %d failed: %v", i, err)
		}
	}
	sendElapsed := time.Since(start)
	if sendElapsed > 500*time.Millisecond {
		t.Fatalf("BroadcastMulticast burst stalled for %v", sendElapsed)
	}

	// Verify the latest frame in the burst arrives promptly without stalling.
	wantSuffix := []byte("BURST-SEQ-24!!")
	gotLatest := false
	gotCount := 0
	deadlineTimer := time.NewTimer(4 * time.Second)
	defer deadlineTimer.Stop()
	poll := time.NewTicker(50 * time.Millisecond)
	defer poll.Stop()
	for !gotLatest {
		select {
		case pkt := <-receivedPayloads:
			gotCount++
			if len(pkt) >= len(wantSuffix) && string(pkt[len(pkt)-len(wantSuffix):]) == string(wantSuffix) {
				gotLatest = true
			}
		case <-poll.C:
		case <-deadlineTimer.C:
			gotLatest = false
			goto burstDone
		}
	}
burstDone:
	if !gotLatest {
		t.Fatalf("did not receive latest burst frame (%s) within timeout; received %d frames", wantSuffix, gotCount)
	}

	// Ensure the underlying encoded frame prefix remains decodable by the student media manager.
	decoded, err := stMedia.DecodeFrame(encoded)
	if err != nil || decoded == nil || decoded.Width <= 0 || decoded.Height <= 0 {
		t.Fatalf("student DecodeFrame failed: err=%v decoded=%+v", err, decoded)
	}
}

func TestMonitorDecodeErrorResetsDecoderRequestsRestartAndTouchesStudent(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	teacherAddr := freeUDPAddr(t)
	trRuntime, err := NewRuntime("Lab-MonErr", "teacher-monerr", "教师端", t.TempDir())
	if err != nil {
		t.Fatalf("NewRuntime teacher failed: %v", err)
	}
	defer trRuntime.Close()

	if err := trRuntime.Start(ctx, teacherAddr, "教师端"); err != nil {
		t.Fatalf("teacher Start failed: %v", err)
	}

	stTransport := transport.NewManager(
		transport.WithDiscoveryConfig(transport.DiscoveryConfig{Port: 0}),
		transport.WithTeacherAddr(teacherAddr),
	)
	defer stTransport.Close()

	monitorCtrlCh := make(chan bool, 8)
	stTransport.OnSession(func(sess core.Session) {
		env, _ := protocol.NewEnvelope(protocol.MsgStudentRegister, "stu-mon-1", core.StudentInfo{
			ID:          "stu-mon-1",
			StudentNo:   "202601",
			MachineName: "PC-MON",
			Channel:     "Lab-MonErr",
		})
		_ = sess.SendEnvelope(env)
	})
	stTransport.OnEnvelope(func(_ core.Session, env protocol.Envelope) {
		if env.Type == protocol.MsgMonitorControl {
			var req struct {
				Active bool `json:"active"`
			}
			if json.Unmarshal(env.Payload, &req) == nil {
				select {
				case monitorCtrlCh <- req.Active:
				default:
				}
			}
		}
	})

	if err := stTransport.StartStudent(ctx, "Lab-MonErr"); err != nil {
		t.Fatalf("student StartStudent failed: %v", err)
	}

	waitForTeacherCondition(t, 4*time.Second, func() bool {
		return len(trRuntime.Classroom.ListStudents()) > 0
	})

	// Enable monitoring on teacher app.
	trRuntime.App.ToggleMonitor()
	select {
	case active := <-monitorCtrlCh:
		if !active {
			t.Fatalf("expected initial monitor control active=true")
		}
	case <-time.NewTimer(2 * time.Second).C:
		t.Fatalf("timed out waiting for initial MsgMonitorControl")
	}

	// Mark student offline first so we can verify TouchStudent brings it back online even on decode error.
	if err := trRuntime.Classroom.SetStudentStatus("stu-mon-1", core.StatusOffline); err != nil {
		t.Fatalf("SetStudentStatus offline failed: %v", err)
	}

	// Seed a decoder entry for stu-mon-1:monitor and send a corrupted/delta frame.
	validCodec, err := media.NewHybridVideoCodec(false)
	if err != nil {
		t.Fatalf("NewHybridVideoCodec failed: %v", err)
	}
	trRuntime.decMu.Lock()
	trRuntime.studentDecoders["stu-mon-1:monitor"] = validCodec
	trRuntime.decMu.Unlock()

	badEnv, err := protocol.NewEnvelope(protocol.MsgVideoFrame, "stu-mon-1", videoStreamPacket{
		Kind: "monitor",
		Data: []byte("corrupted-delta-frame"),
	})
	if err != nil {
		t.Fatalf("NewEnvelope bad frame failed: %v", err)
	}
	badEnv.Channel = "Lab-MonErr"
	if err := stTransport.BroadcastControl(badEnv, nil); err != nil {
		t.Fatalf("BroadcastControl bad frame failed: %v", err)
	}

	// Expect teacher to send MsgMonitorControl(active=true) to restart stream/keyframe and mark student online.
	select {
	case active := <-monitorCtrlCh:
		if !active {
			t.Fatalf("expected recovery MsgMonitorControl active=true")
		}
	case <-time.NewTimer(3 * time.Second).C:
		t.Fatalf("timed out waiting for recovery MsgMonitorControl after decode error")
	}

	st, ok := trRuntime.Classroom.GetStudent("stu-mon-1")
	if !ok {
		t.Fatalf("student stu-mon-1 not found")
	}
	if st.Status != core.StatusOnline {
		t.Fatalf("expected stu-mon-1 status online after MsgVideoFrame, got %v", st.Status)
	}

	trRuntime.decMu.Lock()
	_, stillPresent := trRuntime.studentDecoders["stu-mon-1:monitor"]
	trRuntime.decMu.Unlock()
	if stillPresent {
		t.Fatalf("expected stale decoder stu-mon-1:monitor to be reset/removed after decode error")
	}

	// Also verify re-registering resets any existing monitor decoder.
	reCodec, err := media.NewHybridVideoCodec(false)
	if err != nil {
		t.Fatalf("NewHybridVideoCodec failed: %v", err)
	}
	trRuntime.decMu.Lock()
	trRuntime.studentDecoders["stu-mon-1:monitor"] = reCodec
	trRuntime.decMu.Unlock()

	regEnv, _ := protocol.NewEnvelope(protocol.MsgStudentRegister, "stu-mon-1", core.StudentInfo{
		ID:          "stu-mon-1",
		StudentNo:   "202601",
		MachineName: "PC-MON",
		Channel:     "Lab-MonErr",
	})
	if err := stTransport.BroadcastControl(regEnv, nil); err != nil {
		t.Fatalf("BroadcastControl re-register failed: %v", err)
	}

	waitForTeacherCondition(t, 3*time.Second, func() bool {
		trRuntime.decMu.Lock()
		_, exists := trRuntime.studentDecoders["stu-mon-1:monitor"]
		trRuntime.decMu.Unlock()
		return !exists
	})
}

func TestMarkOfflineStudentsReleasesMonitorDecoders(t *testing.T) {
	rt, err := NewRuntime("1", "teacher-offline", "", t.TempDir())
	if err != nil {
		t.Fatalf("NewRuntime failed: %v", err)
	}
	defer rt.Close()
	codec, err := media.NewHybridVideoCodec(false)
	if err != nil {
		t.Fatalf("NewHybridVideoCodec failed: %v", err)
	}
	rt.studentDecoders["stu-offline:monitor"] = codec
	rt.markOfflineStudents([]string{"stu-offline"})
	rt.decMu.Lock()
	_, ok := rt.studentDecoders["stu-offline:monitor"]
	rt.decMu.Unlock()
	if ok {
		t.Fatal("expected offline student's monitor decoder to be released")
	}
}
func TestPolicySnapshotOnKCPRegistration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	address := freeUDPAddr(t)
	server, err := NewRuntime("1", "policy-test", "teacher", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	if err := server.Start(ctx, address, "teacher"); err != nil {
		t.Fatal(err)
	}
	client := transport.NewManager(transport.WithTeacherAddr(address), transport.WithDiscoveryConfig(transport.DiscoveryConfig{Port: 0}))
	defer client.Close()
	received := make(chan protocol.Envelope, 8)
	client.OnEnvelope(func(_ core.Session, env protocol.Envelope) {
		if env.Type == protocol.MsgPolicySync {
			select {
			case received <- env:
			case <-ctx.Done():
			}
		}
	})
	if err := client.StartStudent(ctx, "1"); err != nil {
		t.Fatal(err)
	}
	registration, err := protocol.NewEnvelope(protocol.MsgStudentRegister, "policy-student", core.StudentInfo{ID: "policy-student", Channel: "1"})
	if err != nil {
		t.Fatal(err)
	}
	if err := client.SendTo("", registration); err != nil {
		t.Fatal(err)
	}
	waitForTeacherCondition(t, 2*time.Second, func() bool { return len(server.Classroom.ListStudents()) == 1 })
	for _, expected := range []string{"blacklist", "off"} {
		if expected == "off" {
			server.App.RevokeClassroomPolicy()
		} else {
			server.App.ApplyClassroomPolicy()
		}
		var request string
		for range 2 {
			select {
			case env := <-received:
				var rule core.PolicyRule
				if json.Unmarshal(env.Payload, &rule) != nil || rule.Mode != expected || env.RequestID == "" {
					t.Fatalf("unexpected policy: %+v", env)
				}
				if request != "" && env.RequestID != request {
					t.Fatal("registration changed the policy revision")
				}
				if request == "" {
					request = env.RequestID
					if err := client.SendTo("", registration); err != nil {
						t.Fatal(err)
					}
				}
			case <-ctx.Done():
				t.Fatalf("missing %s policy: %v", expected, ctx.Err())
			}
		}
	}
}

func TestLateExamAnswerIsRejectedWithReplyAndReopenAccepted(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	address := freeUDPAddr(t)
	db, err := store.Open(filepath.Join(t.TempDir(), "teacher.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	server, err := NewRuntimeWithStore("1", "exam-test", "teacher", t.TempDir(), db, false, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	if err := server.Start(ctx, address, "teacher"); err != nil {
		t.Fatal(err)
	}
	client := transport.NewManager(transport.WithTeacherAddr(address), transport.WithDiscoveryConfig(transport.DiscoveryConfig{Port: 0}))
	defer client.Close()
	rejected := make(chan core.ExamRejection, 4)
	client.OnEnvelope(func(_ core.Session, env protocol.Envelope) {
		if env.Type != protocol.MsgExamRejected {
			return
		}
		var rej core.ExamRejection
		if json.Unmarshal(env.Payload, &rej) == nil {
			select {
			case rejected <- rej:
			case <-ctx.Done():
			}
		}
	})
	if err := client.StartStudent(ctx, "1"); err != nil {
		t.Fatal(err)
	}
	registration, err := protocol.NewEnvelope(protocol.MsgStudentRegister, "late-student", core.StudentInfo{ID: "late-student", Channel: "1"})
	if err != nil {
		t.Fatal(err)
	}
	if err := client.SendTo("", registration); err != nil {
		t.Fatal(err)
	}
	waitForTeacherCondition(t, 2*time.Second, func() bool { return len(server.Classroom.ListStudents()) == 1 })

	paper := core.ExamPaper{ID: "late-paper", Title: "late", DurationSec: 60, PublishedAt: time.Now().Add(-10 * time.Minute),
		Questions: []core.ExamQuestion{{ID: "q1", Kind: core.QuestionSingle, Prompt: "1+1", Options: []string{"1", "2"}, Answer: []string{"2"}, Points: 5}}}
	server.Exam.PublishPaper(paper)
	answer, err := protocol.NewEnvelope(protocol.MsgExamAnswer, "late-student", core.ExamSubmission{
		PaperID: "late-paper", StudentID: "late-student", Answers: map[string][]string{"q1": {"2"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := client.SendTo("", answer); err != nil {
		t.Fatal(err)
	}
	select {
	case rej := <-rejected:
		if rej.Code != "closed" || rej.PaperID != "late-paper" {
			t.Fatalf("unexpected rejection: %+v", rej)
		}
	case <-ctx.Done():
		t.Fatal("late answer got no rejection reply")
	}
	if stats := server.Exam.ComputeStats("late-paper"); stats.TotalSubmitted != 0 {
		t.Fatalf("late answer was recorded: %+v", stats)
	}

	// Teacher reopens the student: the resubmission is accepted and the
	// persisted unlock is cleared again.
	if err := server.Exam.ReopenSubmission("late-paper", "late-student"); err != nil {
		t.Fatal(err)
	}
	if err := server.Store.SaveExamReopened("late-paper", "late-student"); err != nil {
		t.Fatal(err)
	}
	if err := client.SendTo("", answer); err != nil {
		t.Fatal(err)
	}
	waitForTeacherCondition(t, 2*time.Second, func() bool { return server.Exam.ComputeStats("late-paper").TotalSubmitted == 1 })
	if ids, err := server.Store.LoadExamReopened("late-paper"); err != nil || len(ids) != 0 {
		t.Fatalf("reopen flag not cleared after submit: ids=%v err=%v", ids, err)
	}
}

func TestStoppedBroadcastSendsNoHealthOnNextRegistration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	address := freeUDPAddr(t)
	server, err := NewRuntime("1", "bcast-test", "teacher", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	if err := server.Start(ctx, address, "teacher"); err != nil {
		t.Fatal(err)
	}
	client := transport.NewManager(transport.WithTeacherAddr(address), transport.WithDiscoveryConfig(transport.DiscoveryConfig{Port: 0}))
	defer client.Close()
	var mu sync.Mutex
	statuses := 0
	client.OnEnvelope(func(_ core.Session, env protocol.Envelope) {
		if env.Type == protocol.MsgBroadcastStatus {
			mu.Lock()
			statuses++
			mu.Unlock()
		}
	})
	count := func() int {
		mu.Lock()
		defer mu.Unlock()
		return statuses
	}
	register := func() {
		registration, err := protocol.NewEnvelope(protocol.MsgStudentRegister, "bcast-student", core.StudentInfo{ID: "bcast-student", Channel: "1"})
		if err != nil {
			t.Fatal(err)
		}
		if err := client.SendTo("", registration); err != nil {
			t.Fatal(err)
		}
	}
	if err := client.StartStudent(ctx, "1"); err != nil {
		t.Fatal(err)
	}
	register()
	waitForTeacherCondition(t, 2*time.Second, func() bool { return len(server.Classroom.ListStudents()) == 1 })

	server.App.ToggleBroadcast()
	server.App.ReportBroadcastHealth(core.BroadcastHealth{Active: true, Healthy: false, Message: "test failure"})
	waitForTeacherCondition(t, 2*time.Second, func() bool { return count() > 0 })

	// Stopping the broadcast clears the health snapshot; a student that
	// registers afterwards must not receive the stale failure.
	server.App.ToggleBroadcast()
	time.Sleep(300 * time.Millisecond)
	before := count()
	register()
	time.Sleep(600 * time.Millisecond)
	if after := count(); after != before {
		t.Fatalf("stopped broadcast pushed %d stale health statuses to a new registration", after-before)
	}
}

// A student client restarted mid-lesson reconnects with no memory of the
// check-in round: registration must restore its identity (or reopen the roster
// window while the round is running).
func TestCheckInStateResyncedOnRegistration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	address := freeUDPAddr(t)
	db, err := store.Open(filepath.Join(t.TempDir(), "teacher.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.SaveSettings(store.TeacherSettings{Roster: "20260101,张三,计算机1班\n20260102,李四"}); err != nil {
		t.Fatal(err)
	}
	server, err := NewRuntimeWithStore("1", "checkin-test", "teacher", t.TempDir(), db, false, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	if err := server.Start(ctx, address, "teacher"); err != nil {
		t.Fatal(err)
	}
	client := transport.NewManager(transport.WithTeacherAddr(address), transport.WithDiscoveryConfig(transport.DiscoveryConfig{Port: 0}))
	defer client.Close()
	starts := make(chan map[string]json.RawMessage, 16)
	client.OnEnvelope(func(_ core.Session, env protocol.Envelope) {
		if env.Type != protocol.MsgCheckInStart {
			return
		}
		var payload map[string]json.RawMessage
		_ = json.Unmarshal(env.Payload, &payload)
		select {
		case starts <- payload:
		default:
		}
	})
	if err := client.StartStudent(ctx, "1"); err != nil {
		t.Fatal(err)
	}
	register := func() {
		env, err := protocol.NewEnvelope(protocol.MsgStudentRegister, "checkin-student", core.StudentInfo{ID: "checkin-student", Channel: "1"})
		if err != nil {
			t.Fatal(err)
		}
		if err := client.SendTo("", env); err != nil {
			t.Fatal(err)
		}
	}
	nextStart := func() map[string]json.RawMessage {
		select {
		case payload := <-starts:
			return payload
		case <-time.After(2 * time.Second):
			t.Fatal("no check-in start received")
			return nil
		}
	}
	expectQuiet := func(what string) {
		select {
		case payload := <-starts:
			t.Fatalf("%s: unexpected check-in start %v", what, payload)
		case <-time.After(300 * time.Millisecond):
		}
	}
	register()
	waitForTeacherCondition(t, 2*time.Second, func() bool {
		_, ok := server.Classroom.GetStudent("checkin-student")
		return ok
	})
	expectQuiet("no round running")

	server.App.StartCheckIn()
	nextStart() // the round's own broadcast
	register()
	unchecked := nextStart()
	if _, ok := unchecked["checked_in"]; ok {
		t.Fatalf("unchecked resync carried an identity: %v", unchecked)
	}
	var roster []core.RosterEntry
	if err := json.Unmarshal(unchecked["roster"], &roster); err != nil || len(roster) != 2 || roster[1].Name != "李四" {
		t.Fatalf("resync roster = %v (err %v)", roster, err)
	}

	submit, err := protocol.NewEnvelope(protocol.MsgCheckInSubmit, "checkin-student", map[string]string{
		"student_id": "checkin-student", "class_name": "计算机1班", "name": "李四", "student_no": "20260102",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := client.SendTo("", submit); err != nil {
		t.Fatal(err)
	}
	waitForTeacherCondition(t, 2*time.Second, func() bool {
		st, ok := server.Classroom.GetStudent("checkin-student")
		return ok && st.CheckedIn
	})
	register()
	restored := nextStart()
	var name, no, class string
	_ = json.Unmarshal(restored["name"], &name)
	_ = json.Unmarshal(restored["student_no"], &no)
	_ = json.Unmarshal(restored["class_name"], &class)
	if string(restored["checked_in"]) != "true" || name != "李四" || no != "20260102" || class != "计算机1班" {
		t.Fatalf("restored identity = %s/%s/%s checked_in=%s", class, name, no, restored["checked_in"])
	}

	server.App.EndCheckIn()
	register()
	if afterRound := nextStart(); string(afterRound["checked_in"]) != "true" {
		t.Fatalf("identity lost after the round ended: %v", afterRound)
	}

	server.App.DismissClass()
	register()
	expectQuiet("after 下课")
}

// Link speed is not part of registration: the student reports it on every ping
// so the card follows a cable or negotiation change.
func TestLinkSpeedReportedOnPingUpdatesStudent(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	address := freeUDPAddr(t)
	server, err := NewRuntime("1", "linkspeed-test", "teacher", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	if err := server.Start(ctx, address, "teacher"); err != nil {
		t.Fatal(err)
	}
	client := transport.NewManager(transport.WithTeacherAddr(address), transport.WithDiscoveryConfig(transport.DiscoveryConfig{Port: 0}))
	defer client.Close()
	if err := client.StartStudent(ctx, "1"); err != nil {
		t.Fatal(err)
	}
	registration, err := protocol.NewEnvelope(protocol.MsgStudentRegister, "speed-student", core.StudentInfo{ID: "speed-student", Channel: "1"})
	if err != nil {
		t.Fatal(err)
	}
	if err := client.SendTo("", registration); err != nil {
		t.Fatal(err)
	}
	waitForTeacherCondition(t, 2*time.Second, func() bool {
		_, ok := server.Classroom.GetStudent("speed-student")
		return ok
	})
	if st, _ := server.Classroom.GetStudent("speed-student"); st.LinkSpeedMbps != 0 {
		t.Fatalf("registration carried a link speed: %d", st.LinkSpeedMbps)
	}
	for _, want := range []int{1000, 100} {
		env, err := protocol.NewEnvelope(protocol.MsgLinkSpeed, "speed-student", map[string]int{"mbps": want})
		if err != nil {
			t.Fatal(err)
		}
		if err := client.SendTo("", env); err != nil {
			t.Fatal(err)
		}
		waitForTeacherCondition(t, 2*time.Second, func() bool {
			st, ok := server.Classroom.GetStudent("speed-student")
			return ok && st.LinkSpeedMbps == want
		})
	}
}
