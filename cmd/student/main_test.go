package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	goruntime "runtime"
	"testing"
	"time"

	"nexlab/internal/control"
	"nexlab/internal/core"
	"nexlab/internal/exitpass"
	"nexlab/internal/guard"
	"nexlab/internal/media"
	"nexlab/internal/protocol"
	"nexlab/internal/ui/student"
)

func TestStudentRuntimeCloseErrorsAreJoined(t *testing.T) {
	first := errors.New("media close")
	second := errors.New("transport close")
	joined := joinRuntimeCloseErrors(first, nil, second)
	if !errors.Is(joined, first) || !errors.Is(joined, second) {
		t.Fatalf("joined error does not preserve both causes: %v", joined)
	}
}

func TestStudentBroadcastDecodeLoopStopsWithRuntimeContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	rt := &Runtime{ctx: ctx, lifecycleCtx: ctx, bcastDecodeCh: make(chan []byte, 1)}
	done := make(chan struct{})
	go func() {
		rt.broadcastDecodeLoop()
		close(done)
	}()
	cancel()
	select {
	case <-done:
	case <-time.NewTimer(time.Second).C:
		t.Fatal("broadcast decode loop did not stop after context cancellation")
	}
}

func TestStudentRuntimeLifecycleRejectsTasksAfterClose(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	rt := &Runtime{lifecycleCtx: ctx, lifecycleStop: cancel}
	rt.lifecycleMu.Lock()
	rt.lifecycleClosed = true
	rt.lifecycleMu.Unlock()
	started := rt.goLifecycle(func(context.Context) { t.Error("closed runtime started a task") })
	if started {
		t.Fatal("expected lifecycle task to be rejected after close")
	}
}

func TestNewStudentRuntime(t *testing.T) {
	rt, err := NewRuntime("301机房", "stu-test", "202699", "127.0.0.1:39199", t.TempDir())
	if err != nil {
		t.Fatalf("NewRuntime failed: %v", err)
	}
	defer rt.Close()
	if rt.App == nil || rt.Transport == nil || rt.Media == nil || rt.Control == nil {
		t.Fatalf("expected all runtime modules initialized")
	}
}

func TestStudentRuntimeMessageHandlers(t *testing.T) {
	rt, err := NewRuntime("301机房", "stu-test", "202699", "127.0.0.1:39198", t.TempDir())
	if err != nil {
		t.Fatalf("NewRuntime failed: %v", err)
	}
	defer rt.Close()
	rt.ctx = context.Background()

	// Test BroadcastStart windowed vs stop
	bcfg, _ := json.Marshal(core.BroadcastConfig{Mode: core.BroadcastWindowed, WithAudio: true})
	rt.App.OpenMode(student.ModeBroadcast)
	if rt.App.Mode() != student.ModeBroadcast {
		t.Fatalf("expected ModeBroadcast")
	}
	_ = bcfg
	rt.App.ShowFloatingBar()
	if rt.App.Mode() != student.ModeBar {
		t.Fatalf("expected ModeBar after ShowFloatingBar")
	}

	// Test monitor & remote control stream start/stop cleanly
	rt.startMonitorStream(320, 180, 10, 70)
	rt.stopMonitorStream()
	rt.startRemoteStream()
	rt.stopRemoteStream()
	rt.startDemoStream()
	rt.stopDemoStream()

	// Verify localPrimaryMAC returns without panicking
	_ = localPrimaryMAC()
	_ = protocol.MsgPing
}

func TestMonitorControlResetRestartsUnchangedStream(t *testing.T) {
	current := monitorStreamConfig{maxW: 320, maxH: 180, fps: 15, quality: 75}
	if shouldRestartMonitorStream(current, current, false) {
		t.Fatal("unchanged monitor configuration should not restart without reset")
	}
	if !shouldRestartMonitorStream(current, current, true) {
		t.Fatal("reset monitor control should restart an unchanged stream")
	}
}

func TestStudentRuntimeInitializesRemoteExecutionService(t *testing.T) {
	rt, err := NewRuntime("1", "stu-remote", "", "127.0.0.1:39197", t.TempDir())
	if err != nil {
		t.Fatalf("NewRuntime failed: %v", err)
	}
	defer rt.Close()
	if rt.Remote == nil {
		t.Fatal("expected remote execution service")
	}
}

