package teacher

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/chart"

	"nexlab/internal/core"
	"nexlab/internal/exam"
	"nexlab/internal/protocol"
	"nexlab/internal/ui/theme"
)

func (a *App) buildExamStatsTab(c *ui.Context, pal theme.Palette) {
	var paper *core.ExamPaper
	var stats core.ExamStats
	var subs []core.ExamSubmission
	if a.opts.Exam != nil {
		paper = a.opts.Exam.GetActivePaper()
		if paper != nil {
			stats = a.opts.Exam.ComputeStats(paper.ID)
			type subLister interface {
				ListSubmissions(paperID string) []core.ExamSubmission
			}
			if lister, ok := a.opts.Exam.(subLister); ok {
				subs = lister.ListSubmissions(paper.ID)
			}
		}
	}

	ui.Scroll(c).Grow(1).Padding(12).Gap(12).ScrollbarAxes(false, true).Scrollbars(true).KeepScrollbars(true).Children(func() {
		ui.Row(c).Gap(12).AlignItems(ui.Stretch).Children(func() {
			// Left: Quick paper builder & publisher
			ui.Column(c).Grow(1).Background(pal.Card).Border(1, pal.CardBorder).Radius(3).Padding(12).Gap(8).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "发布随堂测验").FontSize(14).Bold()
					ui.Spacer(c)
					ui.Badge(c, fmt.Sprintf("待发布题目: %d", len(a.examDraftQuestions)))
				})
				ui.Text(c, "测验标题").FontSize(12).TextColor(pal.TextMuted)
				ui.TextInput(c, &a.examTitleInput).Placeholder("输入试卷标题")
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Column(c).Width(130).Gap(4).Children(func() {
						ui.Text(c, "题型").FontSize(12).TextColor(pal.TextMuted)
						kindLabel := examKindDisplay(a.examKindInput)
						if ui.Select(c, &kindLabel, []string{"单选题", "多选题", "判断题", "简答题"}).Changed() {
							a.examKindInput = examKindValue(kindLabel)
						}
					})
					ui.Column(c).Width(110).Gap(4).Children(func() {
						ui.Text(c, "分值").FontSize(12).TextColor(pal.TextMuted)
						ui.NumberInput(c, &a.examPointsInput, 1, 100, 5)
					})
					ui.Column(c).Width(120).Gap(4).Children(func() {
						ui.Text(c, "时长(分钟)").FontSize(12).TextColor(pal.TextMuted)
						ui.NumberInput(c, &a.examDurInput, 1, 120, 1)
					})
				})
				ui.Text(c, "题目内容").FontSize(12).TextColor(pal.TextMuted)
				ui.TextInput(c, &a.examPromptInput).Placeholder("输入题干内容")
				switch core.QuestionKind(a.examKindInput) {
				case core.QuestionEssay:
					ui.Text(c, "简答题无需选项，提交后由教师评分").FontSize(11).TextColor(pal.TextMuted)
				case core.QuestionBool:
					ui.Text(c, "选项 (留空默认为：对,错)").FontSize(12).TextColor(pal.TextMuted)
					ui.TextInput(c, &a.examOptionsInput).Placeholder("对,错")
				default:
					ui.Text(c, "选项 (逗号分隔)").FontSize(12).TextColor(pal.TextMuted)
					ui.TextInput(c, &a.examOptionsInput).Placeholder("例如：A,B,C,D")
				}
				if core.QuestionKind(a.examKindInput) != core.QuestionEssay {
					ui.Text(c, "参考答案 (多选用逗号分隔)").FontSize(12).TextColor(pal.TextMuted)
					ui.TextInput(c, &a.examAnswerInput).Placeholder("必须与选项文字一致")
				}
				ui.Row(c).Gap(8).Children(func() {
					if ui.Button(c, "添加到试卷").Clicked() {
						a.addDraftQuestion()
					}
					if len(a.examDraftQuestions) > 0 {
						if ui.Button(c, "清空题目").Clicked() {
							a.examDraftQuestions = nil
						}
					}
					if ui.PrimaryButton(c, "下发随堂测验").Clicked() {
						a.publishExam()
					}
					if a.examPublished {
						ui.Text(c, "已下发至全班").FontSize(12).TextColor(pal.Success)
					}
				})
			})

			// Right: Live score & accuracy chart using mygo/ui/chart
			ui.Column(c).Grow(1).Background(pal.Card).Border(1, pal.CardBorder).Radius(3).Padding(12).Gap(8).Children(func() {
				title := "暂无已发布试卷"
				if paper != nil {
					title = paper.Title
				}
				ui.Row(c).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "作答统计与正确率").FontSize(14).Bold()
					ui.Spacer(c)
					ui.Badge(c, fmt.Sprintf("已交 %d 份 · 均分 %.1f", stats.TotalSubmitted, stats.AverageScore))
					if paper != nil {
						if ui.Button(c, "导出CSV").Padding(2, 8).Clicked() {
							a.exportExamCSV(paper.ID)
						}
					}
				})
				ui.Text(c, title).FontSize(12).TextColor(pal.TextMuted)

				if paper != nil && len(paper.Questions) > 0 {
					labels := make([]string, len(paper.Questions))
					values := make([]float64, len(paper.Questions))
					for i, q := range paper.Questions {
						labels[i] = fmt.Sprintf("Q%d", i+1)
						values[i] = stats.QuestionRates[q.ID] * 100
					}
					xScale := chart.NewBand(labels...).Padding(0.3, 0.15)
					yScale := chart.NewLinear(0, 100).Nice(5)
					chart.Plot(c, chart.Axes{
						Left:   yScale.Ticks(5),
						Bottom: xScale.Ticks(),
					}, func(area ui.Element) {
						area.Background(pal.Canvas).Border(1, pal.CardBorder).Radius(2)
						for i, v := range values {
							barColor := pal.Accent
							if v < 60 {
								barColor = pal.TextMuted
							}
							chart.Rect(c, xScale.Band(i), yScale.Span(0, v)).Background(barColor).Radius(2)
						}
					}).Height(190).Gap(8).Label("随堂测验正确率图表")
				}

				if len(subs) > 0 {
					ui.Text(c, "学生答卷明细").FontSize(12).Bold()
					for _, sub := range subs {
						sub := sub
						subLabel := sub.StudentID
						for _, st := range a.listStudents() {
							if st.ID == sub.StudentID {
								subLabel = st.MachineName
								if st.StudentNo != "" {
									subLabel += " (" + st.StudentNo + ")"
								}
								break
							}
						}
						hasEssay := examHasEssay(paper.Questions)
						ui.Column(c).Key("sub-" + sub.StudentID).FillWidth().Gap(4).Children(func() {
							ui.Row(c).Padding(4, 8).Background(pal.Canvas).Border(1, pal.CardBorder).Radius(2).AlignItems(ui.Center).Children(func() {
								ui.Text(c, subLabel).FontSize(12).Grow(1)
								ui.Text(c, fmt.Sprintf("%d / %d 分", sub.Score, sub.MaxScore)).FontSize(12).Bold()
								if hasEssay {
									label := "批改"
									if a.gradingSubID == sub.StudentID {
										label = "收起批改"
									}
									if ui.Button(c, label).Padding(2, 8).Clicked() {
										a.toggleEssayGrading(sub, paper)
									}
								}
								if ui.Button(c, "解锁重交").Padding(2, 8).Clicked() {
									a.reopenExamSubmission(paper.ID, sub.StudentID)
								}
							})
							if hasEssay && a.gradingSubID == sub.StudentID {
								a.buildEssayGradingPanel(c, pal, paper, sub)
							}
						})
					}
				}
			})
		})
	})
}

