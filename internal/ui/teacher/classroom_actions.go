package teacher

import (
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"nexlab/internal/core"
	"nexlab/internal/protocol"
)

func (a *App) ToggleBroadcast() {
	a.broadcasting = !a.broadcasting
	a.applyBroadcastState()
}

func (a *App) applyBroadcastState() {
	a.syncRuntimeFlags()
	targets, active := a.BroadcastTargets()
	if a.broadcasting {
		if !active {
			a.broadcastAudience.Store(&targets)
		}
		cfg := a.CurrentBroadcastConfig()
		a.setBroadcastHealth(core.BroadcastHealth{Active: true, Healthy: true, Message: "等待首帧", UpdatedAt: time.Now().UnixMilli()})
		a.activeModeLabel = "屏幕广播"
		a.statusNote = fmt.Sprintf("正在向全班广播教师屏幕 (%s)", cfg.Mode)
		a.sendControlEnvelope(protocol.MsgBroadcastStart, cfg, targets)
	} else {
		a.broadcastAudience.Store(nil)
		a.setBroadcastHealth(core.BroadcastHealth{})
		a.activeModeLabel = "待机监听"
		a.statusNote = "已停止屏幕广播"
		a.sendControlEnvelope(protocol.MsgBroadcastStop, nil, targets)
	}
}

func (a *App) BroadcastTargets() ([]string, bool) {
	if targets := a.broadcastAudience.Load(); targets != nil {
		return slices.Clone(*targets), true
	}
	return nil, false
}

func (a *App) BroadcastingTo(id string) bool {
	targets, active := a.BroadcastTargets()
	return active && (targets == nil || slices.Contains(targets, id))
}

func (a *App) startTargetedBroadcast(ids []string) {
	if len(ids) == 0 {
		return
	}
	if prior, active := a.BroadcastTargets(); active {
		a.sendControlEnvelope(protocol.MsgBroadcastStop, nil, prior)
	}
	targets := slices.Clone(ids)
	a.broadcastAudience.Store(&targets)
	a.broadcasting = true
	a.applyBroadcastState()
	a.statusNote = fmt.Sprintf("正在向 %d 台学生广播屏幕", len(targets))
}

func (a *App) CurrentBroadcastConfig() core.BroadcastConfig {
	// 窗口模式广播就是不强制全屏；不勾选就是全屏广播并强制学生端全屏。
	mode := core.BroadcastFullScreen
	forceFullscreen := true
	if a.broadcastWindowedFlag.Load() {
		mode = core.BroadcastWindowed
		forceFullscreen = false
	}
	cfg := core.BroadcastConfig{
		Mode:            mode,
		WithAudio:       true,
		FPS:             int(a.broadcastFPSValue.Load()),
		Quality:         int(a.broadcastQualValue.Load()),
		UseMulticast:    a.mcastFlag.Load(),
		SourceID:        a.teacherID,
		ForceFullscreen: forceFullscreen,
	}
	// 只有明确选了多块屏才进入多路流；空切片/单主屏保持旧协议，旧版学生端也能收。
	if screens := a.broadcastScreensFlag.Load(); screens != nil {
		selected := append([]int(nil), (*screens)...)
		sort.Ints(selected)
		if len(selected) > 1 {
			cfg.Screens = selected
		}
	}
	return cfg
}

func (a *App) ToggleVoice() {
	a.voiceActive = !a.voiceActive
	a.applyVoiceState()
}

func (a *App) applyVoiceState() {
	a.syncRuntimeFlags()
	if a.voiceActive {
		a.activeModeLabel = "语音广播"
		a.statusNote = "全班语音广播开启中"
		a.sendControlEnvelope(protocol.MsgVoiceControl, map[string]any{"enabled": true, "volume": a.volume / 100.0}, nil)
	} else {
		a.activeModeLabel = "待机监听"
		a.statusNote = "语音广播已关闭"
		a.sendControlEnvelope(protocol.MsgVoiceControl, map[string]any{"enabled": false}, nil)
	}
}

