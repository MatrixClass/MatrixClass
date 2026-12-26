package teacher

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"nexlab/internal/core"
	"nexlab/internal/protocol"
	"nexlab/internal/ui/theme"
)

func (a *App) isSelected(id string) bool {
	if id == "" {
		return false
	}
	if len(a.selectedIDs) > 0 {
		return a.selectedIDs[id]
	}
	return a.selectedID == id
}

func (a *App) selectedCount() int {
	if len(a.selectedIDs) > 0 {
		return len(a.selectedIDs)
	}
	if a.selectedID != "" {
		return 1
	}
	return 0
}

func (a *App) selectSingle(id string) {
	if a.selectedIDs == nil {
		a.selectedIDs = make(map[string]bool)
	} else {
		clear(a.selectedIDs)
	}
	a.selectedID = id
	if id != "" {
		a.selectedIDs[id] = true
	}
}

func (a *App) toggleSelect(id string) {
	if id == "" {
		return
	}
	if a.selectedIDs == nil {
		a.selectedIDs = make(map[string]bool)
		if a.selectedID != "" {
			a.selectedIDs[a.selectedID] = true
		}
	}
	if a.selectedIDs[id] {
		delete(a.selectedIDs, id)
		if a.selectedID == id {
			a.selectedID = ""
			for k := range a.selectedIDs {
				a.selectedID = k
				break
			}
		}
	} else {
		a.selectedIDs[id] = true
		a.selectedID = id
	}
}

func (a *App) selectAllStudents(students []core.StudentInfo) {
	if a.selectedIDs == nil {
		a.selectedIDs = make(map[string]bool)
	} else {
		clear(a.selectedIDs)
	}
	a.selectedID = ""
	for i, st := range students {
		a.selectedIDs[st.ID] = true
		if i == 0 {
			a.selectedID = st.ID
		}
	}
	if len(students) > 0 {
		a.statusNote = fmt.Sprintf("已全选 %d 台学生机 (可右键批量操作)", len(students))
	}
}

func (a *App) clearSelection() {
	if a.selectedIDs != nil {
		clear(a.selectedIDs)
	}
	a.selectedID = ""
}

