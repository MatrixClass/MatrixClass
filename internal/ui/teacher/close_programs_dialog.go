package teacher

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"nexlab/internal/core"
	"nexlab/internal/protocol"
	"nexlab/internal/ui/theme"
)

// openCloseProgramsDialog opens the break-time cleanup: close every program on
// the selected machines (all of them when none is selected), keeping the
// exceptions. 极域 only offers this inside its shutdown dialog and without
// exceptions; here it stands alone and the exceptions are editable.
func (a *App) openCloseProgramsDialog() {
	a.closeProgramsTargets = a.targetStudentIDs()
	a.closeProgramsError = ""
	a.closeProgramsOpen = true
}

func (a *App) buildCloseProgramsDialog(c *ui.Context, pal theme.Palette) {
	scale := "全班学生机"
	if n := len(a.closeProgramsTargets); n > 0 {
		scale = fmt.Sprintf("%d 台选中的学生机", n)
	}
	ui.Column(c).Width(460).Background(pal.Canvas).Border(1, pal.CardBorder).Radius(4).Padding(16).Gap(10).Children(func() {
		ui.Text(c, "关闭学生机正在运行的程序").FontSize(15).Bold()
		ui.Text(c, "关闭 "+scale+" 上的所有程序：先请求正常退出，未退出的强制结束。系统进程、桌面外壳和教师端自身不受影响。").FontSize(12).TextColor(pal.TextMuted)
		ui.Text(c, "例外（每行一个，可写程序名或完整路径；留空表示全部关闭）").FontSize(12).TextColor(pal.TextMuted)
		ui.TextArea(c, &a.closeProgramsKeep).Placeholder("例如：python.exe\nD:\\Exam\\examclient.exe").Height(96).FillWidth()
		if a.closeProgramsError != "" {
			ui.Text(c, a.closeProgramsError).FontSize(12).TextColor(ui.Hex("#B42318"))
		}
		ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
			if ui.Button(c, "取消").Clicked() {
				a.closeProgramsOpen = false
			}
			if ui.PrimaryButton(c, "确定").Clicked() {
				a.confirmCloseProgramsDialog()
			}
		})
	})
}

func (a *App) confirmCloseProgramsDialog() {
	req := core.CloseProgramsRequest{Keep: splitExceptions(a.closeProgramsKeep)}
	a.closeProgramsOpen = false
	a.closeProgramsError = ""
	a.closeProgramsMu.Lock()
	a.closeProgramsClosed, a.closeProgramsMachines = 0, 0
	a.closeProgramsMu.Unlock()
	a.sendControlEnvelope(protocol.MsgClosePrograms, req, a.closeProgramsTargets)
	if len(a.closeProgramsTargets) == 0 {
		a.statusNote = "已向全班下发：关闭正在运行的程序"
	} else {
		a.statusNote = fmt.Sprintf("已向 %d 台学生机下发：关闭正在运行的程序", len(a.closeProgramsTargets))
	}
}

// RecordCloseProgramsResult counts what the students report back, so the
// teacher sees the cleanup actually happened instead of a sent-only note.
func (a *App) RecordCloseProgramsResult(result core.CloseProgramsResult) {
	a.closeProgramsMu.Lock()
	a.closeProgramsClosed += len(result.Closed)
	a.closeProgramsMachines++
	closed, machines := a.closeProgramsClosed, a.closeProgramsMachines
	a.closeProgramsMu.Unlock()
	a.statusNote = fmt.Sprintf("已关闭 %d 个程序（%d 台学生机已上报）", closed, machines)
	a.Invalidate()
}

// splitExceptions turns the dialog text into one pattern per non-empty line;
// commas separate too, since a teacher may paste a list on one line.
func splitExceptions(text string) []string {
	var out []string
	for _, line := range strings.FieldsFunc(text, func(r rune) bool { return r == '\n' || r == '\r' || r == ',' || r == ';' }) {
		if entry := strings.TrimSpace(line); entry != "" {
			out = append(out, entry)
		}
	}
	return out
}