func (a *App) ToggleStudentDemo(studentID string) {
	if a.studentDemoID != "" {
		prev := a.studentDemoID
		a.studentDemoID = ""
		a.activeModeLabel = "待机监听"
		a.statusNote = "已结束学生演示"
		a.sendControlEnvelope(protocol.MsgStudentDemoReq, map[string]any{"active": false, "student_id": prev}, []string{prev})
		a.sendControlEnvelope(protocol.MsgBroadcastStop, nil, nil)
		return
	}
	if studentID == "" {
		a.statusNote = "请先选择一台学生机作为演示者"
		return
	}
	a.studentDemoID = studentID
	a.activeModeLabel = "学生演示"
	a.statusNote = "正在全班转播学生演示: " + studentID
	a.sendControlEnvelope(protocol.MsgStudentDemoReq, map[string]any{"active": true, "student_id": studentID}, []string{studentID})
	var viewers []string
	for _, st := range a.listStudents() {
		if st.ID != studentID && st.Status != core.StatusOffline {
			viewers = append(viewers, st.ID)
		}
	}
	if len(viewers) > 0 {
		a.sendControlEnvelope(protocol.MsgBroadcastStart, core.BroadcastConfig{
			Mode:         core.BroadcastWindowed,
			WithAudio:    false,
			FPS:          15,
			Quality:      int(a.monitorQual),
			UseMulticast: a.useMulticast,
			SourceID:     studentID,
		}, viewers)
	}
}

func (a *App) ToggleMonitor() {
	a.monitoring = !a.monitoring
	a.applyMonitorState()
}

func (a *App) applyMonitorState() {
	if a.monitoring {
		a.mainTab = TabMonitorWall
		a.activeModeLabel = "屏幕监控"
		a.statusNote = fmt.Sprintf("屏幕监控墙运行中 (%d FPS, 画质 %d%%)", int(a.monitorFPS), int(a.monitorQual))
	} else {
		a.activeModeLabel = "待机监听"
		a.statusNote = "已停止屏幕监控"
	}
	a.sendMonitorConfig()
}

func (a *App) MonitoringStudent(id string) bool {
	targets := a.monitorAudience.Load()
	return targets != nil && (len(*targets) == 0 || slices.Contains(*targets, id))
}

func (a *App) startTargetedMonitor(ids []string) {
	if len(ids) == 0 {
		return
	}
	if a.monitoring {
		a.monitoring = false
		a.sendMonitorConfig()
	}
	targets := slices.Clone(ids)
	a.monitorAudience.Store(&targets)
	a.monitoring = true
	a.applyMonitorState()
	a.statusNote = fmt.Sprintf("正在监控 %d 台学生屏幕", len(ids))
}

func (a *App) sendMonitorConfig() {
	var targets []string
	if current := a.monitorAudience.Load(); current != nil {
		targets = *current
	}
	if a.monitoring {
		a.monitorAudience.Store(&targets)
	} else {
		a.monitorAudience.Store(nil)
	}
	a.monitorFPSValue.Store(int64(a.monitorFPS))
	a.qualValue.Store(int64(a.monitorQual))
	fps := int(a.monitorFPS)
	if !a.monitoring {
		fps = 0
	}
	a.sendControlEnvelope(protocol.MsgMonitorControl, struct {
		Active bool `json:"active"`
		core.MonitorConfig
	}{
		Active: a.monitoring,
		MonitorConfig: core.MonitorConfig{
			TargetIDs: targets,
			FPS:       fps,
			Quality:   int(a.monitorQual),
			Width:     320,
			Height:    180,
		},
	}, targets)
}

func (a *App) ToggleScreenLock() {
	targets := a.targetStudentIDs()
	a.setScreenLockTargets(!a.targetsLocked(targets), targets)
}

func (a *App) applyScreenLock() {
	a.ToggleScreenLock()
}

// targetsLocked reports whether every target (or the whole class when
// targets is empty) is currently locked.
func (a *App) targetsLocked(targets []string) bool {
	a.lockMu.RLock()
	defer a.lockMu.RUnlock()
	if len(targets) == 0 {
		return a.lockAll
	}
	for _, id := range targets {
		if !a.lockAll && !a.lockedIDs[id] {
			return false
		}
	}
	return true
}

