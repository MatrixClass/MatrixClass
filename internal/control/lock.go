package control

import (
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"sync"
	"time"
)

var (
	ErrInvalidEmergencyPassword = errors.New("control: invalid emergency unlock password")
)

// DefaultEmergencyPassword is used by the student runtime when the teacher
// has not provisioned a site-specific emergency password.
const DefaultEmergencyPassword = "nexlab-unlock"

// Optional lock-on-disconnect mode (teacher policy): when the student has not
// heard from the teacher for LockOnDisconnectAfter, the screen locks; the first
// teacher heartbeat after reconnection releases that lock again.
const (
	// DefaultLockOnDisconnectAfter is used when a policy enables the mode
	// without a positive timeout. The teacher pings every 3 seconds.
	DefaultLockOnDisconnectAfter = 10 * time.Second
	// MaxLockOnDisconnectAfter bounds the configurable heartbeat timeout.
	MaxLockOnDisconnectAfter = 10 * time.Minute
	// DefaultDisconnectLockMessage is shown on the screen while the student is
	// cut off from the teacher.
	DefaultDisconnectLockMessage = "与教师机的连接已断开，请检查网络。恢复连接后将自动解锁。"

	// LockReasonTeacher marks a lock requested by the teacher (teacher lock or
	// teacher policy), LockReasonDisconnect one raised locally because the
	// teacher connection was lost.
	LockReasonTeacher    = "teacher"
	LockReasonDisconnect = "disconnect"

	UnlockReasonTeacher                = "teacher_unlock"
	UnlockReasonEmergencyPassword      = "emergency_password"
	UnlockReasonConnectionRestored     = "connection_restored"
	UnlockReasonDisconnectLockDisabled = "disconnect_lock_disabled"
)

type LockState struct {
	Locked          bool      `json:"locked"`
	Message         string    `json:"message"`
	LockReason      string    `json:"lock_reason,omitempty"`
	LockedAt        time.Time `json:"locked_at,omitempty"`
	LastHeartbeat   time.Time `json:"last_heartbeat,omitempty"`
	UnlockReason    string    `json:"unlock_reason,omitempty"`
	EmergencyActive bool      `json:"emergency_active"`
}

type LockBackend interface {
	EnableLock(message string) error
	DisableLock() error
	UpdateMessage(message string) error
}

type OverlayHooks struct {
	OnShow   func(message string)
	OnHide   func()
	OnUpdate func(message string)
}

// DefaultLockDisconnectTimeout is applied when LockOptions.DisconnectTimeout is
// zero so a locked student cannot stay locked forever after the teacher
// disappears. The teacher pings every few seconds, so this leaves a wide margin.
// Pass a negative DisconnectTimeout to disable the auto-unlock explicitly.
const DefaultLockDisconnectTimeout = 2 * time.Minute

// UnlockReasonDisconnectTimeout is reported in LockState.UnlockReason when the
// lock is released because no teacher heartbeat arrived within the timeout.
const UnlockReasonDisconnectTimeout = "disconnect_timeout"

type LockOptions struct {
	Backend           LockBackend
	Overlays          OverlayHooks
	EmergencyPassHash *[32]byte
	EmergencyPassword string
	DisconnectTimeout time.Duration
	OnStateChange     func(LockState)
	Now               func() time.Time
}

type ScreenLockController struct {
	mu                sync.Mutex
	backend           LockBackend
	locked            bool
	message           string
	lockedAt          time.Time
	lastHeartbeat     time.Time
	unlockReason      string
	emergencyPassHash [32]byte
	hasEmergencyPass  bool
	disconnectTimeout time.Duration
	timer             *time.Timer
	timerGen          uint64
	lockReason        string
	lockOnDisconnect  bool
	// lockOnDisconnectAfter is how long the teacher may stay silent before the
	// screen locks while lockOnDisconnect is enabled.
	lockOnDisconnectAfter time.Duration
	disconnectTimer       *time.Timer
	disconnectTimerGen    uint64
	onStateChange         func(LockState)
	nowFn                 func() time.Time
	closed                bool
}

func HashPasswordSHA256(password string) [32]byte {
	return sha256.Sum256([]byte(password))
}

