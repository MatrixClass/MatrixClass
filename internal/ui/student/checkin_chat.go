package student

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"nexlab/internal/core"
	"nexlab/internal/protocol"
	"nexlab/internal/ui/theme"
)

// DismissClass clears the check-in identity and roster the teacher ended so
// the next lesson's manual form starts empty.
func (a *App) DismissClass() {
	a.mu.Lock()
	a.checkInSubmitted = false
	a.checkInClass, a.checkInName, a.checkInNo = "", "", ""
	a.checkInRoster, a.checkInPick, a.checkInManual = nil, -1, false
	a.statusNote = "已连接频道: " + a.channel
	inCheckIn := a.mode == ModeCheckIn
	a.mu.Unlock()
	if inCheckIn {
		a.OpenMode(ModeBar)
	} else {
		a.Invalidate()
	}
}

// SetCheckInRoster stores the class roster the teacher pushed with the check-in
// start message; an empty roster means the student types their details.
func (a *App) SetCheckInRoster(entries []core.RosterEntry) {
	a.mu.Lock()
	a.checkInRoster = entries
	a.checkInPick = -1
	a.checkInManual = len(entries) == 0
	a.mu.Unlock()
}

// RestoreCheckIn puts back the identity a restarted client lost: the teacher
// re-sends it on registration when this machine is already checked in.
func (a *App) RestoreCheckIn(class, name, no string) {
	a.mu.Lock()
	a.checkInClass, a.checkInName, a.checkInNo = class, name, no
	a.checkInSubmitted = true
	a.mu.Unlock()
	a.statusNote = fmt.Sprintf("签到成功: %s (%s)", name, no)
	a.Invalidate()
}

// rosterLabel is one roster row as the student reads it: 学号 姓名 班级.
func rosterLabel(e core.RosterEntry) string {
	parts := make([]string, 0, 3)
	for _, s := range []string{e.StudentNo, e.Name, e.ClassName} {
		if s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, "  ")
}

func (a *App) buildCheckInView(c *ui.Context, pal theme.Palette) {
	a.mu.Lock()
	roster := append([]core.RosterEntry(nil), a.checkInRoster...)
	pick := a.checkInPick
	manual := a.checkInManual || len(roster) == 0
	submitted := a.checkInSubmitted
	machine := a.machineName
	a.mu.Unlock()

	ui.Column(c).Fill().Padding(18).Gap(12).Background(pal.Canvas).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).DragWindow().Children(func() {
			ui.Text(c, "课堂电子点名签到").FontSize(16).Bold().TextColor(pal.Accent)
			ui.Spacer(c)
			if submitted {
				if ui.Button(c, "完成").Padding(4, 10).Clicked() {
					a.mu.Lock()
					a.mode = ModeBar
					a.mu.Unlock()
					a.syncWindow()
				}
			}
		})
		if manual {
			ui.Text(c, fmt.Sprintf("当前机位：%s，请填写班级、姓名和学号后提交签到：", machine)).FontSize(12).TextColor(pal.TextMuted)
			ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "班级").Width(48).FontSize(12)
				ui.TextInput(c, &a.checkInClass).Width(200).Placeholder("请手动输入").AutoFocus()
			})
			ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "姓名").Width(48).FontSize(12)
				ui.TextInput(c, &a.checkInName).Width(200).Placeholder("请手动输入")
			})
			ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "学号").Width(48).FontSize(12)
				ui.TextInput(c, &a.checkInNo).Width(200)
			})
			ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
				if ui.PrimaryButton(c, "确认签到").Padding(6, 16).Disabled(submitted).Clicked() {
					a.SubmitCheckIn()
				}
				if len(roster) > 0 {
					if ui.Button(c, "返回名单选择").Padding(4, 10).Clicked() {
						a.mu.Lock()
						a.checkInManual = false
						a.checkInPick = -1
						a.mu.Unlock()
						a.Invalidate()
					}
				}
				if submitted {
					ui.Badge(c, "已完成签到").Background(pal.Selection).TextColor(pal.Text)
				}
			})
			return
		}

		ui.Text(c, fmt.Sprintf("当前机位：%s，请从班级名单中选择你的姓名后提交签到：", machine)).FontSize(12).TextColor(pal.TextMuted)
		ui.Scroll(c.Key("student-checkin-roster")).Grow(1).FillWidth().ScrollbarAxes(false, true).Scrollbars(true).KeepScrollbars(true).Children(func() {
			ui.Column(c).FillWidth().Gap(4).Children(func() {
				for i, e := range roster {
					i, e := i, e
					btn := ui.Button(c, rosterLabel(e)).Key(fmt.Sprintf("checkin-roster-%d", i)).FillWidth().Padding(6, 10).Justify(ui.Start)
					if i == pick {
						btn.Background(pal.Selection).Border(1, pal.Accent)
					}
					if btn.Clicked() && !submitted {
						a.mu.Lock()
						a.checkInPick = i
						a.mu.Unlock()
						a.Invalidate()
					}
				}
			})
		})
		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			if ui.PrimaryButton(c, "确认签到").Padding(6, 16).Disabled(submitted || pick < 0).Clicked() {
				a.SubmitCheckIn()
			}
			if ui.Button(c, "不在名单里？手动输入").Padding(4, 10).Clicked() {
				a.mu.Lock()
				a.checkInManual = true
				a.mu.Unlock()
				a.Invalidate()
			}
			if submitted {
				ui.Badge(c, "已完成签到").Background(pal.Selection).TextColor(pal.Text)
			}
		})
	})
}

