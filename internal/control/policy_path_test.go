package control

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"nexlab/internal/core"
)

func TestMatchAppPatternFullPath(t *testing.T) {
	proc := ProcessInfo{PID: 42, Name: "WINWORD.EXE", Path: `C:\Program Files\Office\WINWORD.EXE`}
	rule := core.PolicyRule{Mode: PolicyModeWhitelist, AllowedApps: []string{`C:\Program Files\Office\WINWORD.EXE`}}
	if processBlocked(proc, rule) {
		t.Fatalf("exact path should be allowed")
	}
	// Same name elsewhere (renamed/copied exe) is not the allowed location.
	impostor := ProcessInfo{PID: 43, Name: "WINWORD.EXE", Path: `D:\Users\stu\WINWORD.EXE`}
	if !processBlocked(impostor, rule) {
		t.Fatalf("path rule must reject a same-named exe in another folder")
	}
	// Folder entry allows everything below it.
	rule.AllowedApps = []string{`C:\Program Files\Office\`}
	if !processBlocked(impostor, rule) {
		t.Fatalf("folder rule must not match other folders")
	}
	if processBlocked(proc, rule) {
		t.Fatalf("folder rule should match its children")
	}
	// Bare names keep the any-folder meaning.
	rule.AllowedApps = []string{"notepad.exe"}
	if processBlocked(ProcessInfo{Name: "notepad.exe", Path: `C:\Windows\notepad.exe`}, rule) {
		t.Fatalf("bare name should match in any folder")
	}
}

func TestMatchPathPatternCaseAndWildcards(t *testing.T) {
	if !matchPathPattern(`C:\Tools\App.exe`, `c:/tools/app.EXE`) {
		t.Fatalf("case and separators must fold")
	}
	if !matchPathPattern(`C:\Tools\bin\App.exe`, `C:\Tools\*\*.exe`) {
		t.Fatalf("wildcards should work")
	}
	if matchPathPattern(`C:\Tools\App.exe`, `C:\Other\`) {
		t.Fatalf("prefix must require a folder boundary")
	}
}

func TestBlockedAppsPathPatternBlacklist(t *testing.T) {
	rule := core.PolicyRule{Mode: PolicyModeBlacklist, BlockedApps: []string{`D:\Games\steam.exe`}}
	if !processBlocked(ProcessInfo{Name: "steam.exe", Path: `D:\Games\steam.exe`}, rule) {
		t.Fatalf("blocked path should match")
	}
	if processBlocked(ProcessInfo{Name: "steam.exe", Path: `C:\Steam\steam.exe`}, rule) {
		t.Fatalf("blocked path should not block another folder")
	}
	// Processes with no path fall back to the file name.
	if !processBlocked(ProcessInfo{Name: "steam.exe"}, rule) {
		t.Fatalf("missing path should fall back to the file name")
	}
}

func TestWhitelistRequiresSignatureWhenEnabled(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "good.exe")
	other := filepath.Join(dir, "other.exe")
	for _, f := range []string{good, other} {
		if err := os.WriteFile(f, []byte("stub"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	inspector := &mockProcessInspector{procs: []ProcessInfo{
		{PID: 1, Name: "good.exe", Path: good},
		{PID: 2, Name: "other.exe", Path: other},
	}}
	verifier := func(path string) (SignatureInfo, error) {
		if path == good {
			return SignatureInfo{Signed: true, Valid: true}, nil
		}
		return SignatureInfo{Signed: true, Valid: false}, nil
	}
	enforcer := NewPolicyEnforcer(PolicyOptions{
		Inspector:       inspector,
		SelfPID:         999,
		VerifySignature: verifier,
	})
	rule := core.PolicyRule{
		Mode:             PolicyModeWhitelist,
		AllowedApps:      []string{filepath.Join(dir, "*.exe")},
		VerifySignatures: true,
	}
	enforcer.ApplyRule(rule)
	enforcer.EnforceProcessesOnce()

	if len(inspector.terminated) != 1 || inspector.terminated[0] != 2 {
		t.Fatalf("expected only the unsigned process to be terminated, got %v", inspector.terminated)
	}

	// Without the flag, a path-only whitelist stays as before.
	inspector.terminated = nil
	rule.VerifySignatures = false
	enforcer.ApplyRule(rule)
	enforcer.EnforceProcessesOnce()
	if len(inspector.terminated) != 0 {
		t.Fatalf("expected no terminations without signature requirement, got %v", inspector.terminated)
	}
}

func TestWhitelistSignatureUnsupportedPlatformFallsBackToPath(t *testing.T) {
	dir := t.TempDir()
	app := filepath.Join(dir, "app.exe")
	if err := os.WriteFile(app, []byte("stub"), 0o644); err != nil {
		t.Fatal(err)
	}
	inspector := &mockProcessInspector{procs: []ProcessInfo{{PID: 7, Name: "app.exe", Path: app}}}
	enforcer := NewPolicyEnforcer(PolicyOptions{
		Inspector: inspector,
		SelfPID:   999,
		VerifySignature: func(string) (SignatureInfo, error) {
			return SignatureInfo{}, ErrSignatureUnsupported
		},
	})
	enforcer.ApplyRule(core.PolicyRule{
		Mode:             PolicyModeWhitelist,
		AllowedApps:      []string{app},
		VerifySignatures: true,
	})
	enforcer.EnforceProcessesOnce()
	if len(inspector.terminated) != 0 {
		t.Fatalf("unsupported platform should fall back to path match, terminated %v", inspector.terminated)
	}
}

func TestLinuxProcessInspectorReportsPath(t *testing.T) {
	inspector := newPlatformProcessInspector()
	procs, err := inspector.ListProcesses()
	if err != nil {
		t.Skipf("list processes: %v", err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Skipf("os.Executable: %v", err)
	}
	if resolved, err := filepath.EvalSymlinks(self); err == nil {
		self = resolved
	}
	found := false
	for _, p := range procs {
		if p.PID == uint32(os.Getpid()) {
			found = true
			if p.Path == "" {
				t.Fatalf("expected own process path, got empty")
			}
			if filepath.Clean(p.Path) != filepath.Clean(self) {
				t.Fatalf("path mismatch: got %q want %q", p.Path, self)
			}
		}
	}
	if !found {
		t.Skip("own process not listed")
	}
}

func TestSignatureCacheMissesAfterReplacementWithSameSizeAndMtime(t *testing.T) {
	if fileChangeTime(".") == 0 {
		t.Skip("platform has no change time; cache is size+mtime only")
	}
	dir := t.TempDir()
	app := filepath.Join(dir, "app.exe")
	if err := os.WriteFile(app, []byte("signed!!"), 0o644); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(app)
	if err != nil {
		t.Fatal(err)
	}
	verdict := SignatureInfo{Signed: true, Valid: true}
	calls := 0
	inspector := &mockProcessInspector{procs: []ProcessInfo{{PID: 7, Name: "app.exe", Path: app}}}
	enforcer := NewPolicyEnforcer(PolicyOptions{
		Inspector: inspector,
		SelfPID:   999,
		VerifySignature: func(string) (SignatureInfo, error) {
			calls++
			return verdict, nil
		},
	})
	enforcer.ApplyRule(core.PolicyRule{Mode: PolicyModeWhitelist, AllowedApps: []string{app}, VerifySignatures: true})
	enforcer.EnforceProcessesOnce()
	if calls != 1 || len(inspector.terminated) != 0 {
		t.Fatalf("first pass: calls=%d terminated=%v", calls, inspector.terminated)
	}

	// Replace the binary with the same size and restore its mtime: only the
	// NTFS change time still tells the two apart. NTFS change times advance with
	// the system clock tick, so wait one tick: a replacement written in the same
	// tick as the original keeps the same change time (16 of 20 tight-loop writes
	// did on Win10) and the cache legitimately hits.
	verdict = SignatureInfo{Signed: true, Valid: false}
	time.Sleep(20 * time.Millisecond)
	if err := os.WriteFile(app, []byte("malware!"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(app, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(app)
	if err != nil {
		t.Fatal(err)
	}
	if after.Size() != info.Size() || !after.ModTime().Equal(info.ModTime()) {
		t.Skipf("size/mtime not restored exactly: %d/%v vs %d/%v", after.Size(), after.ModTime(), info.Size(), info.ModTime())
	}
	enforcer.EnforceProcessesOnce()
	if calls != 2 || len(inspector.terminated) != 1 {
		t.Fatalf("replaced file reused the cached verdict: calls=%d terminated=%v", calls, inspector.terminated)
	}
}