func (a *App) setScreenLockTargets(locked bool, targets []string) {
	a.lockMu.Lock()
	switch {
	case len(targets) == 0:
		a.lockAll = locked
		a.lockedIDs = make(map[string]bool)
	case locked:
		if a.lockedIDs == nil {
			a.lockedIDs = make(map[string]bool)
		}
		for _, id := range targets {
			a.lockedIDs[id] = true
		}
	default:
		if a.lockAll {
			// Convert "whole class locked" into an explicit set minus targets.
			a.lockAll = false
			a.lockedIDs = make(map[string]bool)
			for _, st := range a.listStudents() {
				a.lockedIDs[st.ID] = true
			}
		}
		for _, id := range targets {
			delete(a.lockedIDs, id)
		}
	}
	a.lockMessageSnap = a.lockMessage
	a.screenLocked = a.lockAll || len(a.lockedIDs) > 0
	a.lockMu.Unlock()
	if locked {
		a.activeModeLabel = "黑屏锁屏"
		if len(targets) > 1 {
			a.statusNote = fmt.Sprintf("已对选中的 %d 台学生执行黑屏锁定", len(targets))
		} else {
			a.statusNote = "已对目标学生执行黑屏肃静锁定"
		}
	} else {
		a.activeModeLabel = "待机监听"
		a.statusNote = "已解除学生端屏幕锁定"
	}
	a.sendControlEnvelope(protocol.MsgScreenLock, map[string]any{
		"locked":  locked,
		"message": a.lockMessage,
	}, targets)
}

func (a *App) StartCheckIn() {
	if a.opts.Classroom != nil {
		a.opts.Classroom.StartCheckIn()
	}
	a.checkInActive.Store(true)
	a.mainTab = TabCheckIn
	a.statusNote = "已发起课堂点名签到，等待学生提交"
	a.sendControlEnvelope(protocol.MsgCheckInStart, map[string]any{"channel": a.channel, "roster": a.RosterEntries()}, nil)
}

// RosterEntries is the class roster parsed from the settings text; it rides on
// every check-in start so the student can pick themselves from the list.
func (a *App) RosterEntries() []core.RosterEntry {
	return core.ParseRoster(a.rosterInput)
}

// CheckInActive reports whether a check-in round is running. The register
// handler reads it from a transport goroutine to re-push the roster to a
// client that reconnects mid-round.
func (a *App) CheckInActive() bool { return a.checkInActive.Load() }

func (a *App) ApproveHandRaise(studentID string) {
	if a.opts.Classroom != nil {
		a.opts.Classroom.RaiseHand(studentID, false)
	}
	a.sendControlEnvelope(protocol.MsgHandClear, map[string]any{"student_id": studentID, "approved": true}, []string{studentID})
	if a.studentDemoID != studentID {
		if a.studentDemoID != "" {
			// Stops the current demo and notifies the previous presenter.
			a.ToggleStudentDemo("")
		}
		a.ToggleStudentDemo(studentID)
	}
	a.statusNote = "已批准举手学生演示: " + studentID
}

func (a *App) clearAllHands() {
	for _, st := range a.listStudents() {
		if st.HandRaised && a.opts.Classroom != nil {
			a.opts.Classroom.RaiseHand(st.ID, false)
		}
	}
	a.statusNote = "已清空全部举手状态"
}

func (a *App) SendChatMessage() {
	text := strings.TrimSpace(a.chatInput)
	if text == "" {
		return
	}
	if a.opts.Classroom != nil {
		msg := core.ChatMessage{
			ID:        fmt.Sprintf("chat-%d", time.Now().UnixNano()),
			SenderID:  a.teacherID,
			Sender:    a.teacherName,
			Text:      text,
			CreatedAt: time.Now(),
		}
		a.opts.Classroom.AddChat(msg)
		if a.store != nil {
			_ = a.store.SaveChat(msg)
		}
	}
	a.sendControlEnvelope(protocol.MsgChat, core.ChatMessage{
		SenderID: a.teacherID,
		Sender:   a.teacherName,
		Text:     text,
	}, nil)
	a.chatInput = ""
	a.statusNote = "已发送课堂公告消息"
}

const (
	// defaultDisconnectLockSeconds matches control.DefaultLockOnDisconnectAfter.
	defaultDisconnectLockSeconds = 10
	minDisconnectLockSeconds     = 5
	maxDisconnectLockSeconds     = 600
)

