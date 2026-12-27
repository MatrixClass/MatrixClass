package teacher

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"nexlab/internal/core"
	"nexlab/internal/ui/theme"
)

// Class manager modes for classEditIdx.
const (
	classModeList  = -1
	classModeNew   = -2
	classModeFirst = 0
)

// syncClassBook keeps the active class in step with the roster text: the roster
// textarea in Settings and a.rosterInput always edit the active class.
func (a *App) syncClassBook() {
	if len(a.classBook.Classes) == 0 {
		a.classBook.Classes = []core.ClassRoster{{Name: "班级 1"}}
	}
	idx := a.activeClassIndex()
	if idx < 0 {
		idx = 0
		a.classBook.Active = a.classBook.Classes[0].Name
	}
	a.classBook.Classes[idx].Roster = a.rosterInput
}

func (a *App) activeClassIndex() int {
	for i, c := range a.classBook.Classes {
		if c.Name == a.classBook.Active {
			return i
		}
	}
	return -1
}

// loadClassBook restores the saved classes; a roster saved before classes
// existed becomes 班级 1.
func (a *App) loadClassBook(raw string) {
	a.classBook = core.ClassBook{}
	if raw != "" {
		_ = json.Unmarshal([]byte(raw), &a.classBook)
	}
	a.syncClassBook()
	if idx := a.activeClassIndex(); idx >= 0 && a.classBook.Classes[idx].Roster != "" {
		a.rosterInput = a.classBook.Classes[idx].Roster
	}
}

func (a *App) encodeClassBook() string {
	a.syncClassBook()
	data, _ := json.Marshal(a.classBook)
	return string(data)
}

func (a *App) persistClassBook() {
	a.syncClassBook()
	if err := a.savePersistedSettings(); err != nil {
		a.statusNote = "保存班级失败: " + err.Error()
	}
}

func (a *App) openClassManager() {
	a.syncClassBook()
	a.classEditIdx = classModeList
	a.classDeleteIdx = -1
	a.classOpen = true
}

func (a *App) activateClass(idx int) {
	if idx < 0 || idx >= len(a.classBook.Classes) {
		return
	}
	a.classDeleteIdx = -1
	a.syncClassBook()
	a.classBook.Active = a.classBook.Classes[idx].Name
	a.rosterInput = a.classBook.Classes[idx].Roster
	a.persistClassBook()
	a.statusNote = "已激活班级: " + a.classBook.Active
	a.Invalidate()
}

func (a *App) newClass() {
	a.classDeleteIdx = -1
	// First unused "班级 N": numbering by len()+1 collides after a delete.
	name := ""
	for n := 1; name == ""; n++ {
		candidate := fmt.Sprintf("班级 %d", n)
		used := false
		for _, c := range a.classBook.Classes {
			if c.Name == candidate {
				used = true
				break
			}
		}
		if !used {
			name = candidate
		}
	}
	a.classNameInput = name
	a.classRosterInput = ""
	a.classEditIdx = classModeNew
}

func (a *App) editClass(idx int) {
	if idx < 0 || idx >= len(a.classBook.Classes) {
		return
	}
	a.classDeleteIdx = -1
	a.syncClassBook()
	a.classNameInput = a.classBook.Classes[idx].Name
	a.classRosterInput = a.classBook.Classes[idx].Roster
	a.classEditIdx = idx
}

func (a *App) deleteClass(idx int) {
	if idx < 0 || idx >= len(a.classBook.Classes) {
		return
	}
	a.classDeleteIdx = -1
	a.syncClassBook()
	removed := a.classBook.Classes[idx].Name
	a.classBook.Classes = append(a.classBook.Classes[:idx], a.classBook.Classes[idx+1:]...)
	if a.classBook.Active == removed {
		a.classBook.Active = ""
		a.rosterInput = ""
		if len(a.classBook.Classes) > 0 {
			a.classBook.Active = a.classBook.Classes[0].Name
			a.rosterInput = a.classBook.Classes[0].Roster
		}
	}
	a.classEditIdx = classModeList
	a.persistClassBook()
	a.statusNote = "已删除班级: " + removed
	a.Invalidate()
}

func (a *App) saveClassEdit() {
	name := strings.TrimSpace(a.classNameInput)
	if name == "" {
		a.statusNote = "班级名称不能为空"
		return
	}
	for i, c := range a.classBook.Classes {
		if i != a.classEditIdx && c.Name == name {
			a.statusNote = "已有同名班级: " + name
			return
		}
	}
	wasActive := a.classBook.Active == "" || (a.classEditIdx >= classModeFirst && a.classBook.Classes[a.classEditIdx].Name == a.classBook.Active)
	if a.classEditIdx == classModeNew {
		a.classBook.Classes = append(a.classBook.Classes, core.ClassRoster{Name: name, Roster: a.classRosterInput})
	} else {
		a.classBook.Classes[a.classEditIdx] = core.ClassRoster{Name: name, Roster: a.classRosterInput}
	}
	if wasActive {
		a.classBook.Active = name
		a.rosterInput = a.classRosterInput
	}
	a.classEditIdx = classModeList
	a.persistClassBook()
	a.statusNote = fmt.Sprintf("已保存班级: %s（%d 人）", name, len(core.ParseRoster(a.classRosterInput)))
	a.Invalidate()
}