func examHasEssay(questions []core.ExamQuestion) bool {
	for _, q := range questions {
		if q.Kind == core.QuestionEssay {
			return true
		}
	}
	return false
}

// toggleEssayGrading expands or collapses one student's essay answers. The
// point inputs are seeded from the scores already recorded for that student.
func (a *App) toggleEssayGrading(sub core.ExamSubmission, paper *core.ExamPaper) {
	if a.gradingSubID == sub.StudentID {
		a.gradingSubID = ""
		return
	}
	a.gradingSubID = sub.StudentID
	if a.essayGradeInputs == nil {
		a.essayGradeInputs = make(map[string]map[string]string)
	}
	inputs := make(map[string]string)
	for _, q := range paper.Questions {
		if q.Kind != core.QuestionEssay {
			continue
		}
		if pts, ok := sub.EssayScores[q.ID]; ok {
			inputs[q.ID] = strconv.Itoa(pts)
		} else {
			inputs[q.ID] = "0"
		}
	}
	a.essayGradeInputs[sub.StudentID] = inputs
}

// buildEssayGradingPanel lists each essay question with the student's raw
// answer and a points input. 保存评分 applies GradeEssay to every question so
// the total score and the exported CSV stay in sync.
func (a *App) buildEssayGradingPanel(c *ui.Context, pal theme.Palette, paper *core.ExamPaper, sub core.ExamSubmission) {
	inputs := a.essayGradeInputs[sub.StudentID]
	if inputs == nil {
		inputs = make(map[string]string)
		a.essayGradeInputs[sub.StudentID] = inputs
	}
	ui.Column(c).Key("grading-"+sub.StudentID).FillWidth().Padding(8).Gap(6).Background(pal.Card).Border(1, pal.Accent).Radius(2).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "简答题批改").FontSize(12).Bold()
			ui.Spacer(c)
			if ui.PrimaryButton(c, "保存评分").Padding(2, 10).Clicked() {
				a.saveEssayGrades(paper.ID, sub.StudentID)
			}
		})
		n := 0
		for _, q := range paper.Questions {
			if q.Kind != core.QuestionEssay {
				continue
			}
			n++
			q := q
			answer := "（未作答）"
			if parts := sub.Answers[q.ID]; len(parts) > 0 {
				joined := strings.TrimSpace(strings.Join(parts, " "))
				if joined != "" {
					answer = joined
				}
			}
			ui.Column(c).Key("grade-item-"+q.ID).FillWidth().Padding(6).Gap(4).Background(pal.Canvas).Border(1, pal.CardBorder).Radius(2).Children(func() {
				ui.Text(c, fmt.Sprintf("第 %d 题 [简答] %s（满分 %d 分）", n, q.Prompt, q.Points)).FontSize(12).Bold()
				ui.Text(c, "学生作答："+answer).FontSize(12).TextColor(pal.Text)
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "得分").FontSize(11).TextColor(pal.TextMuted)
					val := inputs[q.ID]
					inp := ui.TextInput(c, &val).Width(72).Placeholder(fmt.Sprintf("0-%d", q.Points))
					if inp.Changed() {
						inputs[q.ID] = val
					}
					ui.Text(c, fmt.Sprintf("/ %d 分", q.Points)).FontSize(11).TextColor(pal.TextMuted)
				})
			})
		}
	})
}