func (a *App) buildChatView(c *ui.Context, pal theme.Palette) {
	ui.Column(c).Fill().Padding(16).Gap(10).Background(pal.Canvas).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).DragWindow().Children(func() {
			ui.Text(c, "课堂消息").FontSize(16).Bold().TextColor(pal.Accent)
			ui.Spacer(c)
			if ui.Button(c, "返回").Padding(4, 10).Clicked() {
				a.OpenMode(ModeBar)
			}
		})

		var chats []core.ChatMessage
		if a.opts.Classroom != nil {
			chats = a.opts.Classroom.ListChats()
		}
		chatGrew := len(chats) != a.lastChatCount
		a.lastChatCount = len(chats)
		ui.Scroll(c.Key("student-chat-scroll")).Grow(1).FillWidth().ScrollbarAxes(false, true).Scrollbars(true).KeepScrollbars(true).Children(func() {
			ui.Column(c).FillWidth().Gap(6).Children(func() {
				if len(chats) == 0 {
					ui.Text(c, "暂无课堂消息").FontSize(12).TextColor(pal.TextMuted)
				}
				for i, msg := range chats {
					bubble := ui.Column(c).Key(fmt.Sprintf("st-chat-%d", i)).FillWidth().Padding(6, 8).Radius(3).Background(pal.Card).Border(1, pal.CardBorder).Gap(2)
					if chatGrew && i == len(chats)-1 {
						bubble.ScrollIntoView()
					}
					bubble.Children(func() {
						ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
							ui.Text(c, msg.Sender).FontSize(11).Bold().TextColor(pal.Accent)
							ui.Spacer(c)
							if !msg.CreatedAt.IsZero() {
								ui.Text(c, msg.CreatedAt.Format("15:04")).FontSize(10).TextColor(pal.TextMuted)
							}
						})
						ui.Text(c, msg.Text).FontSize(12).TextColor(pal.Text).FillWidth()
					})
				}
			})
		})

		ui.Row(c).FillWidth().Gap(8).Children(func() {
			inp := ui.TextInput(c, &a.chatInput).Grow(1).Placeholder("向教师端发送消息...")
			if inp.Submitted() || ui.PrimaryButton(c, "发送消息").Padding(4, 14).Clicked() {
				a.SendChat()
			}
		})
	})
}

func (a *App) ToggleHandRaise() {
	raised := !a.handRaised
	if err := a.sendControl(protocol.MsgHandRaise, map[string]any{
		"student_id": a.studentID,
		"raised":     raised,
	}); err != nil {
		a.statusNote = "举手失败: " + err.Error()
		return
	}
	a.handRaised = raised
	if a.opts.Classroom != nil {
		a.opts.Classroom.RaiseHand(a.studentID, a.handRaised)
	}
	if a.handRaised {
		a.statusNote = "已举手，等待教师批准演示"
	} else {
		a.statusNote = "已取消举手"
	}
}

func (a *App) SubmitCheckIn() {
	a.mu.Lock()
	roster := a.checkInRoster
	pick := a.checkInPick
	manual := a.checkInManual || len(roster) == 0
	a.mu.Unlock()
	class, name, no := strings.TrimSpace(a.checkInClass), strings.TrimSpace(a.checkInName), strings.TrimSpace(a.checkInNo)
	if manual {
		if class == "" || name == "" {
			a.statusNote = "签到失败：请填写班级和姓名"
			return
		}
	} else {
		if pick < 0 || pick >= len(roster) {
			a.statusNote = "签到失败：请先从班级名单中选择你的姓名"
			return
		}
		e := roster[pick]
		class, name, no = e.ClassName, e.Name, e.StudentNo
	}
	if err := a.sendControl(protocol.MsgCheckInSubmit, map[string]string{
		"student_id": a.studentID,
		"class_name": class,
		"name":       name,
		"student_no": no,
	}); err != nil {
		a.statusNote = "签到失败: " + err.Error()
		return
	}
	if a.opts.Classroom != nil {
		a.opts.Classroom.SubmitCheckIn(a.studentID, name, no)
	}
	a.mu.Lock()
	// The floating bar shows the checked-in 学号; keep the identity it used.
	a.checkInClass, a.checkInName, a.checkInNo = class, name, no
	a.checkInSubmitted = true
	a.mu.Unlock()
	a.statusNote = fmt.Sprintf("签到成功: %s (%s)", name, no)
}

func (a *App) SendChat() {
	txt := strings.TrimSpace(a.chatInput)
	if txt == "" {
		return
	}
	msg := core.ChatMessage{
		SenderID:  a.studentID,
		Sender:    a.machineName,
		Text:      txt,
		CreatedAt: time.Now(),
	}
	if err := a.sendControl(protocol.MsgChat, msg); err != nil {
		a.statusNote = "消息发送失败: " + err.Error()
		return
	}
	if a.opts.Classroom != nil {
		a.opts.Classroom.AddChat(msg)
	}
	a.chatInput = ""
	a.statusNote = "消息已发送"
}

func (a *App) CheckInSubmitted() bool {
	return a.checkInSubmitted
}