func (a *App) targetStudentIDs() []string {
	if len(a.selectedIDs) > 0 {
		var out []string
		for _, st := range a.listStudents() {
			if a.selectedIDs[st.ID] {
				out = append(out, st.ID)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	if a.selectedID != "" {
		return []string{a.selectedID}
	}
	return nil
}

func (a *App) attachBlankAreaContextMenu(elem ui.Element, students []core.StudentInfo) {
	elem.ContextMenu(func(m *ui.Menu) {
		offlineCount := 0
		for _, st := range a.listStudents() {
			if st.Status == core.StatusOffline {
				offlineCount++
			}
		}
		clearLbl := "清除离线电脑"
		if offlineCount > 0 {
			clearLbl = fmt.Sprintf("清除离线电脑 (%d)", offlineCount)
		}
		if m.Item(clearLbl).Chosen() {
			a.ClearOfflineStudents()
		}
		if len(students) > 0 {
			if m.Item("全选 (Ctrl+A)").Chosen() {
				a.selectAllStudents(students)
			}
		}
		if a.selectedCount() > 0 {
			if m.Item("取消选择").Chosen() {
				a.clearSelection()
			}
		}
	})
}

func (a *App) attachMarqueeElement(elem ui.Element, itemID string, students []core.StudentInfo) {
	a.itemBounds = ensureBoundsMap(a.itemBounds)
	eb := elem.Bounds()
	elem.HandleInput(func(ev ui.InputEvent) bool {
		wx := eb.X + ev.X
		wy := eb.Y + ev.Y
		switch ev.Kind {
		case ui.InputPointerDown:
			if ev.Button != 0 {
				return false
			}
			a.marqueeActive = true
			a.marqueeMoved = false
			a.marqueeAdditive = (ev.Mods & (ui.Ctrl | ui.Cmd)) != 0
			a.marqueeStartX = wx
			a.marqueeStartY = wy
			a.marqueeCurX = wx
			a.marqueeCurY = wy
			clear(a.marqueeBase)
			if a.marqueeAdditive {
				for k, v := range a.selectedIDs {
					if v {
						a.marqueeBase[k] = true
					}
				}
				if a.selectedID != "" {
					a.marqueeBase[a.selectedID] = true
				}
			}
			return true
		case ui.InputPointerMove:
			if !a.marqueeActive {
				return false
			}
			a.marqueeCurX = wx
			a.marqueeCurY = wy
			dx := a.marqueeCurX - a.marqueeStartX
			dy := a.marqueeCurY - a.marqueeStartY
			if dx*dx+dy*dy >= 36 {
				a.marqueeMoved = true
				a.applyMarqueeSelection(students)
				return true
			}
			return true
		case ui.InputPointerUp:
			if !a.marqueeActive {
				return false
			}
			wasMoved := a.marqueeMoved
			if wasMoved && !ev.Canceled {
				a.marqueeCurX = wx
				a.marqueeCurY = wy
				a.applyMarqueeSelection(students)
				a.suppressClear = true
			}
			additive := a.marqueeAdditive || (ev.Mods&(ui.Ctrl|ui.Cmd)) != 0
			a.marqueeActive = false
			a.marqueeMoved = false
			if !wasMoved && !ev.Canceled {
				if itemID != "" {
					if additive {
						a.toggleSelect(itemID)
					} else {
						a.selectSingle(itemID)
					}
				} else if !additive {
					a.clearSelection()
				}
			}
			return true
		}
		return false
	})
}

func ensureBoundsMap(m map[string]ui.Rect) map[string]ui.Rect {
	if m == nil {
		return make(map[string]ui.Rect)
	}
	return m
}

func (a *App) applyMarqueeSelection(students []core.StudentInfo) {
	minX, maxX := a.marqueeStartX, a.marqueeCurX
	if minX > maxX {
		minX, maxX = maxX, minX
	}
	minY, maxY := a.marqueeStartY, a.marqueeCurY
	if minY > maxY {
		minY, maxY = maxY, minY
	}
	if a.selectedIDs == nil {
		a.selectedIDs = make(map[string]bool)
	} else {
		clear(a.selectedIDs)
	}
	if a.marqueeAdditive {
		for k, v := range a.marqueeBase {
			if v {
				a.selectedIDs[k] = true
			}
		}
	}
	a.selectedID = ""
	for _, st := range students {
		b, ok := a.itemBounds[st.ID]
		if !ok || b.W <= 0 || b.H <= 0 {
			continue
		}
		if b.X < maxX && b.X+b.W > minX && b.Y < maxY && b.Y+b.H > minY {
			a.selectedIDs[st.ID] = true
		}
	}
	for _, st := range students {
		if a.selectedIDs[st.ID] {
			a.selectedID = st.ID
			break
		}
	}
}

func (a *App) drawMarqueeOverlay(c *ui.Context, pal theme.Palette, scrollBounds ui.Rect) {
	if !a.marqueeActive || !a.marqueeMoved || scrollBounds.W <= 0 || scrollBounds.H <= 0 {
		return
	}
	minX, maxX := a.marqueeStartX, a.marqueeCurX
	if minX > maxX {
		minX, maxX = maxX, minX
	}
	minY, maxY := a.marqueeStartY, a.marqueeCurY
	if minY > maxY {
		minY, maxY = maxY, minY
	}
	ui.Box(c).Absolute().
		Left(minX-scrollBounds.X).Top(minY-scrollBounds.Y).
		Width(maxX-minX).Height(maxY-minY).
		Background(ui.RGBA(0, 0, 0, 0.08)).
		Border(1, pal.Accent).Radius(2)
}

type renameEntry struct {
	id    string
	label string
	orig  string
	input string
}

func (a *App) buildRenameModal(c *ui.Context, pal theme.Palette) {
	if len(a.renameBatch) > 0 {
		ui.Column(c).Width(420).Background(pal.Canvas).Border(1, pal.CardBorder).Radius(4).Padding(16).Gap(10).Children(func() {
			ui.Text(c, fmt.Sprintf("批量修改设备名称（%d 台）", len(a.renameBatch))).FontSize(15).Bold()
			ui.Text(c, "每台设备单独填写新名称，留空或未改动的保持不变。").FontSize(11).TextColor(pal.TextMuted)
			ui.Scroll(c).FillWidth().Height(280).Gap(8).ScrollbarAxes(false, true).Scrollbars(true).KeepScrollbars(true).Children(func() {
				for i := range a.renameBatch {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
						ui.Text(c, a.renameBatch[i].label).FontSize(12).Width(150)
						ui.TextInput(c, &a.renameBatch[i].input).Grow(1).Placeholder("新名称")
					})
				}
			})
			ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
				if ui.Button(c, "取消").Clicked() {
					a.renameBatch = nil
					a.renameOpen = false
				}
				if ui.PrimaryButton(c, "确定").Clicked() {
					a.applyBatchRename()
				}
			})
		})
		return
	}
	ui.Column(c).Width(380).Background(pal.Canvas).Border(1, pal.CardBorder).Radius(4).Padding(16).Gap(10).Children(func() {
		ui.Text(c, "修改设备名称").FontSize(15).Bold()
		ui.Text(c, "学生端保存后立即生效，并作为教师端设备列表显示的名称。").FontSize(11).TextColor(pal.TextMuted)
		inp := ui.TextInput(c, &a.renameInput).FillWidth().Placeholder("设备名称").AutoFocus()
		ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
			if ui.Button(c, "取消").Clicked() {
				a.renameOpen = false
			}
			if inp.Submitted() || ui.PrimaryButton(c, "确定").Clicked() {
				a.applyDeviceRename()
			}
		})
	})
}