func (a *App) buildClassModal(c *ui.Context, pal theme.Palette) {
	if a.classEditIdx != classModeList {
		a.buildClassEditor(c, pal)
		return
	}
	ui.Column(c).Width(600).Height(460).Background(pal.Canvas).Border(1, pal.CardBorder).Radius(4).Padding(16).Gap(10).Children(func() {
		ui.Text(c, "管理班级").FontSize(15).Bold()
		ui.Text(c, "创建、编辑和激活班级。发起点名时只下发激活班级的名单。").FontSize(11).TextColor(pal.TextMuted)
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, "班级名称").FontSize(12).Bold().Grow(1)
			ui.Text(c, "人数").FontSize(12).Bold().Width(50)
			ui.Text(c, "激活").FontSize(12).Bold().Width(40)
			ui.Text(c, "操作").FontSize(12).Bold().Width(220)
		})
		ui.Divider(c)
		ui.Scroll(c).Grow(1).FillWidth().Gap(6).ScrollbarAxes(false, true).Scrollbars(true).KeepScrollbars(true).Children(func() {
			for i, cl := range a.classBook.Classes {
				i, cl := i, cl
				active := cl.Name == a.classBook.Active
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
					name := cl.Name
					mark := "否"
					if active {
						name = "✓ " + name
						mark = "是"
					}
					ui.Text(c, name).FontSize(13).Grow(1)
					ui.Text(c, fmt.Sprintf("%d", len(core.ParseRoster(cl.Roster)))).FontSize(12).Width(50)
					ui.Text(c, mark).FontSize(12).Width(40)
					// Same 220 as the header's 操作 column: auto-width buttons
					// otherwise steal width from the name column and every
					// column right of it shifts.
					ui.Row(c).Width(220).AlignItems(ui.Center).Gap(8).Children(func() {
						if ui.Button(c, "激活").FontSize(11).Padding(3, 8).Clicked() {
							a.activateClass(i)
						}
						if ui.Button(c, "编辑").FontSize(11).Padding(3, 8).Clicked() {
							a.editClass(i)
						}
						// Two clicks: one click on 删除 arms the row, so a class and
						// its roster are never wiped by a mis-click.
						if a.classDeleteIdx == i {
							if ui.Button(c, "确认删除").FontSize(11).Padding(3, 8).Clicked() {
								a.deleteClass(i)
							}
							if ui.Button(c, "取消").FontSize(11).Padding(3, 8).Clicked() {
								a.classDeleteIdx = -1
							}
						} else if ui.Button(c, "删除").FontSize(11).Padding(3, 8).Clicked() {
							a.classDeleteIdx = i
						}
					})
				})
			}
		})
		ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
			if ui.Button(c, "新建班级").Clicked() {
				a.newClass()
			}
			if ui.Button(c, "关闭").Clicked() {
				a.classOpen = false
			}
		})
	})
}

func (a *App) buildClassEditor(c *ui.Context, pal theme.Palette) {
	title := "编辑班级"
	if a.classEditIdx == classModeNew {
		title = "新建班级"
	}
	ui.Column(c).Width(600).Height(460).Background(pal.Canvas).Border(1, pal.CardBorder).Radius(4).Padding(16).Gap(10).Children(func() {
		ui.Text(c, title).FontSize(15).Bold()
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, "班级名称").FontSize(12).Bold().Width(70)
			ui.TextInput(c, &a.classNameInput).Grow(1).Placeholder("班级名称")
		})
		ui.Text(c, "学生名单：一行一条 学号,姓名,班级（学号或班级可省略），也可导入 Excel（.xlsx，三列：学号、姓名、班级）。").FontSize(11).TextColor(pal.TextMuted)
		ui.TextArea(c, &a.classRosterInput).Placeholder("学号,姓名,班级（每行一名学生）").Height(190).FillWidth()
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			if ui.Button(c, "从文件导入...").Padding(4, 10).Clicked() {
				a.openRosterFilePickerInto(&a.classRosterInput)
			}
			if ui.Button(c, "下载 Excel 模板").Padding(4, 10).Clicked() {
				a.saveRosterTemplate()
			}
			ui.Text(c, fmt.Sprintf("已识别 %d 人", len(core.ParseRoster(a.classRosterInput)))).FontSize(11).TextColor(pal.TextMuted)
		})
		ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
			if ui.Button(c, "返回列表").Clicked() {
				a.classEditIdx = classModeList
			}
			if ui.PrimaryButton(c, "保存").Clicked() {
				a.saveClassEdit()
			}
		})
	})
}