func NewScreenLockController(opts LockOptions) *ScreenLockController {
	backend := opts.Backend
	if backend == nil {
		backend = newPlatformLockBackend(opts.Overlays)
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	disconnectTimeout := opts.DisconnectTimeout
	if disconnectTimeout == 0 {
		disconnectTimeout = DefaultLockDisconnectTimeout
	}
	c := &ScreenLockController{
		backend:               backend,
		disconnectTimeout:     disconnectTimeout,
		lockOnDisconnectAfter: DefaultLockOnDisconnectAfter,
		onStateChange:         opts.OnStateChange,
		nowFn:                 nowFn,
		lastHeartbeat:         nowFn(),
	}
	if opts.EmergencyPassHash != nil {
		c.emergencyPassHash = *opts.EmergencyPassHash
		c.hasEmergencyPass = true
	} else if opts.EmergencyPassword != "" {
		c.emergencyPassHash = HashPasswordSHA256(opts.EmergencyPassword)
		c.hasEmergencyPass = true
	}
	return c
}

func (c *ScreenLockController) SetEmergencyPassword(password string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if password == "" {
		c.emergencyPassHash = [32]byte{}
		c.hasEmergencyPass = false
		return
	}
	c.emergencyPassHash = HashPasswordSHA256(password)
	c.hasEmergencyPass = true
}

func (c *ScreenLockController) SetEmergencyPasswordHash(hash [32]byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.emergencyPassHash = hash
	c.hasEmergencyPass = true
}

func (c *ScreenLockController) VerifyEmergencyPassword(password string) bool {
	c.mu.Lock()
	hasPass := c.hasEmergencyPass
	expected := c.emergencyPassHash
	c.mu.Unlock()

	if !hasPass || password == "" {
		return false
	}
	actual := HashPasswordSHA256(password)
	return subtle.ConstantTimeCompare(actual[:], expected[:]) == 1
}

func (c *ScreenLockController) SetDisconnectTimeout(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.disconnectTimeout = d
	if c.locked {
		c.resetTimerLocked()
	}
}

func (c *ScreenLockController) SetLocked(locked bool, message string) error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	if locked {
		return c.lockWithReasonLocked(message, LockReasonTeacher)
	}
	return c.unlockWithReason(UnlockReasonTeacher)
}

// lockWithReasonLocked raises the screen lock. c.mu must be held; it is
// released before returning.
func (c *ScreenLockController) lockWithReasonLocked(message, reason string) error {
	now := c.nowFn()
	wasLocked := c.locked
	c.locked = true
	c.message = message
	c.lockReason = reason
	c.unlockReason = ""
	if !wasLocked {
		c.lockedAt = now
	}
	if reason != LockReasonDisconnect {
		// A teacher message is a sign of life; keep the heartbeat fresh so the
		// auto-unlock timer starts from now.
		c.lastHeartbeat = now
	}
	c.stopTimerLocked()
	if reason != LockReasonDisconnect {
		// No-op while lockOnDisconnect is enabled (resetTimerLocked checks it).
		c.resetTimerLocked()
	}
	backend := c.backend
	cb := c.onStateChange
	state := c.snapshotLocked()
	c.mu.Unlock()

	var err error
	if wasLocked {
		err = backend.UpdateMessage(message)
	} else {
		err = backend.EnableLock(message)
	}
	if err != nil {
		if !wasLocked {
			c.mu.Lock()
			c.locked = false
			c.message = ""
			c.lockReason = ""
			c.stopTimerLocked()
			c.mu.Unlock()
		}
		return err
	}
	if cb != nil {
		cb(state)
	}
	return nil
}

func (c *ScreenLockController) EmergencyUnlock(password string) (bool, error) {
	if !c.VerifyEmergencyPassword(password) {
		return false, ErrInvalidEmergencyPassword
	}
	c.mu.Lock()
	if !c.locked {
		c.mu.Unlock()
		return true, nil
	}
	err := c.unlockWithReason(UnlockReasonEmergencyPassword)
	return err == nil, err
}

// UnlockFromLocalPassword releases the screen lock after the student client
// verified its locally configured exit password. Unlike a teacher unlock this
// does not restart the disconnect watchdog immediately: the student gets a
// grace period until the next teacher heartbeat re-arms it.
func (c *ScreenLockController) UnlockFromLocalPassword() error {
	c.mu.Lock()
	if c.closed || !c.locked {
		c.mu.Unlock()
		return nil
	}
	return c.unlockWithReason(UnlockReasonEmergencyPassword)
}