// saveEssayGrades parses the point inputs for one student's essay answers,
// applies each with GradeEssay (which recomputes the total), persists the
// result and pushes the new score back to that student.
func (a *App) saveEssayGrades(paperID, studentID string) bool {
	type essayGrader interface {
		GradeEssay(paperID, studentID, questionID string, points int) (core.ExamSubmission, error)
	}
	grader, ok := a.opts.Exam.(essayGrader)
	if !ok {
		a.statusNote = "当前考试服务不支持简答批改"
		return false
	}
	paper := a.opts.Exam.GetActivePaper()
	if paper == nil {
		a.statusNote = "暂无已发布试卷"
		return false
	}
	inputs := a.essayGradeInputs[studentID]
	var graded core.ExamSubmission
	changed := false
	for _, q := range paper.Questions {
		if q.Kind != core.QuestionEssay {
			continue
		}
		pts, err := strconv.Atoi(strings.TrimSpace(inputs[q.ID]))
		if err != nil {
			a.statusNote = fmt.Sprintf("第 %q 题得分格式不正确，请填写整数", q.Prompt)
			return false
		}
		if pts < 0 {
			pts = 0
		}
		if pts > q.Points {
			pts = q.Points
		}
		next, gerr := grader.GradeEssay(paperID, studentID, q.ID, pts)
		if gerr != nil {
			a.statusNote = "评分保存失败: " + gerr.Error()
			return false
		}
		inputs[q.ID] = strconv.Itoa(pts)
		graded = next
		changed = true
	}
	if !changed {
		a.statusNote = "当前试卷没有简答题"
		return false
	}
	if a.store != nil {
		if err := a.store.SaveExamEssayScores(paperID, studentID, graded.EssayScores, graded.Score, graded.MaxScore); err != nil {
			a.statusNote = "评分已保存，但写入数据库失败: " + err.Error()
			return false
		}
	}
	// Tell the student their new score; answers are not echoed back.
	result := core.ExamSubmission{
		PaperID:     graded.PaperID,
		StudentID:   graded.StudentID,
		Score:       graded.Score,
		MaxScore:    graded.MaxScore,
		Submitted:   graded.Submitted,
		EssayScores: graded.EssayScores,
	}
	a.sendControlEnvelope(protocol.MsgExamResult, result, []string{studentID})
	a.statusNote = fmt.Sprintf("已保存评分：%d / %d 分", graded.Score, graded.MaxScore)
	a.Invalidate()
	return true
}

