package teacher

import (
	"fmt"
	"sort"
	"strings"

	"github.com/egoist/mygo/ui"

	"nexlab/internal/core"
	"nexlab/internal/protocol"
	"nexlab/internal/ui/theme"
)

// 多屏广播：讲台机器常常接投影 + 副屏（或双投影），老师有时要同时把两块屏
// 都推给学生，有时只想推投影那块。这里维护教师端的选择状态，由 cmd/teacher
// 的广播循环按屏各抓一路。默认只推主屏，保持与旧学生端完全一致的单路流。

// AvailableScreens returns the teacher displays reported by the runtime, or a
// single primary display when no lister is wired (tests, headless builds).
func (a *App) AvailableScreens() []core.ScreenInfo {
	a.mu.Lock()
	cached := a.screensCache
	loaded := a.screensLoaded
	lister := a.screenLister
	a.mu.Unlock()
	if loaded && len(cached) > 0 {
		return cached
	}
	var screens []core.ScreenInfo
	if lister != nil {
		if got, err := lister(); err == nil {
			screens = got
		}
	}
	if len(screens) == 0 {
		screens = []core.ScreenInfo{{Index: 0, Name: "主屏", Primary: true}}
	}
	a.mu.Lock()
	a.screensCache = screens
	a.screensLoaded = true
	a.mu.Unlock()
	return screens
}

// RefreshScreens drops the cached display list, e.g. after the teacher plugs in
// a projector while the console is already running.
func (a *App) RefreshScreens() {
	a.mu.Lock()
	a.screensLoaded = false
	a.screensCache = nil
	a.mu.Unlock()
	a.Invalidate()
}

// BroadcastScreens returns the displays the next broadcast captures, resolved
// against the displays that exist right now.
func (a *App) BroadcastScreens() []int {
	a.mu.Lock()
	selected := append([]int(nil), a.broadcastScreens...)
	a.mu.Unlock()
	if len(selected) == 0 {
		return nil
	}
	available := a.AvailableScreens()
	valid := make(map[int]bool, len(available))
	for _, s := range available {
		valid[s.Index] = true
	}
	var out []int
	for _, idx := range selected {
		if valid[idx] {
			out = append(out, idx)
		}
	}
	if len(out) == 0 {
		return nil
	}
	sort.Ints(out)
	return out
}

// ScreenSelected reports whether a display is part of the selection.
func (a *App) ScreenSelected(index int) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, idx := range a.broadcastScreens {
		if idx == index {
			return true
		}
	}
	return false
}

// ToggleScreen adds or removes one display from the broadcast selection.
func (a *App) ToggleScreen(index int) {
	a.mu.Lock()
	var next []int
	found := false
	for _, idx := range a.broadcastScreens {
		if idx == index {
			found = true
			continue
		}
		next = append(next, idx)
	}
	if !found {
		next = append(next, index)
	}
	a.broadcastScreens = next
	a.mu.Unlock()
	a.applyBroadcastConfigChange()
}

// SelectOnlyPrimary narrows the broadcast to the primary display only.
func (a *App) SelectOnlyPrimary() {
	a.mu.Lock()
	a.broadcastScreens = nil
	a.mu.Unlock()
	a.applyBroadcastConfigChange()
}

// SelectAllScreens broadcasts every connected display.
func (a *App) SelectAllScreens() {
	screens := a.AvailableScreens()
	a.mu.Lock()
	idx := make([]int, 0, len(screens))
	for _, s := range screens {
		idx = append(idx, s.Index)
	}
	a.broadcastScreens = idx
	a.mu.Unlock()
	a.applyBroadcastConfigChange()
}

// applyBroadcastConfigChange pushes a live configuration change to students so
// an already running broadcast switches screens without a stop/start flicker.
func (a *App) applyBroadcastConfigChange() {
	a.syncRuntimeFlags()
	if !a.broadcasting {
		a.Invalidate()
		return
	}
	targets, _ := a.BroadcastTargets()
	cfg := a.CurrentBroadcastConfig()
	a.sendControlEnvelope(protocol.MsgBroadcastStart, cfg, targets)
	a.statusNote = "屏幕广播来源已更新：" + screenSelectionLabel(a.AvailableScreens(), a.BroadcastScreens())
	a.Invalidate()
}