func TestEnqueueLatestFrameDropsStaleBroadcastFrame(t *testing.T) {
	queue := make(chan []byte, 1)
	if !enqueueLatestFrame(queue, []byte("old")) {
		t.Fatal("expected first frame to be queued")
	}
	if !enqueueLatestFrame(queue, []byte("new")) {
		t.Fatal("expected latest frame to replace stale frame")
	}
	if got := string(<-queue); got != "new" {
		t.Fatalf("expected latest frame, got %q", got)
	}
}

func TestTheatreStreamFollowsTeacherSession(t *testing.T) {
	for peer, host := range map[string]string{"192.168.9.20:39100": "192.168.9.20", "[::1]:39100": "[::1]"} {
		got := theatreStreamURL("http://169.254.1.1:39103/matrixclass/theatre", peer)
		if got != "http://"+host+":39103/matrixclass/theatre" {
			t.Errorf("unexpected stream for %s: %s", peer, got)
		}
	}
}

func TestClassroomProxyPolicyAndRevoke(t *testing.T) {
	manager := control.NewManager(control.ManagerOptions{})
	defer manager.Close()
	runtime := &Runtime{Control: manager}
	addr, err := manager.StartDomainProxy("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	upstream, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: http.HandlerFunc(func(writer http.ResponseWriter, req *http.Request) { writer.WriteHeader(http.StatusNoContent) })}
	go server.Serve(upstream)
	defer server.Close()
	proxy := &url.URL{Scheme: "http", Host: addr}
	client := &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{Proxy: http.ProxyURL(proxy)}}
	defer client.CloseIdleConnections()
	for _, step := range []struct {
		rule   core.PolicyRule
		status string
		code   int
	}{
		{core.PolicyRule{Mode: "blacklist", BlockedDomains: []string{"127.0.0.1"}}, "proxy", http.StatusForbidden},
		{core.PolicyRule{Mode: "whitelist", AllowedDomains: []string{"example.com"}}, "proxy", http.StatusForbidden},
		{core.PolicyRule{Mode: "off"}, "ok", http.StatusNoContent},
	} {
		if got := runtime.applyClassroomPolicy(step.rule); got.Status != step.status {
			t.Fatalf("unexpected result: %+v", got)
		}
		response, err := client.Get("http://" + upstream.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != step.code {
			t.Fatalf("%s: got %d", step.rule.Mode, response.StatusCode)
		}
	}
}

func TestClassroomPolicySyncsGuardConfig(t *testing.T) {
	dir := t.TempDir()
	manager := control.NewManager(control.ManagerOptions{})
	defer manager.Close()
	runtime := &Runtime{Control: manager, DataDir: dir}
	path := guard.DefaultConfigPath(dir)
	// Pre-existing administrator settings must survive a policy sync.
	if err := guard.SaveFileConfig(path, guard.FileConfig{RebootOnGiveUp: true, MaxRestarts: 4}); err != nil {
		t.Fatal(err)
	}
	if got := runtime.applyClassroomPolicy(core.PolicyRule{Mode: "off", RestartOnGiveUp: true}); got.Status != "ok" {
		t.Fatalf("unexpected result: %+v", got)
	}
	cfg := guard.LoadFileConfig(path)
	if !cfg.RestartOnGiveUp {
		t.Fatal("restart_on_give_up=true was not written to guard config")
	}
	if !cfg.RebootOnGiveUp || cfg.MaxRestarts != 4 {
		t.Fatalf("unrelated guard config fields were lost: %+v", cfg)
	}
	if got := runtime.applyClassroomPolicy(core.PolicyRule{Mode: "off", RestartOnGiveUp: false}); got.Status != "ok" {
		t.Fatalf("unexpected result: %+v", got)
	}
	if cfg := guard.LoadFileConfig(path); cfg.RestartOnGiveUp {
		t.Fatal("restart_on_give_up=false was not written to guard config")
	}
}

func TestRunUninstallPasswordCheckAcceptsOnlySaltedHash(t *testing.T) {
	path := filepath.Join(t.TempDir(), "student-exit-password")

	t.Setenv(uninstallPasswordEnv, "classroom-2026")
	if rc := runUninstallPasswordCheck(path); rc != 2 {
		t.Fatalf("missing password file: got %d, want 2", rc)
	}
	if os.Getenv(uninstallPasswordEnv) != "" {
		t.Fatal("verifier should clear the password variable from its environment")
	}

	hash, err := exitpass.HashPassword("classroom-2026")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(hash+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv(uninstallPasswordEnv, "classroom-2026")
	if rc := runUninstallPasswordCheck(path); rc != 0 {
		t.Fatalf("correct password: got %d, want 0", rc)
	}
	t.Setenv(uninstallPasswordEnv, "wrong-password")
	if rc := runUninstallPasswordCheck(path); rc != 1 {
		t.Fatalf("wrong password: got %d, want 1", rc)
	}
	t.Setenv(uninstallPasswordEnv, "")
	if rc := runUninstallPasswordCheck(path); rc != 2 {
		t.Fatalf("empty password: got %d, want 2", rc)
	}

	// A legacy unsalted SHA-256 digest must not authenticate the uninstaller.
	sum := sha256.Sum256([]byte("classroom-2026"))
	if err := os.WriteFile(path, []byte(hex.EncodeToString(sum[:])+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(uninstallPasswordEnv, "classroom-2026")
	if rc := runUninstallPasswordCheck(path); rc != 3 {
		t.Fatalf("legacy digest: got %d, want 3", rc)
	}
}

func TestStudentDecodeBroadcastPayloadCarriesScreenIndex(t *testing.T) {
	md, err := media.NewManager(media.ManagerOptions{})
	if err != nil {
		t.Fatalf("media manager: %v", err)
	}
	defer md.Close()
	rt := &Runtime{Media: md}

	raw := &core.VideoFrame{
		Width:  8,
		Height: 8,
		Data:   make([]byte, 8*8*4),
	}
	encoded, err := md.EncodeFrame(raw, 60)
	if err != nil {
		t.Fatalf("encode frame: %v", err)
	}

	legacy, err := rt.decodeBroadcastPayload(encoded)
	if err != nil || legacy == nil {
		t.Fatalf("legacy payload: frame=%v err=%v", legacy, err)
	}
	if legacy.ScreenIndex != 0 {
		t.Fatalf("legacy payload ScreenIndex = %d, want 0", legacy.ScreenIndex)
	}

	second, err := rt.decodeBroadcastPayload(protocol.EncodeScreenFrame(1, encoded))
	if err != nil || second == nil {
		t.Fatalf("multi-screen payload: frame=%v err=%v", second, err)
	}
	if second.ScreenIndex != 1 {
		t.Fatalf("multi-screen payload ScreenIndex = %d, want 1", second.ScreenIndex)
	}
}

// "禁止上网" must deny every domain through the local filter proxy and report
// a platform-honest status: Windows also switches the system proxy (status
// "blocked"), other platforms only run the local proxy ("blocked_proxy").
func TestClassroomPolicyBlockInternet(t *testing.T) {
	manager := control.NewManager(control.ManagerOptions{})
	defer manager.Close()
	runtime := &Runtime{Control: manager, DataDir: t.TempDir()}
	addr, err := manager.StartDomainProxy("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	upstream, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: http.HandlerFunc(func(writer http.ResponseWriter, req *http.Request) { writer.WriteHeader(http.StatusNoContent) })}
	go server.Serve(upstream)
	defer server.Close()
	proxy := &url.URL{Scheme: "http", Host: addr}
	client := &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{Proxy: http.ProxyURL(proxy)}}
	defer client.CloseIdleConnections()
	get := func() int {
		t.Helper()
		response, err := client.Get("http://" + upstream.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		return response.StatusCode
	}

	want := "blocked_proxy"
	if goruntime.GOOS == "windows" {
		want = "blocked"
	}
	// The block wins even over an off-mode rule and an allow-listed domain.
	got := runtime.applyClassroomPolicy(core.PolicyRule{Mode: "off", BlockInternet: true})
	if got.Status != want {
		t.Fatalf("block status = %q, want %q", got.Status, want)
	}
	if !manager.Policy().Rule().BlockInternet {
		t.Fatal("BlockInternet not stored on the policy enforcer")
	}
	if code := get(); code != http.StatusForbidden {
		t.Fatalf("blocked proxy status = %d, want 403", code)
	}

	// Allowing internet again restores the proxy state and passes traffic.
	got = runtime.applyClassroomPolicy(core.PolicyRule{Mode: "off"})
	if got.Status != "ok" {
		t.Fatalf("unblock status = %q, want ok", got.Status)
	}
	if control.BlockProxyActive(runtime.DataDir) {
		t.Fatal("unblock must clear the saved block-proxy state")
	}
	if code := get(); code != http.StatusNoContent {
		t.Fatalf("unblocked proxy status = %d, want 204", code)
	}
}
