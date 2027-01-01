package teacher

import (
	"fmt"
	"strings"
	"time"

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
	a.requestProgramList()
}

func (a *App) requestProgramList() {
	a.closePrograms = nil
	a.sendControlEnvelope(protocol.MsgProgramListReq, nil, a.closeProgramsTargets)
}

// closeOneProgram closes a single program on the targets, like 极域's
// 终止应用程序 on a process row.
func (a *App) closeOneProgram(name string) {
	requestID := fmt.Sprintf("close-%d", time.Now().UnixNano())
	a.sendControlEnvelopeWithRequest(protocol.MsgClosePrograms, core.CloseProgramsRequest{Only: []string{name}}, a.closeProgramsTargets, requestID)
	kept := a.closePrograms[:0]
	for _, program := range a.closePrograms {
		if program.Name != name {
			kept = append(kept, program)
		}
	}
	a.closePrograms = kept
	a.statusNote = "已要求关闭 " + name
}

func (a *App) buildCloseProgramsDialog(c *ui.Context, pal theme.Palette) {
	scale := "全班学生机"
	if n := len(a.closeProgramsTargets); n > 0 {
		scale = fmt.Sprintf("%d 台选中的学生机", n)
	}
	ui.Column(c).Width(520).Background(pal.Canvas).Border(1, pal.CardBorder).Radius(4).Padding(16).Gap(10).Children(func() {
		ui.Text(c, "关闭学生机正在运行的程序").FontSize(15).Bold()
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, "运行中的程序（"+scale+"）").FontSize(12).Bold().TextColor(pal.TextMuted)
			ui.Spacer(c)
			if ui.Button(c, "刷新列表").Padding(2, 8).Clicked() {
				a.requestProgramList()
			}
		})
		ui.Scroll(c).Height(150).FillWidth().ScrollbarAxes(false, true).Scrollbars(true).KeepScrollbars(true).Background(pal.Card).Border(1, pal.CardBorder).Padding(6).Children(func() {
			if len(a.closePrograms) == 0 {
				ui.Text(c, "暂无运行中的程序（或学生机未响应）").FontSize(12).TextColor(pal.TextMuted)
				return
			}
			for _, program := range a.closePrograms {
				programCopy := program
				ui.Row(c).Key("close-program-"+programCopy.Name).FillWidth().AlignItems(ui.Center).Gap(6).Padding(3, 6).Children(func() {
					ui.Column(c).Grow(1).Gap(1).Children(func() {
						ui.Text(c, programCopy.Name).FontSize(12).SingleLine()
						if programCopy.Path != "" {
							ui.Text(c, programCopy.Path).FontSize(10).SingleLine().TextColor(pal.TextMuted)
						}
					})
					if ui.Button(c, "关闭").Padding(2, 8).Clicked() {
						a.closeOneProgram(programCopy.Name)
					}
				})
			}
		})
		ui.Divider(c)
		ui.Text(c, "关闭全部：先请求正常退出，未退出的强制结束。系统进程、桌面外壳和教师端自身不受影响。").FontSize(12).TextColor(pal.TextMuted)
		ui.Text(c, "例外（每行一个，可写程序名或完整路径；留空表示全部关闭）").FontSize(12).TextColor(pal.TextMuted)
		ui.TextArea(c, &a.closeProgramsKeep).Placeholder("例如：python.exe\nD:\\Exam\\examclient.exe").Height(76).FillWidth()
		if a.closeProgramsError != "" {
			ui.Text(c, a.closeProgramsError).FontSize(12).TextColor(ui.Hex("#B42318"))
		}
		ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
			if ui.Button(c, "取消").Clicked() {
				a.closeProgramsOpen = false
			}
			if ui.PrimaryButton(c, "全部关闭").Clicked() {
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
	a.sendControlEnvelopeWithRequest(protocol.MsgClosePrograms, req, a.closeProgramsTargets, fmt.Sprintf("closeall-%d", time.Now().UnixNano()))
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
