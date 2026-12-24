package control

import (
	"testing"
	"time"
)

func waitLockState(t *testing.T, ctrl *ScreenLockController, wantLocked bool, timeout time.Duration) LockState {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		st := ctrl.State()
		if st.Locked == wantLocked {
			return st
		}
		if time.Now().After(deadline) {
			t.Fatalf("lock state did not become locked=%v in %v: %+v", wantLocked, timeout, st)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestLockOnDisconnectDefaultsOff(t *testing.T) {
	ctrl := NewScreenLockController(LockOptions{Backend: &mockLockBackend{}})
	defer ctrl.Close()
	enabled, _ := ctrl.DisconnectLockEnabled()
	if enabled {
		t.Fatal("lock-on-disconnect must be off by default")
	}
	ctrl.mu.Lock()
	armed := ctrl.disconnectTimer != nil
	ctrl.mu.Unlock()
	if armed {
		t.Fatal("watchdog armed although lock-on-disconnect was never configured")
	}
	// Legacy behavior is untouched: a teacher lock auto-unlocks on heartbeat loss.
	ctrl.NotifyTeacherHeartbeat()
	if !ctrl.CheckDisconnectTimeout() {
		// DisconnectTimeout defaults to 2 minutes; force-state check below is
		// covered by lock_timeout_test.go. Here we only assert no disconnect lock.
		if st := ctrl.State(); st.Locked && st.LockReason == LockReasonDisconnect {
			t.Fatalf("unexpected disconnect lock: %+v", st)
		}
	}
}

func TestLockOnDisconnectLocksOnHeartbeatLossAndUnlocksOnRestore(t *testing.T) {
	backend := &mockLockBackend{}
	ctrl := NewScreenLockController(LockOptions{Backend: backend})
	defer ctrl.Close()
	ctrl.ConfigureDisconnectLock(true, 50*time.Millisecond)

	ctrl.NotifyTeacherHeartbeat()
	if st := ctrl.State(); st.Locked {
		t.Fatalf("locked while heartbeats are arriving: %+v", st)
	}

	st := waitLockState(t, ctrl, true, 2*time.Second)
	if st.LockReason != LockReasonDisconnect {
		t.Fatalf("lock reason = %q, want %q", st.LockReason, LockReasonDisconnect)
	}
	if st.Message != DefaultDisconnectLockMessage {
		t.Fatalf("unexpected lock message: %q", st.Message)
	}
	backend.mu.Lock()
	enabled := backend.enabled
	backend.mu.Unlock()
	if !enabled {
		t.Fatal("lock backend was not enabled")
	}

	// The first teacher heartbeat after reconnection releases the lock.
	ctrl.NotifyTeacherHeartbeat()
	st = ctrl.State()
	if st.Locked || st.UnlockReason != UnlockReasonConnectionRestored {
		t.Fatalf("expected connection-restored unlock, got %+v", st)
	}
	backend.mu.Lock()
	enabled = backend.enabled
	disabled := backend.disables
	backend.mu.Unlock()
	if enabled || disabled == 0 {
		t.Fatalf("backend not released: enabled=%v disables=%d", enabled, disabled)
	}

	// Loss again must lock again.
	waitLockState(t, ctrl, true, 2*time.Second)
}

func TestLockOnDisconnectStaysUnlockedWhileHeartbeatsArrive(t *testing.T) {
	ctrl := NewScreenLockController(LockOptions{Backend: &mockLockBackend{}})
	defer ctrl.Close()
	ctrl.ConfigureDisconnectLock(true, 90*time.Millisecond)
	for i := 0; i < 6; i++ {
		time.Sleep(35 * time.Millisecond)
		ctrl.NotifyTeacherHeartbeat()
		if st := ctrl.State(); st.Locked {
			t.Fatalf("locked while heartbeats kept arriving (iteration %d): %+v", i, st)
		}
	}
	waitLockState(t, ctrl, true, 2*time.Second)
}

func TestLockOnDisconnectKeepsTeacherLockAndSuspendsAutoUnlock(t *testing.T) {
	ctrl := NewScreenLockController(LockOptions{
		Backend:           &mockLockBackend{},
		DisconnectTimeout: 40 * time.Millisecond,
	})
	defer ctrl.Close()
	ctrl.ConfigureDisconnectLock(true, 40*time.Millisecond)
	if err := ctrl.SetLocked(true, "课堂练习中"); err != nil {
		t.Fatal(err)
	}
	if st := ctrl.State(); st.LockReason != LockReasonTeacher {
		t.Fatalf("lock reason = %q, want %q", st.LockReason, LockReasonTeacher)
	}
	// Even after both the teacher-lock auto-unlock timeout and the disconnect
	// timeout elapsed, a teacher lock stays in place while the mode is on.
	time.Sleep(180 * time.Millisecond)
	if st := ctrl.State(); !st.Locked || st.LockReason != LockReasonTeacher {
		t.Fatalf("teacher lock was released while lock-on-disconnect was on: %+v", st)
	}
	// A heartbeat does not lift a teacher lock, and the lock message stays.
	ctrl.NotifyTeacherHeartbeat()
	if st := ctrl.State(); !st.Locked || st.Message != "课堂练习中" {
		t.Fatalf("heartbeat changed a teacher lock: %+v", st)
	}
	if err := ctrl.SetLocked(false, ""); err != nil {
		t.Fatal(err)
	}
	if st := ctrl.State(); st.Locked {
		t.Fatalf("teacher unlock failed: %+v", st)
	}
}

func TestLockOnDisconnectDisableReleasesDisconnectLockAndRestoresLegacy(t *testing.T) {
	backend := &mockLockBackend{}
	ctrl := NewScreenLockController(LockOptions{
		Backend:           backend,
		DisconnectTimeout: 40 * time.Millisecond,
	})
	defer ctrl.Close()
	ctrl.ConfigureDisconnectLock(true, 40*time.Millisecond)
	waitLockState(t, ctrl, true, 2*time.Second)

	ctrl.ConfigureDisconnectLock(false, 40*time.Millisecond)
	st := ctrl.State()
	if st.Locked || st.UnlockReason != UnlockReasonDisconnectLockDisabled {
		t.Fatalf("disabling lock-on-disconnect did not release the lock: %+v", st)
	}
	backend.mu.Lock()
	enabled := backend.enabled
	backend.mu.Unlock()
	if enabled {
		t.Fatal("backend still enabled after disabling the mode")
	}
	// The legacy safeguard is back: a teacher lock auto-unlocks when the
	// teacher has been silent for DisconnectTimeout.
	if err := ctrl.SetLocked(true, "x"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(30 * time.Millisecond)
	if !ctrl.CheckDisconnectTimeout() {
		// Allow the real timer a little more room before concluding.
		deadline := time.Now().Add(2 * time.Second)
		unlocked := false
		for time.Now().Before(deadline) {
			if st := ctrl.State(); !st.Locked && st.UnlockReason == UnlockReasonDisconnectTimeout {
				unlocked = true
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		if !unlocked {
			t.Fatalf("legacy disconnect-timeout auto-unlock did not come back: %+v", ctrl.State())
		}
	}
}

func TestLockOnDisconnectLocalPasswordUnlockGivesGraceUntilNextHeartbeat(t *testing.T) {
	ctrl := NewScreenLockController(LockOptions{Backend: &mockLockBackend{}})
	defer ctrl.Close()
	ctrl.ConfigureDisconnectLock(true, 40*time.Millisecond)
	waitLockState(t, ctrl, true, 2*time.Second)

	if err := ctrl.UnlockFromLocalPassword(); err != nil {
		t.Fatal(err)
	}
	if st := ctrl.State(); st.Locked || st.UnlockReason != UnlockReasonEmergencyPassword {
		t.Fatalf("local password unlock failed: %+v", st)
	}
	time.Sleep(120 * time.Millisecond)
	if st := ctrl.State(); st.Locked {
		t.Fatalf("password-unlocked screen re-locked immediately: %+v", st)
	}
	// Once the teacher talks to the student again the watchdog resumes.
	ctrl.NotifyTeacherHeartbeat()
	waitLockState(t, ctrl, true, 2*time.Second)
}