// applyDeviceRename pushes the new device name to the target student and
// updates the local record so the card reflects it before the re-register.
func (a *App) applyDeviceRename() {
	name := strings.TrimSpace(a.renameInput)
	target := a.renameTarget
	if name == "" {
		a.statusNote = "设备名称不能为空"
		return
	}
	a.renameOpen = false
	a.renameDevice(target, name)
	a.statusNote = "已修改设备名称: " + name
	a.Invalidate()
}

// renameDevice pushes the new name to one student and updates the local record
// so the card reflects it before the re-register.
func (a *App) renameDevice(target, name string) {
	a.sendControlEnvelope(protocol.MsgDeviceRename, map[string]any{"name": name}, []string{target})
	if a.opts.Classroom != nil {
		for _, st := range a.opts.Classroom.ListStudents() {
			if st.ID != target {
				continue
			}
			st.MachineName = name
			a.opts.Classroom.UpsertStudent(st)
			if a.store != nil {
				_ = a.store.UpsertStudent(st)
			}
			break
		}
	}
}

// openExitPasswordDialog pushes one new management password to every online
// target so machines deployed with different passwords can be unified.
func (a *App) openExitPasswordDialog(targets []string) {
	var online []string
	for _, id := range targets {
		for _, st := range a.listStudents() {
			if st.ID == id && st.Status != core.StatusOffline {
				online = append(online, id)
			}
		}
	}
	if len(online) == 0 {
		a.statusNote = "所选设备均离线，无法修改管理密码"
		a.Invalidate()
		return
	}
	a.exitPassTargets = online
	a.exitPassInput, a.exitPassConfirm, a.exitPassError = "", "", ""
	a.exitPassOpen = true
}

func (a *App) applyExitPasswordChange() {
	password := a.exitPassInput
	switch {
	case strings.TrimSpace(password) == "":
		a.exitPassError = "请输入新密码"
	case password != a.exitPassConfirm:
		a.exitPassError = "两次输入的密码不一致"
	default:
		targets := a.exitPassTargets
		a.exitPassOpen = false
		a.exitPassInput, a.exitPassConfirm, a.exitPassError = "", "", ""
		a.sendControlEnvelope(protocol.MsgExitPasswordReset, map[string]any{"password": password}, targets)
		a.statusNote = fmt.Sprintf("已向 %d 台学生机下发新的管理密码", len(targets))
		a.Invalidate()
		return
	}
	a.Invalidate()
}

func (a *App) buildExitPasswordModal(c *ui.Context, pal theme.Palette) {
	title := "修改学生端管理密码"
	if len(a.exitPassTargets) > 1 {
		title = fmt.Sprintf("修改学生端管理密码（%d 台）", len(a.exitPassTargets))
	}
	ui.Column(c).Width(380).Background(pal.Canvas).Border(1, pal.CardBorder).Radius(4).Padding(16).Gap(10).Children(func() {
		ui.Text(c, title).FontSize(15).Bold()
		ui.Text(c, "新密码会覆盖所选学生机当前的退出密码和参数设置密码。").FontSize(11).TextColor(pal.TextMuted)
		ui.TextInput(c, &a.exitPassInput).Password().FillWidth().Placeholder("新密码").AutoFocus()
		ui.TextInput(c, &a.exitPassConfirm).Password().FillWidth().Placeholder("再次输入新密码")
		if a.exitPassError != "" {
			ui.Text(c, a.exitPassError).FontSize(12).TextColor(ui.Hex("#B42318"))
		}
		ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
			if ui.Button(c, "取消").Clicked() {
				a.exitPassOpen = false
			}
			if ui.PrimaryButton(c, "确定").Clicked() {
				a.applyExitPasswordChange()
			}
		})
	})
}