// ConfigureDisconnectLock enables or disables the optional lock-on-disconnect
// mode. after is how long the teacher may stay silent (no heartbeat) before
// the screen locks; values <= 0 select DefaultLockOnDisconnectAfter.
//
// While the mode is on, the legacy safeguard that unlocks a teacher-locked
// screen after DisconnectTimeout is suspended: the screen stays locked until
// the teacher connection returns or the teacher (or a local password)
// explicitly unlocks it.
func (c *ScreenLockController) ConfigureDisconnectLock(enabled bool, after time.Duration) {
	if after <= 0 {
		after = DefaultLockOnDisconnectAfter
	}
	if after > MaxLockOnDisconnectAfter {
		after = MaxLockOnDisconnectAfter
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	if c.lockOnDisconnect == enabled && (!enabled || c.lockOnDisconnectAfter == after) {
		c.mu.Unlock()
		return
	}
	c.lockOnDisconnect = enabled
	c.lockOnDisconnectAfter = after
	c.stopDisconnectTimerLocked()
	if !enabled {
		if c.locked && c.lockReason == LockReasonDisconnect {
			_ = c.unlockWithReason(UnlockReasonDisconnectLockDisabled)
			return
		}
		if c.locked {
			// Resume the legacy auto-unlock safeguard for a teacher lock.
			c.resetTimerLocked()
		}
		c.mu.Unlock()
		return
	}
	// Turning the mode on: suspend the legacy auto-unlock timer so a screen
	// locked by the teacher is not released while the connection is down.
	c.stopTimerLocked()
	c.scheduleDisconnectWatchLocked()
	c.mu.Unlock()
}

// DisconnectLockEnabled reports whether the optional lock-on-disconnect mode is
// active and after how long without a teacher heartbeat it locks.
func (c *ScreenLockController) DisconnectLockEnabled() (bool, time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lockOnDisconnect, c.lockOnDisconnectAfter
}

// unlockWithReason must be called with c.mu held; it releases c.mu before returning.
func (c *ScreenLockController) unlockWithReason(reason string) error {
	wasLocked := c.locked
	c.locked = false
	c.message = ""
	c.lockReason = ""
	c.unlockReason = reason
	c.stopTimerLocked()
	if reason == UnlockReasonTeacher {
		c.lastHeartbeat = c.nowFn()
	}
	if c.lockOnDisconnect && !c.closed && reason != UnlockReasonEmergencyPassword && reason != UnlockReasonDisconnectLockDisabled {
		// Keep watching: after teacher unlock / restored connection the screen
		// must lock again if the connection drops a second time.
		c.scheduleDisconnectWatchLocked()
	} else {
		c.stopDisconnectTimerLocked()
	}
	backend := c.backend
	cb := c.onStateChange
	state := c.snapshotLocked()
	c.mu.Unlock()

	if wasLocked {
		if err := backend.DisableLock(); err != nil {
			return err
		}
	}
	if cb != nil && wasLocked {
		cb(state)
	}
	return nil
}

func (c *ScreenLockController) NotifyTeacherHeartbeat() {
	c.mu.Lock()
	c.lastHeartbeat = c.nowFn()
	if c.locked && c.lockOnDisconnect && c.lockReason == LockReasonDisconnect {
		// Communication with the teacher is back: release the disconnect lock.
		_ = c.unlockWithReason(UnlockReasonConnectionRestored)
		return
	}
	if c.locked {
		c.resetTimerLocked()
	}
	c.scheduleDisconnectWatchLocked()
	c.mu.Unlock()
}

func (c *ScreenLockController) CheckDisconnectTimeout() bool {
	c.mu.Lock()
	if !c.locked || c.disconnectTimeout <= 0 || c.lockOnDisconnect {
		c.mu.Unlock()
		return false
	}
	if c.nowFn().Sub(c.lastHeartbeat) < c.disconnectTimeout {
		c.mu.Unlock()
		return false
	}
	_ = c.unlockWithReason(UnlockReasonDisconnectTimeout)
	return true
}

// SetOnStateChange replaces the state-change callback (invoked after lock,
// teacher unlock, emergency unlock and disconnect-timeout unlock).
func (c *ScreenLockController) SetOnStateChange(cb func(LockState)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.onStateChange = cb
}

func (c *ScreenLockController) State() LockState {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.snapshotLocked()
}

func (c *ScreenLockController) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	wasLocked := c.locked
	c.locked = false
	c.lockReason = ""
	c.stopTimerLocked()
	c.stopDisconnectTimerLocked()
	backend := c.backend
	c.mu.Unlock()

	if wasLocked {
		return backend.DisableLock()
	}
	return nil
}