// disconnectLockTimeoutSeconds parses the policy panel's heartbeat timeout
// input. Empty or invalid values fall back to 10s; the result is clamped to
// 5..600 seconds (the control layer caps it at 10 minutes as well).
func (a *App) disconnectLockTimeoutSeconds() int {
	v, err := strconv.Atoi(strings.TrimSpace(a.lockOnDisconnectTimeout))
	if err != nil || v <= 0 {
		v = defaultDisconnectLockSeconds
	}
	if v < minDisconnectLockSeconds {
		v = minDisconnectLockSeconds
	}
	if v > maxDisconnectLockSeconds {
		v = maxDisconnectLockSeconds
	}
	return v
}

func (a *App) ApplyClassroomPolicy() {
	a.policyActive = true
	rule := core.PolicyRule{
		Mode:             a.policyMode,
		BlockedApps:      splitCSV(a.blockedAppsInput),
		AllowedApps:      splitCSV(a.allowedAppsInput),
		VerifySignatures: a.verifySignatures,
		RestartOnGiveUp:  a.restartOnGiveUp,
		BlockedDomains:   splitCSV(a.blockedSitesInput),
		AllowedDomains:   splitCSV(a.allowedSitesInput),
		LockScreen:       a.ScreenLockAll(),
		LockMessage:      a.lockMessage,
		LockOnDisconnect: a.lockOnDisconnect,
	}
	if a.lockOnDisconnect {
		rule.LockOnDisconnectAfter = a.disconnectLockTimeoutSeconds()
	}
	// The policy targets student machines only; opts.Control is the teacher's
	// own machine and must not be locked or have processes killed.
	a.savePersistedSettings()
	a.publishPolicy(rule)
	a.statusNote = "已请求下发策略，逐台结果见管控策略"
}

func (a *App) RevokeClassroomPolicy() {
	a.policyActive = false
	// Revoking the class policy releases every per-student "禁止上网" flag too.
	a.policyMu.Lock()
	a.noInternetIDs = nil
	a.policyMu.Unlock()
	rule := core.PolicyRule{
		Mode:        "off",
		LockScreen:  a.ScreenLockAll(),
		LockMessage: a.lockMessage,
		// Revoking the policy also turns off the optional lock-on-disconnect.
		LockOnDisconnect: false,
	}
	a.savePersistedSettings()
	a.publishPolicy(rule)
	a.statusNote = "已请求撤销策略，逐台结果见管控策略"
}

// setInternetBlockTargets applies the per-student "禁止上网/允许上网" toggle
// for targets and republishes the policy so students react immediately.
// Without an active class policy a neutral "off" rule carries the flag.
func (a *App) setInternetBlockTargets(blocked bool, targets []string) {
	if len(targets) == 0 {
		return
	}
	a.policyMu.Lock()
	if a.noInternetIDs == nil {
		a.noInternetIDs = make(map[string]bool)
	}
	for _, id := range targets {
		if blocked {
			a.noInternetIDs[id] = true
		} else {
			delete(a.noInternetIDs, id)
		}
	}
	rule := a.policySnapshot
	if a.policyRequest == "" {
		rule = core.PolicyRule{Mode: "off"}
	}
	a.policyMu.Unlock()
	a.publishPolicy(rule)
	if blocked {
		if len(targets) > 1 {
			a.statusNote = fmt.Sprintf("已对选中的 %d 台学生禁止上网", len(targets))
		} else {
			a.statusNote = "已对目标学生禁止上网（网页访问由学生端过滤）"
		}
	} else {
		if len(targets) > 1 {
			a.statusNote = fmt.Sprintf("已恢复选中的 %d 台学生上网", len(targets))
		} else {
			a.statusNote = "已恢复目标学生上网"
		}
	}
}

func (a *App) ExecutePower(action core.PowerAction) {
	a.ExecutePowerTargets(action, a.targetStudentIDs())
}

func (a *App) ExecutePowerTargets(action core.PowerAction, targets []string) {
	a.executePowerTargets(action, targets, core.PowerCommand{})
}