// openBatchRename opens the per-device rename list for the selected students.
// Offline ones are left out: the name would revert when they reconnect.
func (a *App) openBatchRename(targets []string) {
	a.renameBatch = nil
	for _, id := range targets {
		for _, st := range a.listStudents() {
			if st.ID != id || st.Status == core.StatusOffline {
				continue
			}
			label := st.MachineName
			if st.IP != "" {
				label += " · " + st.IP
			}
			a.renameBatch = append(a.renameBatch, renameEntry{id: st.ID, label: label, orig: st.MachineName, input: st.MachineName})
		}
	}
	if len(a.renameBatch) == 0 {
		a.statusNote = "所选设备均离线，无法修改名称"
		return
	}
	a.renameOpen = true
}

func (a *App) applyBatchRename() {
	changed := 0
	for _, e := range a.renameBatch {
		name := strings.TrimSpace(e.input)
		if name == "" || name == e.orig {
			continue
		}
		a.renameDevice(e.id, name)
		changed++
	}
	a.renameBatch = nil
	a.renameOpen = false
	if changed == 0 {
		a.statusNote = "没有设备名称需要修改"
	} else {
		a.statusNote = fmt.Sprintf("已修改 %d 台设备名称", changed)
	}
	a.Invalidate()
}

func (a *App) attachStudentContextMenu(elem ui.Element, st core.StudentInfo) {
	elem.ContextMenu(func(m *ui.Menu) {
		if !a.isSelected(st.ID) {
			a.selectSingle(st.ID)
		}
		targets := a.targetStudentIDs()
		if len(targets) == 0 {
			targets = []string{st.ID}
		}
		batch := len(targets) > 1
		prefix := ""
		if batch {
			prefix = fmt.Sprintf("批量(%d台) ", len(targets))
		}

		if m.Item(prefix + "监控屏幕").Chosen() {
			a.startTargetedMonitor(targets)
		}
		if m.Item(prefix + "屏幕广播").Chosen() {
			a.startTargetedBroadcast(targets)
		}
		if batch && m.Item(prefix+"修改设备名称...").Chosen() {
			a.openBatchRename(targets)
		}
		if m.Item(prefix + "修改管理密码...").Chosen() {
			a.openExitPasswordDialog(targets)
		}
		if !batch {
			if m.Item("远程控制").Chosen() {
				a.StartRemoteControl(st.ID)
			}
			if m.Item("指定为学生演示").Chosen() {
				a.ToggleStudentDemo(st.ID)
			}
			// An offline machine cannot take the new name; it would come back
			// with its old one.
			if st.Status != core.StatusOffline && m.Item("修改设备名称...").Chosen() {
				a.renameBatch = nil
				a.renameTarget = st.ID
				a.renameInput = st.MachineName
				a.renameOpen = true
			}
		}
		m.Separator()
		if m.Item(prefix + "黑屏锁定").Chosen() {
			a.setScreenLockTargets(true, targets)
		}
		if m.Item(prefix + "解除锁屏").Chosen() {
			a.setScreenLockTargets(false, targets)
		}
		blockAll := len(targets) > 0
		for _, id := range targets {
			if !a.InternetBlockedFor(id) {
				blockAll = false
				break
			}
		}
		if blockAll {
			if m.Item(prefix + "允许上网").Chosen() {
				a.setInternetBlockTargets(false, targets)
			}
		} else if m.Item(prefix + "禁止上网").Chosen() {
			a.setInternetBlockTargets(true, targets)
		}
		if m.Item(prefix + "发送文件...").Chosen() {
			a.fileTargetAll = false
			a.OpenFileDistributeWindow()
			a.statusNote = fmt.Sprintf("已选定 %d 台学生作为文件分发目标", len(targets))
		}
		if groups := a.listGroups(); len(groups) > 0 {
			m.Separator()
			for _, g := range groups {
				g := g
				if m.Item(prefix + "移入「" + g.Name + "」").Chosen() {
					a.assignTargetsToGroup(g.ID, targets)
				}
			}
		}
		m.Separator()
		if m.Item(prefix + "远程唤醒 (WOL)").Chosen() {
			a.ExecutePowerTargets(core.PowerWake, targets)
		}
		if m.Item(prefix + "远程重启").Chosen() {
			a.ExecutePowerTargets(core.PowerReboot, targets)
		}
		if m.Item(prefix + "远程关机").Chosen() {
			a.ExecutePowerTargets(core.PowerShutdown, targets)
		}
		if batch {
			m.Separator()
			if m.Item("取消全选").Chosen() {
				a.clearSelection()
			}
		}
	})
}
