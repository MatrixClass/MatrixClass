package control

import (
	"os"
	"testing"
)

// A break-time cleanup closes every program but the exceptions; the shell and
// system processes policy protects are never closed, a program owned by
// another account is reported instead of failing the command, and a process
// without a window (a service, a tray agent) is not a program at all.
func TestCloseAllExceptKeepsExceptionsProtocolAndSelf(t *testing.T) {
	oldWait, oldWindowed := closeGracePeriod, visibleProgramPIDs
	closeGracePeriod = 0
	visibleProgramPIDs = func() map[uint32]bool {
		return map[uint32]bool{10: true, 11: true, 12: true, 13: true, 14: true, 15: true, 99: true}
	}
	defer func() { closeGracePeriod, visibleProgramPIDs = oldWait, oldWindowed }()

	inspector := &mockProcessInspector{
		procs: []ProcessInfo{
			{PID: 10, Name: "chrome.exe"},
			{PID: 11, Name: "python.exe"},
			{PID: 12, Name: "explorer.exe"}, // protected on every platform
			{PID: 13, Name: "notepad.exe"},
			{PID: 15, Name: "vmtoolsd.exe"},
			{PID: 16, Name: "ime-agent.exe"}, // no window: not a program
			{PID: 99, Name: "matrixclass-student.exe"},
		},
		failPIDs: map[uint32]error{13: os.ErrPermission},
	}
	enforcer := NewPolicyEnforcer(PolicyOptions{Inspector: inspector, SelfPID: 99})

	closed, failed, err := enforcer.ClosePrograms(nil, []string{"python.exe"})
	if err != nil {
		t.Fatalf("CloseAllExcept: %v", err)
	}
	if len(closed) != 2 || closed[0].Name != "chrome.exe" || closed[1].Name != "vmtoolsd.exe" {
		t.Fatalf("closed = %+v, want chrome.exe and vmtoolsd.exe", closed)
	}
	if len(failed) != 1 || failed[0].Name != "notepad.exe" {
		t.Fatalf("failed = %+v, want notepad.exe (another account)", failed)
	}
	for _, pid := range inspector.terminated {
		switch pid {
		case 11:
			t.Fatal("terminated an exception (python.exe)")
		case 12:
			t.Fatalf("terminated a protected process (pid %d)", pid)
		case 16:
			t.Fatal("terminated a process without a window")
		case 99:
			t.Fatal("terminated itself")
		}
	}
}

// A program that honours WM_CLOSE is gone before the force step: it counts as
// closed rather than as an "OpenProcess: parameter is incorrect" error.
func TestCloseAllExceptCountsSelfClosedAsClosed(t *testing.T) {
	oldWait, oldWindowed := closeGracePeriod, visibleProgramPIDs
	closeGracePeriod = 0
	visibleProgramPIDs = func() map[uint32]bool { return map[uint32]bool{1: true, 2: true} }
	defer func() { closeGracePeriod, visibleProgramPIDs = oldWait, oldWindowed }()

	// The listing after the grace period has only the program that ignored
	// WM_CLOSE.
	inspector := &shrinkingInspector{lists: [][]ProcessInfo{
		{{PID: 1, Name: "calc.exe"}, {PID: 2, Name: "mspaint.exe"}},
		{{PID: 2, Name: "mspaint.exe"}},
	}}
	enforcer := NewPolicyEnforcer(PolicyOptions{Inspector: inspector, SelfPID: 99})
	closed, failed, err := enforcer.ClosePrograms(nil, nil)
	if err != nil {
		t.Fatalf("CloseAllExcept: %v", err)
	}
	if len(closed) != 2 || len(failed) != 0 {
		t.Fatalf("closed = %+v failed = %+v, want both closed and nothing failed", closed, failed)
	}
	if len(inspector.terminated) != 1 || inspector.terminated[0] != 2 {
		t.Fatalf("terminated = %v, want only the survivor (pid 2)", inspector.terminated)
	}
}

// 关单个程序：Only 只命中它，别的窗口程序不动；列表接口同样只报告教师能关的
// （有窗口、非受保护）程序，且同名进程只出现一次。
func TestCloseProgramsOnlyAndList(t *testing.T) {
	oldWait, oldWindowed := closeGracePeriod, visibleProgramPIDs
	closeGracePeriod = 0
	visibleProgramPIDs = func() map[uint32]bool {
		return map[uint32]bool{10: true, 11: true, 12: true, 21: true}
	}
	defer func() { closeGracePeriod, visibleProgramPIDs = oldWait, oldWindowed }()

	inspector := &mockProcessInspector{procs: []ProcessInfo{
		{PID: 10, Name: "chrome.exe", Path: `C:\chrome.exe`},
		{PID: 11, Name: "python.exe"},
		{PID: 12, Name: "explorer.exe"}, // protected
		{PID: 20, Name: "notepad.exe"},  // no window
		{PID: 21, Name: "chrome.exe"},   // second window of the same program
	}}
	enforcer := NewPolicyEnforcer(PolicyOptions{Inspector: inspector, SelfPID: 99})

	closed, failed, err := enforcer.ClosePrograms([]string{"chrome.exe"}, nil)
	if err != nil {
		t.Fatalf("ClosePrograms: %v", err)
	}
	if len(closed) != 2 || closed[0].Name != "chrome.exe" || closed[1].Name != "chrome.exe" || len(failed) != 0 {
		t.Fatalf("closed = %+v failed = %+v, want both chrome.exe windows and nothing else", closed, failed)
	}
	if len(inspector.terminated) != 2 || inspector.terminated[0] != 10 || inspector.terminated[1] != 21 {
		t.Fatalf("terminated = %v, want [10 21] only", inspector.terminated)
	}

	programs, err := enforcer.ListPrograms()
	if err != nil {
		t.Fatalf("ListPrograms: %v", err)
	}
	if len(programs) != 2 || programs[0].Name != "chrome.exe" || programs[1].Name != "python.exe" {
		t.Fatalf("programs = %+v, want chrome.exe and python.exe once each", programs)
	}
	if programs[0].Path != `C:\chrome.exe` {
		t.Fatalf("path = %q, want the executable path kept", programs[0].Path)
	}
}

type shrinkingInspector struct {
	lists      [][]ProcessInfo
	calls      int
	terminated []uint32
}

func (s *shrinkingInspector) ListProcesses() ([]ProcessInfo, error) {
	list := s.lists[len(s.lists)-1]
	if s.calls < len(s.lists) {
		list = s.lists[s.calls]
	}
	s.calls++
	return list, nil
}

func (s *shrinkingInspector) TerminateProcess(pid uint32) error {
	s.terminated = append(s.terminated, pid)
	return nil
}