// executePowerTargets sends one power command; cmd carries the countdown
// notice (Message, Seconds) and Force from the remote power dialog.
func (a *App) executePowerTargets(action core.PowerAction, targets []string, cmd core.PowerCommand) {
	if action == core.PowerWake {
		a.wakeStudents(targets)
		return
	}
	payload := map[string]any{
		"action":  action,
		"mac":     "",
		"message": cmd.Message,
		"seconds": cmd.Seconds,
		"force":   cmd.Force,
	}
	if len(targets) == 0 {
		a.sendControlEnvelope(protocol.MsgPowerCommand, payload, nil)
		a.statusNote = fmt.Sprintf("已发送全班电源指令: %s", action)
		return
	}
	macMap := make(map[string]string)
	for _, st := range a.listStudents() {
		macMap[st.ID] = st.MAC
	}
	for _, id := range targets {
		payload["mac"] = macMap[id]
		a.sendControlEnvelope(protocol.MsgPowerCommand, payload, []string{id})
	}
	if len(targets) > 1 {
		a.statusNote = fmt.Sprintf("已对 %d 台学生发送电源指令: %s", len(targets), action)
	} else {
		a.statusNote = fmt.Sprintf("已发送电源指令: %s", action)
	}
}

func (a *App) wakeStudents(targets []string) {
	devices := make(map[string]string)
	for _, id := range targets {
		devices[id] = ""
	}
	for _, st := range a.listStudents() {
		if _, selected := devices[st.ID]; selected || len(targets) == 0 {
			devices[st.ID] = st.MAC
		}
	}
	if len(devices) == 0 {
		a.statusNote = "没有设备记录，请先让学生端连接一次"
		return
	}
	ctx, ok := a.lifecycleContext()
	if !ok {
		return
	}
	send := func() {
		sent, failed, missing := 0, 0, 0
		for _, mac := range devices {
			if ctx.Err() != nil {
				return
			}
			if mac == "" {
				missing++
				continue
			}
			if a.opts.Control == nil || a.opts.Control.ExecutePower(core.PowerCommand{Action: core.PowerWake, MAC: mac}) != nil {
				failed++
				continue
			}
			sent++
		}
		a.SetStatusNote(fmt.Sprintf("唤醒包：已发送 %d 台，失败 %d 台，缺少 MAC %d 台", sent, failed, missing))
	}
	a.mu.Lock()
	if a.lifecycleClosed {
		a.mu.Unlock()
		return
	}
	attached := a.win != nil
	if attached {
		a.lifecycleWG.Add(1)
	}
	a.mu.Unlock()
	if !attached {
		send()
		return
	}
	a.statusNote = "正在发送网络唤醒包…"
	go func() { defer a.lifecycleWG.Done(); send() }()
}

func (a *App) resetStudentExitPassword() {
	targets := a.targetStudentIDs()
	if len(targets) == 0 {
		a.statusNote = "请选择要重置退出密码的学生"
		a.Invalidate()
		return
	}
	a.sendControlEnvelope(protocol.MsgExitPasswordReset, nil, targets)
	a.statusNote = fmt.Sprintf("已向 %d 台学生机发送退出密码重置命令", len(targets))
	a.Invalidate()
}

func (a *App) ClearOfflineStudents() {
	if a.opts.Classroom == nil {
		return
	}
	var removedIDs []string
	for _, st := range a.opts.Classroom.ListStudents() {
		if st.Status == core.StatusOffline {
			removedIDs = append(removedIDs, st.ID)
		}
	}
	if len(removedIDs) == 0 {
		a.statusNote = "当前没有离线电脑需要清除"
		return
	}
	a.mu.Lock()
	for _, id := range removedIDs {
		delete(a.monitorTiles, id)
		delete(a.pendingMonitor, id)
		if a.selectedIDs != nil {
			delete(a.selectedIDs, id)
		}
		if a.selectedID == id {
			a.selectedID = ""
		}
	}
	a.mu.Unlock()

	for _, id := range removedIDs {
		a.opts.Classroom.RemoveStudent(id)
	}
	if a.store != nil {
		_ = a.store.DeleteStudents(removedIDs)
	}
	a.statusNote = fmt.Sprintf("已清除 %d 台离线电脑", len(removedIDs))
}