func (c *ScreenLockController) snapshotLocked() LockState {
	return LockState{
		Locked:          c.locked,
		Message:         c.message,
		LockReason:      c.lockReason,
		LockedAt:        c.lockedAt,
		LastHeartbeat:   c.lastHeartbeat,
		UnlockReason:    c.unlockReason,
		EmergencyActive: c.hasEmergencyPass,
	}
}

func (c *ScreenLockController) resetTimerLocked() {
	c.stopTimerLocked()
	if c.disconnectTimeout <= 0 || c.closed || c.lockOnDisconnect {
		return
	}
	c.armTimerLocked(c.disconnectTimeout, c.timerGen)
}

func (c *ScreenLockController) armTimerLocked(after time.Duration, gen uint64) {
	c.timer = time.AfterFunc(after, func() {
		c.onDisconnectTimer(gen)
	})
}

// onDisconnectTimer unlocks when the heartbeat is stale, or re-arms the timer for
// the remaining time (e.g. when an injected clock lags real time) so the
// auto-unlock can never be silently dropped while locked.
func (c *ScreenLockController) onDisconnectTimer(gen uint64) {
	c.mu.Lock()
	if gen != c.timerGen || !c.locked || c.closed || c.disconnectTimeout <= 0 {
		c.mu.Unlock()
		return
	}
	remaining := c.disconnectTimeout - c.nowFn().Sub(c.lastHeartbeat)
	if remaining > 0 {
		if remaining < 10*time.Millisecond {
			remaining = 10 * time.Millisecond
		}
		c.armTimerLocked(remaining, gen)
		c.mu.Unlock()
		return
	}
	_ = c.unlockWithReason(UnlockReasonDisconnectTimeout)
}

func (c *ScreenLockController) stopTimerLocked() {
	c.timerGen++
	if c.timer != nil {
		c.timer.Stop()
		c.timer = nil
	}
}

// scheduleDisconnectWatchLocked arms the lock-on-disconnect watchdog to fire
// once the teacher has been silent for lockOnDisconnectAfter. It must be called
// with c.mu held.
func (c *ScreenLockController) scheduleDisconnectWatchLocked() {
	c.stopDisconnectTimerLocked()
	if !c.lockOnDisconnect || c.closed {
		return
	}
	delay := c.lockOnDisconnectAfter - c.nowFn().Sub(c.lastHeartbeat)
	if delay < 10*time.Millisecond {
		delay = 10 * time.Millisecond
	}
	c.armDisconnectTimerLocked(delay, c.disconnectTimerGen)
}

func (c *ScreenLockController) armDisconnectTimerLocked(after time.Duration, gen uint64) {
	c.disconnectTimer = time.AfterFunc(after, func() {
		c.onDisconnectWatch(gen)
	})
}

func (c *ScreenLockController) stopDisconnectTimerLocked() {
	c.disconnectTimerGen++
	if c.disconnectTimer != nil {
		c.disconnectTimer.Stop()
		c.disconnectTimer = nil
	}
}

// onDisconnectWatch locks the screen once the teacher heartbeat is stale. It
// re-arms for the remaining time when the injected clock lags real time, so
// the lock can never be silently dropped.
func (c *ScreenLockController) onDisconnectWatch(gen uint64) {
	c.mu.Lock()
	if gen != c.disconnectTimerGen || c.closed || !c.lockOnDisconnect {
		c.mu.Unlock()
		return
	}
	remaining := c.lockOnDisconnectAfter - c.nowFn().Sub(c.lastHeartbeat)
	if remaining > 0 {
		if remaining < 10*time.Millisecond {
			remaining = 10 * time.Millisecond
		}
		c.armDisconnectTimerLocked(remaining, gen)
		c.mu.Unlock()
		return
	}
	if c.locked {
		// Already locked (e.g. by the teacher); nothing to change.
		c.mu.Unlock()
		return
	}
	c.disconnectTimer = nil
	_ = c.lockWithReasonLocked(DefaultDisconnectLockMessage, LockReasonDisconnect)
}
