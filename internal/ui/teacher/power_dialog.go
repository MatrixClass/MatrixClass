package teacher

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"nexlab/internal/core"
	"nexlab/internal/ui/theme"
)

// defaultPowerMessage is the notice text 极域 puts in its shutdown dialog.
const defaultPowerMessage = "教师将关闭您的计算机。"

// openPowerDialog opens the 极域 CShutdownDlg-style remote power dialog for
// the selected machines (every machine when none is selected): shut down or
// restart, either forced with no message, or after a countdown notice.
func (a *App) openPowerDialog(action core.PowerAction) {
	a.powerAction = action
	a.powerTargets = a.targetStudentIDs()
	if strings.TrimSpace(a.powerMessage) == "" {
		a.powerMessage = defaultPowerMessage
	}
	if strings.TrimSpace(a.powerSeconds) == "" {
		a.powerSeconds = "30"
	}
	a.powerError = ""
	a.powerOpen = true
}

func (a *App) buildPowerDialog(c *ui.Context, pal theme.Palette) {
	title := "关闭学生端计算机"
	if a.powerAction == core.PowerReboot {
		title = "重新启动学生端计算机"
	}
	ui.Column(c).Width(460).Background(pal.Canvas).Border(1, pal.CardBorder).Radius(4).Padding(16).Gap(10).Children(func() {
		ui.Text(c, title).FontSize(15).Bold()
		ui.Text(c, "您确定要：").FontSize(12).TextColor(pal.TextMuted)
		ui.RadioGroup(c, func() {
			ui.Radio(c, &a.powerAction, core.PowerShutdown, "关闭学生端电脑(&S)").FillWidth()
			ui.Radio(c, &a.powerAction, core.PowerReboot, "关闭学生端电脑并重新启动(&R)").FillWidth()
		})
		ui.Checkbox(c, &a.powerForce, "强行关闭且不提示消息(&F)")
		ui.Checkbox(c, &a.powerNotify, "关闭前显示以下消息(&M)")
		msg := ui.TextInput(c, &a.powerMessage).FillWidth().Placeholder(defaultPowerMessage)
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, "关闭前显示此提示").FontSize(11).TextColor(pal.TextMuted)
			ui.TextInput(c, &a.powerSeconds).Width(56)
			ui.Text(c, "秒").FontSize(11).TextColor(pal.TextMuted)
			ui.Spacer(c)
			ui.Text(c, fmt.Sprintf("消息最多 %d 个字符", maxPowerMessage)).FontSize(11).TextColor(pal.TextMuted)
		})
		if a.powerError != "" {
			ui.Text(c, a.powerError).FontSize(12).TextColor(ui.Hex("#B42318"))
		}
		ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
			if ui.Button(c, "取消").Clicked() {
				a.powerOpen = false
			}
			if ui.PrimaryButton(c, "确定").Clicked() || msg.Submitted() {
				a.confirmPowerDialog()
			}
		})
	})
}

const (
	maxPowerMessage = 256
	maxPowerSeconds = 3600
)

// confirmPowerDialog validates the dialog and sends the power command.
func (a *App) confirmPowerDialog() {
	cmd := core.PowerCommand{Action: a.powerAction, Force: a.powerForce}
	if a.powerNotify {
		msg := strings.TrimSpace(a.powerMessage)
		if msg == "" {
			a.powerError = "请输入关闭前显示的消息"
			return
		}
		if len([]rune(msg)) > maxPowerMessage {
			a.powerError = fmt.Sprintf("消息最多 %d 个字符", maxPowerMessage)
			return
		}
		secs, err := strconv.Atoi(strings.TrimSpace(a.powerSeconds))
		if err != nil || secs < 1 || secs > maxPowerSeconds {
			a.powerError = fmt.Sprintf("倒计时请输入 1-%d 的秒数", maxPowerSeconds)
			return
		}
		cmd.Message = msg
		cmd.Seconds = uint32(secs)
	}
	a.powerOpen = false
	a.powerError = ""
	a.executePowerTargets(cmd.Action, a.powerTargets, cmd)
}