func (a *App) publishExam() {
	if a.opts.Exam == nil {
		return
	}
	questions := append([]core.ExamQuestion(nil), a.examDraftQuestions...)
	if len(questions) == 0 {
		q := a.buildCurrentDraftQuestion("q1")
		if strings.TrimSpace(q.Prompt) == "" {
			a.statusNote = "请先填写题干或添加题目后再发布"
			return
		}
		questions = []core.ExamQuestion{q}
	}
	title := strings.TrimSpace(a.examTitleInput)
	if title == "" {
		title = "随堂测验"
	}
	paper := core.ExamPaper{
		ID:          fmt.Sprintf("exam-%d", time.Now().Unix()),
		Title:       title,
		DurationSec: int(a.examDurInput) * 60,
		PublishedAt: time.Now(),
		Questions:   questions,
	}
	a.opts.Exam.PublishPaper(paper)
	if a.store != nil {
		_ = a.store.SaveExamPaper(paper)
	}
	a.examPublished = true
	// Students get the paper without correct answers; grading happens here.
	a.sendControlEnvelope(protocol.MsgExamPublish, exam.RedactedPaper(paper), nil)
	a.statusNote = fmt.Sprintf("已发布随堂测验: %s (%d 题)", paper.Title, len(questions))
}

func (a *App) buildCurrentDraftQuestion(id string) core.ExamQuestion {
	kind := core.QuestionKind(a.examKindInput)
	if kind == "" {
		kind = core.QuestionSingle
	}
	pts := int(a.examPointsInput)
	if pts <= 0 {
		pts = 20
	}
	var opts []string
	if kind != core.QuestionEssay {
		opts = splitCSV(a.examOptionsInput)
	}
	if kind == core.QuestionBool && len(opts) == 0 {
		opts = []string{"对", "错"}
	}
	ans := splitCSV(a.examAnswerInput)
	return core.ExamQuestion{
		ID:      id,
		Kind:    kind,
		Prompt:  a.examPromptInput,
		Options: opts,
		Answer:  ans,
		Points:  pts,
	}
}

func (a *App) addDraftQuestion() {
	id := fmt.Sprintf("q%d", len(a.examDraftQuestions)+1)
	q := a.buildCurrentDraftQuestion(id)
	if strings.TrimSpace(q.Prompt) == "" {
		a.statusNote = "请先填写题干内容"
		return
	}
	a.examDraftQuestions = append(a.examDraftQuestions, q)
	a.statusNote = fmt.Sprintf("已添加第 %d 题到待发布试卷", len(a.examDraftQuestions))
}

func (a *App) exportExamCSV(paperID string) {
	type csvExporter interface {
		ExportResultsCSV(paperID string) ([]byte, error)
	}
	exp, ok := a.opts.Exam.(csvExporter)
	if !ok {
		return
	}
	data, err := exp.ExportResultsCSV(paperID)
	if err != nil {
		a.statusNote = "导出成绩失败: " + err.Error()
		return
	}
	go func() {
		path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
			Title:       "导出随堂测验成绩 (CSV)",
			DefaultPath: paperID + "_results.csv",
			Filters:     []mygo.FileFilter{{Name: "CSV 表格", Extensions: []string{"csv"}}},
		})
		if err != nil || path == "" {
			return
		}
		note := "成绩已导出: " + path
		if werr := os.WriteFile(path, data, 0o644); werr != nil {
			note = "导出写入失败: " + werr.Error()
		}
		a.SetStatusNote(note)
		a.Invalidate()
	}()
}

// reopenExamSubmission unlocks one student so they can submit again. The
// teacher-side submission row is removed both from memory and storage, then a
// targeted protocol message clears the student's local "already submitted"
// state while keeping their saved answers editable.
func (a *App) reopenExamSubmission(paperID, studentID string) {
	type reopener interface {
		ReopenSubmission(paperID, studentID string) error
	}
	r, ok := a.opts.Exam.(reopener)
	if !ok {
		a.statusNote = "当前考试服务不支持解锁重交"
		return
	}
	if err := r.ReopenSubmission(paperID, studentID); err != nil {
		a.statusNote = "解锁失败: " + err.Error()
		return
	}
	persistErr := error(nil)
	if a.store != nil {
		persistErr = a.store.DeleteExamSubmission(paperID, studentID)
		if persistErr == nil {
			persistErr = a.store.SaveExamReopened(paperID, studentID)
		}
	}
	a.sendControlEnvelope(protocol.MsgExamReopen, map[string]string{"paper_id": paperID}, []string{studentID})
	if persistErr != nil {
		a.statusNote = "已解锁，但清理持久化答卷失败: " + persistErr.Error()
	} else {
		a.statusNote = "已解锁该学生，可重新提交答卷"
	}
	a.Invalidate()
}

func examKindDisplay(kind string) string {
	switch core.QuestionKind(kind) {
	case core.QuestionMulti:
		return "多选题"
	case core.QuestionBool:
		return "判断题"
	case core.QuestionEssay:
		return "简答题"
	default:
		return "单选题"
	}
}

func examKindValue(label string) string {
	switch label {
	case "多选题":
		return string(core.QuestionMulti)
	case "判断题":
		return string(core.QuestionBool)
	case "简答题":
		return string(core.QuestionEssay)
	default:
		return string(core.QuestionSingle)
	}
}