// screenSelectionLabel is the short human label shown on the toolbar button.
func screenSelectionLabel(screens []core.ScreenInfo, selected []int) string {
	if len(screens) <= 1 {
		return "主屏"
	}
	if len(selected) == 0 || (len(selected) == 1 && selected[0] == mediaPrimaryIndex(screens)) {
		return "仅主屏"
	}
	if len(selected) == len(screens) {
		return fmt.Sprintf("全部 %d 屏", len(screens))
	}
	parts := make([]string, 0, len(selected))
	for _, idx := range selected {
		parts = append(parts, fmt.Sprintf("屏%d", idx+1))
	}
	return strings.Join(parts, "+")
}

func mediaPrimaryIndex(screens []core.ScreenInfo) int {
	for _, s := range screens {
		if s.Primary {
			return s.Index
		}
	}
	return 0
}

// screenDisplayName is what the picker shows for one display.
func screenDisplayName(s core.ScreenInfo) string {
	name := strings.TrimSpace(s.Name)
	if name == "" {
		name = fmt.Sprintf("显示器 %d", s.Index+1)
	}
	if s.Primary {
		name += "（主屏）"
	}
	return name
}

func screenResolutionLabel(s core.ScreenInfo) string {
	if s.Width <= 0 || s.Height <= 0 {
		return "分辨率未知"
	}
	return fmt.Sprintf("%d×%d", s.Width, s.Height)
}

// OpenScreenPicker opens the display picker. Single-display machines get a
// status hint instead of an empty dialog.
func (a *App) OpenScreenPicker() {
	if len(a.AvailableScreens()) <= 1 {
		a.statusNote = "只检测到一块显示器，屏幕广播固定推主屏"
		a.Invalidate()
		return
	}
	a.mu.Lock()
	a.screenPickOpen = true
	a.mu.Unlock()
	a.Invalidate()
}

func (a *App) buildScreenPickerModal(c *ui.Context, pal theme.Palette) {
	screens := a.AvailableScreens()
	selected := a.BroadcastScreens()
	ui.Column(c).Width(520).Background(pal.Canvas).Border(1, pal.CardBorder).Radius(6).Padding(16).Gap(12).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Image(c, theme.IconBroadcast).Size(20, 20)
			ui.Text(c, "选择广播屏幕").FontSize(16).Bold()
			ui.Badge(c, fmt.Sprintf("检测到 %d 块显示器", len(screens))).Background(pal.Selection).TextColor(pal.Accent)
			ui.Spacer(c)
			if ui.Button(c, "刷新").Padding(4, 10).Clicked() {
				a.RefreshScreens()
			}
			if ui.Button(c, "关闭").Padding(4, 10).Clicked() {
				a.mu.Lock()
				a.screenPickOpen = false
				a.mu.Unlock()
			}
		})

		ui.Column(c).FillWidth().Gap(8).Children(func() {
			for _, s := range screens {
				idx := s.Index
				checked := a.ScreenSelected(idx)
				rowBg := pal.Card
				if checked {
					rowBg = pal.Selection
				}
				ui.Row(c).FillWidth().Padding(10, 12).Gap(10).Radius(4).Background(rowBg).
					Border(1, pal.CardBorder).AlignItems(ui.Center).Children(func() {
					btn := ui.Button(c, "").Label(screenDisplayName(s)).Padding(6, 10).Radius(4)
					if checked {
						btn.Background(pal.Selection).Border(1, pal.Accent)
					}
					if btn.Clicked() {
						a.ToggleScreen(idx)
					}
					ui.Text(c, screenResolutionLabel(s)).FontSize(11).TextColor(pal.TextMuted)
					ui.Spacer(c)
					ui.Text(c, fmt.Sprintf("屏 %d", idx+1)).FontSize(11).TextColor(pal.TextMuted)
				})
			}
		})

		ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
			if ui.Button(c, "全部屏幕").Clicked() {
				a.SelectAllScreens()
			}
			if ui.Button(c, "仅主屏").Clicked() {
				a.SelectOnlyPrimary()
			}
			ui.Spacer(c)
			ui.Text(c, "当前："+screenSelectionLabel(screens, selected)).FontSize(11).TextColor(pal.TextMuted)
		})

		ui.Checkbox(c, &a.broadcastForceFullscreen, "学生端强制全屏（黑板模式：无边框置顶、不能缩小退出）").
			OnChange(func() {
				a.applyBroadcastConfigChange()
			})
		ui.Text(c, "提示：勾选多块屏会把每一块屏各编一路流，学生端在对应显示器上各开一个全屏窗口；只推主屏时与旧版完全一致，带宽最省。").
			FontSize(11).TextColor(pal.TextMuted)
	})
}
