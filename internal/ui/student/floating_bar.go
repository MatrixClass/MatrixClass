package student

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"nexlab/internal/ui/theme"
	"nexlab/internal/updates"
)

// The bar stays folded to a top trigger strip unless the pointer is over it;
// a 40 ms cursor poll (the interval CElcFloatBar uses) keeps it shown while
// the pointer is inside the window and folds it as soon as the pointer leaves.
const barHoverPollInterval = 40 * time.Millisecond

func (a *App) positionBarTopCenter(w *mygo.Window) {
	if w == nil {
		return
	}
	wa := mygo.Screen.PrimaryDisplay().WorkArea
	const barW = 740
	x := wa.X + (wa.Width-barW)/2
	if x < wa.X {
		x = wa.X
	}
	w.SetPosition(x, wa.Y)
}

func (a *App) watchBarHover(ctx context.Context, w *mygo.Window) {
	tick := time.NewTicker(barHoverPollInterval)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			a.mu.Lock()
			mode := a.mode
			if mode != ModeBar {
				a.barDocked = true
			}
			a.mu.Unlock()
			if mode != ModeBar || !w.IsVisible() {
				continue
			}
			b := w.Bounds()
			p := mygo.Screen.CursorScreenPoint()
			a.setBarHovered(p.X >= b.X && p.X < b.X+b.Width && p.Y >= b.Y && p.Y < b.Y+b.Height)
		}
	}
}

func (a *App) setBarHovered(hovered bool) {
	a.mu.Lock()
	docked := !hovered
	if a.mode != ModeBar || a.barDocked == docked {
		a.mu.Unlock()
		return
	}
	a.barDocked = docked
	a.mu.Unlock()
	a.syncWindow()
	a.Invalidate()
}

func (a *App) ShowFloatingBar() {
	a.mu.Lock()
	a.mode = ModeBar
	a.barCollapsed = false
	a.barDocked = false
	w := a.win
	a.mu.Unlock()
	if w != nil {
		w.Update(func() {
			a.syncWindowOnMain(w, true, true)
		})
	}
}

func (a *App) buildFloatingBarView(c *ui.Context, pal theme.Palette) {
	a.mu.Lock()
	docked := a.barDocked
	a.mu.Unlock()

	root := ui.Column(c).Fill().Background(pal.ChromeBar)
	// The corners outside the radius are unpainted: without per-pixel alpha
	// (no DirectComposition on Windows 7/8.1) they show as black.
	barRadius, dockRadius := float32(10), float32(5)
	if updates.LegacyWindows() {
		barRadius, dockRadius = 0, 0
	}

	if docked {
		root.Radius(dockRadius).Padding(2, 0).Center().Border(1, pal.CardBorder).Children(func() {
			ui.Box(c).Width(72).Height(3).Radius(2).Background(pal.Accent)
		})
		return
	}

	root.Radius(barRadius).Border(1, pal.CardBorder).Padding(6, 7).Gap(6).Children(func() {
		// Top draggable floating bar
		ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).DragWindow().Children(func() {
			ui.Badge(c, a.channel).Background(pal.Selection).TextColor(pal.Text)
			// 学号: the checked-in one wins, else the -no launch flag.
			no := strings.TrimSpace(a.studentNo)
			if a.checkInSubmitted {
				no = strings.TrimSpace(a.checkInNo)
				if no == "" {
					no = strings.TrimSpace(a.checkInName)
				}
			}
			barTitle := a.machineName
			if no != "" {
				barTitle = fmt.Sprintf("%s (%s)", a.machineName, no)
			}
			ui.Text(c, barTitle).FontSize(12).Bold().TextColor(pal.Text).SingleLine()
			if no == "" {
				ui.Badge(c, "未签到")
			}
			if a.handRaised {
				ui.Badge(c, "已举手").Background(pal.Accent).TextColor(pal.AccentText)
			}
			if a.remoteControlled {
				ui.Badge(c, "远控中").Background(pal.Selection).TextColor(pal.Text)
			}
			if a.monitoringActive {
				ui.Badge(c, "监控中").Background(pal.Selection).TextColor(pal.Text)
			}
			ui.Spacer(c)

			handLabel := "举手"
			if a.handRaised {
				handLabel = "已举手"
			}
			a.barIconButton(c, pal, handLabel, theme.IconHandRaise, a.handRaised, func() {
				a.ToggleHandRaise()
			})
			a.barIconButton(c, pal, "作业", theme.IconCollectHomework, a.homeworkCollecting, func() {
				if a.homeworkCollecting {
					a.OpenHomeworkSubmitWindow()
					return
				}
				a.OpenMode(ModeHomeworkSubmit)
			})
			a.barIconButton(c, pal, "消息", theme.IconChat, false, func() {
				a.OpenMode(ModeChat)
			})
			if (a.videoBitmap != nil || len(a.screenBitmaps) > 0) && a.broadcastActive {
				a.barIconButton(c, pal, "广播", theme.IconBroadcast, false, func() {
					a.mu.Lock()
					a.mode = ModeBroadcast
					a.mu.Unlock()
					a.syncWindow()
				})
			}
			collapseLabel := "收起"
			collapseIcon := theme.IconChevronUp
			if a.barCollapsed {
				collapseLabel = "展开"
				collapseIcon = theme.IconChevronDown
			}
			a.barIconButton(c, pal, collapseLabel, collapseIcon, false, func() {
				a.mu.Lock()
				a.barCollapsed = !a.barCollapsed
				a.mu.Unlock()
				a.syncWindow()
			})
		})

		if !a.barCollapsed {
			ui.Row(c).FillWidth().Padding(4, 6).Radius(6).Background(pal.Canvas).Border(1, pal.CardBorder).AlignItems(ui.Center).Gap(10).Children(func() {
				ui.Text(c, a.statusNote).FontSize(11).TextColor(pal.TextMuted)
				ui.Spacer(c)
				ui.Text(c, fmt.Sprintf("音量 %.0f%%", a.volume)).FontSize(11).TextColor(pal.TextMuted)
				sl := ui.Slider(c, &a.volume, 0, 100).Width(110).Step(1)
				if sl.Changed() {
					if a.opts.Media != nil {
						a.opts.Media.SetVolume(float32(a.volume / 100.0))
					}
				}
			})
		}
	})
}

func (a *App) barIconButton(c *ui.Context, pal theme.Palette, label string, icon *ui.SVG, active bool, onClick func()) {
	bg := pal.Card
	fg := pal.Text
	border := pal.CardBorder
	if active {
		bg = pal.Accent
		fg = pal.AccentText
		border = pal.Accent
	}
	btn := ui.Row(c).AlignItems(ui.Center).Gap(5).Padding(6, 11).Radius(5).
		Background(bg).Border(1, border).Focusable().Label(label)
	if btn.Hovered() && !active {
		btn.Background(pal.ChromeHover)
	}
	btn.Children(func() {
		if icon != nil {
			ui.Image(c, icon).Size(20, 20)
		}
		ui.Text(c, label).FontSize(13).Bold().TextColor(fg).SingleLine()
	})
	if btn.Clicked() && onClick != nil {
		onClick()
	}
}
