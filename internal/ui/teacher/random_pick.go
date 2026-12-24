package teacher

import (
	"fmt"
	"math/rand"
	"time"

	"github.com/egoist/mygo/ui"

	"nexlab/internal/classroom"
	"nexlab/internal/core"
	"nexlab/internal/protocol"
	"nexlab/internal/ui/theme"
)

// 随机抽人：一线老师上课最常用的动作之一（提问、点名回答、随机分组）。
// 这里只做教师端本地抽签，不新增协议：抽中后可以选择把一条聊天消息推给
// 那个学生，学生端现有的消息提醒气泡就会弹出来，告诉他是他被抽到了。
var pickerScopes = []struct {
	Label string
	Scope classroom.PickScope
}{
	{"全部学生", classroom.PickScopeAll},
	{"仅在线", classroom.PickScopeOnline},
	{"仅已签到", classroom.PickScopeCheckedIn},
}

// PickerScope returns the currently selected draw scope.
func (a *App) PickerScope() classroom.PickScope {
	if a.pickerScopeIdx < 0 || a.pickerScopeIdx >= len(pickerScopes) {
		return classroom.PickScopeOnline
	}
	return pickerScopes[a.pickerScopeIdx].Scope
}

// OpenRandomPick opens the random picker panel (and seeds the draw state).
func (a *App) OpenRandomPick() {
	a.pickerOpen = true
	if a.pickerRnd == nil {
		a.pickerRnd = rand.New(rand.NewSource(time.Now().UnixNano()))
	}
	if a.pickerCycle < 1 {
		a.pickerCycle = 1
	}
	if !a.pickerHasCurrent && a.statusNote == "" {
		a.statusNote = "随机抽人：选择范围后点「抽一个」"
	}
	a.Invalidate()
}

// DrawRandomStudent draws one student that has not been drawn yet this cycle.
func (a *App) DrawRandomStudent() {
	students := a.listStudents()
	if a.pickerRnd == nil {
		a.pickerRnd = rand.New(rand.NewSource(time.Now().UnixNano()))
	}
	cand, err := classroom.DrawStudent(students, a.pickerDrawn, a.PickerScope(), a.pickerCycle, a.pickerRnd)
	if err != nil {
		a.statusNote = "随机抽人：当前没有可抽取的学生（换个范围或等学生机上线）"
		a.Invalidate()
		return
	}
	a.pickerCycle = cand.Cycle
	if cand.NewCycle {
		a.pickerDrawn = nil
	}
	a.pickerDrawn = append(a.pickerDrawn, cand.Student.ID)
	a.pickerCurrent = cand.Student
	a.pickerHasCurrent = true
	a.pickerRemaining = cand.Remaining
	a.pickerTotal = cand.PoolSize
	a.statusNote = fmt.Sprintf("随机抽人：%s %s（第 %d 轮，本轮还剩 %d 人）",
		pickerStudentTitle(cand.Student), cand.Student.StudentNo, cand.Cycle, cand.Remaining)
	a.Invalidate()
}

// ResetRandomPick clears the drawn list so everyone is a candidate again.
func (a *App) ResetRandomPick() {
	a.pickerDrawn = nil
	a.pickerCycle = 1
	a.pickerRemaining = len(classroom.PickEligible(a.listStudents(), a.PickerScope()))
	a.pickerTotal = a.pickerRemaining
	a.statusNote = "随机抽人：已重置，全班重新参与抽取"
	a.Invalidate()
}

// NotifyPickedStudent pushes a short chat message to the drawn student so the
// student端 pops its usual notice bubble.
func (a *App) NotifyPickedStudent() {
	if !a.pickerHasCurrent {
		a.statusNote = "随机抽人：还没有抽到学生"
		a.Invalidate()
		return
	}
	st := a.pickerCurrent
	text := fmt.Sprintf("老师抽到你啦，请准备回答问题（第 %d 轮）", a.pickerCycle)
	msg := core.ChatMessage{
		ID:        fmt.Sprintf("pick-%d", time.Now().UnixNano()),
		SenderID:  a.teacherID,
		Sender:    a.teacherName,
		TargetID:  st.ID,
		Text:      text,
		CreatedAt: time.Now(),
	}
	if a.opts.Classroom != nil {
		a.opts.Classroom.AddChat(msg)
	}
	if a.store != nil {
		_ = a.store.SaveChat(msg)
	}
	a.sendControlEnvelope(protocol.MsgChat, msg, []string{st.ID})
	a.statusNote = fmt.Sprintf("已通知 %s：请准备回答问题", pickerStudentTitle(st))
	a.Invalidate()
}

func pickerStudentTitle(st core.StudentInfo) string {
	if st.Name != "" {
		return st.Name
	}
	if st.MachineName != "" {
		return st.MachineName
	}
	if st.StudentNo != "" {
		return "学号 " + st.StudentNo
	}
	return st.ID
}

func (a *App) buildRandomPickModal(c *ui.Context, pal theme.Palette) {
	ui.Column(c).Width(460).Background(pal.Canvas).Border(1, pal.CardBorder).Radius(6).Padding(16).Gap(12).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Image(c, theme.IconRandomPick).Size(20, 20)
			ui.Text(c, "随机抽人").FontSize(16).Bold()
			if a.pickerHasCurrent {
				ui.Badge(c, fmt.Sprintf("第 %d 轮 · 本轮剩 %d/%d 人", a.pickerCycle, a.pickerRemaining, a.pickerTotal)).
					Background(pal.Selection).TextColor(pal.Accent)
			}
			ui.Spacer(c)
			if ui.Button(c, "关闭").Padding(4, 10).Clicked() {
				a.pickerOpen = false
			}
		})

		ui.Tabs(c, &a.pickerScopeIdx, pickerScopes[0].Label, pickerScopes[1].Label, pickerScopes[2].Label)
		ui.Checkbox(c, &a.pickerNotify, "抽中后提示学生端（学生机会弹出消息提醒）")

		ui.Column(c).FillWidth().Padding(14).Gap(8).Radius(6).Background(pal.Card).Border(1, pal.CardBorder).Center().Children(func() {
			if !a.pickerHasCurrent {
				ui.Text(c, "点「抽一个」开始").FontSize(13).TextColor(pal.TextMuted)
			} else {
				st := a.pickerCurrent
				ui.Text(c, pickerStudentTitle(st)).FontSize(26).Bold().SingleLine()
				if st.MachineName != "" && st.MachineName != pickerStudentTitle(st) {
					ui.Text(c, "机位 "+st.MachineName).FontSize(12).TextColor(pal.TextMuted)
				}
				detail := st.StudentNo
				if st.IP != "" {
					if detail != "" {
						detail += " · "
					}
					detail += st.IP
				}
				if st.CheckedIn {
					if detail != "" {
						detail += " · "
					}
					detail += "已签到"
				}
				if detail != "" {
					ui.Text(c, detail).FontSize(12).TextColor(pal.TextMuted)
				}
			}
		})

		ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
			if ui.PrimaryButton(c, "抽一个").Clicked() {
				a.DrawRandomStudent()
			}
			if ui.Button(c, "通知该学生").Clicked() {
				a.NotifyPickedStudent()
			}
			ui.Spacer(c)
			if ui.Button(c, "重置本轮").Clicked() {
				a.ResetRandomPick()
			}
		})
		ui.Text(c, "提示：同一轮不会重复抽到同一个人，抽满自动进入下一轮；抽签只在本机进行，不占用网络。").
			FontSize(11).TextColor(pal.TextMuted)
	})
}