func (a *App) autoLayoutSeats() {
	type autoLayouter interface {
		AutoLayoutSeats(rows, cols int)
	}
	if al, ok := a.opts.Classroom.(autoLayouter); ok {
		al.AutoLayoutSeats(0, 4)
		a.statusNote = "已按学号自动排列机房座位"
	}
}

func (a *App) swapStudentSeats(idA, idB string) {
	if a.opts.Classroom == nil {
		return
	}
	var stuA, stuB *core.StudentInfo
	for _, s := range a.opts.Classroom.ListStudents() {
		sCopy := s
		if s.ID == idA {
			stuA = &sCopy
		} else if s.ID == idB {
			stuB = &sCopy
		}
	}
	if stuA == nil || stuB == nil {
		return
	}
	a.opts.Classroom.UpdateSeat(stuA.ID, stuB.Seat)
	a.opts.Classroom.UpdateSeat(stuB.ID, stuA.Seat)
	a.statusNote = fmt.Sprintf("已调换座位: %s ↔ %s", stuA.MachineName, stuB.MachineName)
}

// checkInSummary derives the attendance picture from the classroom roster.
// It stays on the teacher side on purpose: attendance is a view of the student
// list, so no new protocol or service method is needed.
type checkInSummary struct {
	Total    int
	Checked  int
	Pending  []core.StudentInfo
	Offline  []core.StudentInfo
	Expected int
}

func (a *App) checkInSummary() checkInSummary {
	var sum checkInSummary
	for _, st := range a.listStudents() {
		sum.Total++
		switch {
		case st.CheckedIn:
			sum.Checked++
		case st.Status == core.StatusOffline:
			sum.Offline = append(sum.Offline, st)
		default:
			sum.Pending = append(sum.Pending, st)
		}
	}
	sum.Expected = sum.Total - len(sum.Offline)
	return sum
}

// EndCheckIn stops the check-in round on the teacher side. Students keep the
// names they have already submitted; no protocol message is required.
func (a *App) EndCheckIn() {
	a.checkInActive.Store(false)
	sum := a.checkInSummary()
	a.statusNote = fmt.Sprintf("点名已结束：已签到 %d / 应到 %d 人", sum.Checked, sum.Expected)
	a.Invalidate()
}

// DismissClass ends the lesson: every student's checked-in identity is wiped
// and persisted so the next class starts anonymous.
func (a *App) DismissClass() {
	a.checkInActive.Store(false)
	if a.opts.Classroom != nil {
		for _, st := range a.opts.Classroom.ListStudents() {
			if st.Name == "" && st.StudentNo == "" && st.ClassName == "" && !st.CheckedIn {
				continue
			}
			st.Name, st.StudentNo, st.ClassName, st.CheckedIn = "", "", "", false
			a.opts.Classroom.UpsertStudent(st)
			if a.store != nil {
				_ = a.store.UpsertStudent(st)
			}
		}
	}
	a.sendControlEnvelope(protocol.MsgClassDismiss, nil, nil)
	a.statusNote = "已下课：已清空本次签到的姓名、学号和班级"
	a.Invalidate()
}

// RemindUncheckedStudents re-pushes the check-in window to the machines that
// have not confirmed yet. Offline machines are skipped (they cannot answer),
// and a single message covers all of them so a 60-seat room is not flooded.
func (a *App) RemindUncheckedStudents() {
	if !a.checkInActive.Load() {
		a.statusNote = "点名还没开始，先点「点名签到」发起一轮"
		a.Invalidate()
		return
	}
	sum := a.checkInSummary()
	if len(sum.Pending) == 0 {
		a.statusNote = fmt.Sprintf("没有待提醒的机位：在线 %d 台都已签到", sum.Expected)
		a.Invalidate()
		return
	}
	ids := make([]string, 0, len(sum.Pending))
	for _, st := range sum.Pending {
		ids = append(ids, st.ID)
	}
	a.sendControlEnvelope(protocol.MsgCheckInStart, map[string]any{"channel": a.channel, "roster": a.RosterEntries()}, ids)
	a.statusNote = fmt.Sprintf("已向 %d 台未签到学生重新推送点名窗口", len(ids))
	a.Invalidate()
}
