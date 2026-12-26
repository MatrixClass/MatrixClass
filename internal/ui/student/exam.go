package student

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"nexlab/internal/core"
	"nexlab/internal/protocol"
	"nexlab/internal/ui/theme"
)

func (a *App) buildExamView(c *ui.Context, pal theme.Palette) {
	a.loadActivePaper()
	ui.Column(c).Fill().Padding(16).Gap(10).Background(pal.Canvas).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).DragWindow().Children(func() {
			title := "随堂测验答题卡"
			if a.activePaper != nil {
				title = a.activePaper.Title
			}
			ui.Text(c, title).FontSize(16).Bold().TextColor(pal.Accent)
			ui.Spacer(c)
			if a.activePaper == nil || a.examResult != nil {
				if ui.Button(c, "完成").Padding(4, 10).Clicked() {
					a.mu.Lock()
					a.mode = ModeBar
					a.mu.Unlock()
					a.syncWindow()
				}
			}
		})

		if a.activePaper == nil {
			ui.Text(c, "教师端暂未下发随堂测验试卷。").FontSize(13).TextColor(pal.TextMuted)
			return
		}
		a.mu.Lock()
		locked := a.examLockedLocked(time.Now())
		submitting := a.examSubmitting
		reopened := a.examReopened
		deadline := a.examDeadline
		graded := a.examGraded
		rejected := a.examRejected
		var essayScores map[string]int
		if graded && a.examResult != nil {
			essayScores = a.examResult.EssayScores
		}
		a.mu.Unlock()

		ui.Scroll(c.Key("student-exam-scroll")).Grow(1).FillWidth().ScrollbarAxes(false, true).Scrollbars(true).KeepScrollbars(true).Children(func() {
			ui.Column(c).FillWidth().Gap(10).Children(func() {
				for idx, q := range a.activePaper.Questions {
					q := q
					ui.Column(c).Key(q.ID).FillWidth().Padding(10).Radius(3).Background(pal.Card).Border(1, pal.CardBorder).Gap(6).Children(func() {
						kindLabel := examKindLabel(q.Kind)
						header := fmt.Sprintf("%d. [%s] %s (%d分)", idx+1, kindLabel, q.Prompt, q.Points)
						if q.Kind == core.QuestionEssay {
							if pts, ok := essayScores[q.ID]; ok {
								header += fmt.Sprintf(" · 得分 %d 分", pts)
							}
						}
						ui.Text(c, header).FontSize(13).Bold()
						cur := a.examAnswers[q.ID]
						options := q.Options
						if q.Kind == core.QuestionBool && len(options) == 0 {
							options = []string{"对", "错"}
						}
						if q.Kind != core.QuestionEssay && len(options) > 0 {
							ui.Row(c).Wrap().Gap(8).Children(func() {
								for _, opt := range options {
									opt := opt
									selected := examAnswerHas(cur, opt)
									lbl := opt
									if selected {
										lbl = "✓ " + opt
									}
									btn := ui.Button(c, lbl).Padding(4, 10).Radius(2).Disabled(locked)
									if selected {
										btn.Background(pal.Selection).Border(1, pal.Accent)
									}
									if btn.Clicked() && !locked {
										if q.Kind == core.QuestionMulti {
											a.examAnswers[q.ID] = toggleExamAnswer(cur, opt)
										} else {
											a.examAnswers[q.ID] = opt
										}
									}
								}
							})
							if q.Kind == core.QuestionMulti {
								ui.Text(c, "多选题：可选择多个选项，再次点击取消").FontSize(11).TextColor(pal.TextMuted)
							}
						} else {
							val := cur
							inp := ui.TextInput(c, &val).FillWidth().Placeholder("请输入作答...").Disabled(locked)
							if inp.Changed() && !locked {
								a.examAnswers[q.ID] = val
							}
						}
					})
				}
			})
		})

		ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
			if ui.PrimaryButton(c, "提交答卷").Padding(6, 18).Disabled(locked || submitting).Clicked() {
				a.SubmitExam()
			}
			switch {
			case reopened:
				ui.Badge(c, "教师已解锁 · 可修改后重新提交").Background(pal.Selection).TextColor(pal.Text)
			case locked && a.examResult != nil:
				// Papers arrive without answer keys, so the score is computed
				// by the teacher. Once a grade comes back, show it.
				grade := "已提交 · 由教师评分"
				if graded {
					grade = fmt.Sprintf("已评分 · 得分 %d / %d", a.examResult.Score, a.examResult.MaxScore)
				}
				ui.Badge(c, grade).Background(pal.Selection).TextColor(pal.Text)
			case rejected != "":
				// The teacher refused the sheet. Say so at once: waiting for
				// the local countdown to run out would keep showing 剩余 mm:ss
				// (and an enabled 提交答卷) for a submission that never landed.
				msg := "提交未被教师端接受 · 已超过截止时间"
				if rejected != "closed" {
					msg = "提交未被教师端接受 · 请重新提交"
				}
				ui.Badge(c, msg).Background(pal.Selection).TextColor(pal.Text)
			case locked:
				ui.Badge(c, "考试时间已到 · 已自动交卷").Background(pal.Selection).TextColor(pal.Text)
			case !deadline.IsZero():
				remaining := time.Until(deadline)
				if remaining < 0 {
					remaining = 0
				}
				total := int(remaining.Round(time.Second).Seconds())
				ui.Badge(c, fmt.Sprintf("剩余 %02d:%02d", total/60, total%60)).Background(pal.Selection).TextColor(pal.Text)
			}
		})
	})
}

func (a *App) SubmitExam() {
	a.submitExamAnswers()
}

// examAnswerSep joins multi-select answers inside one stored string; it is a
// control character so it never collides with option text or essay answers.
const examAnswerSep = "\x1f"

func splitExamAnswer(raw string) []string {
	var out []string
	for _, part := range strings.Split(raw, examAnswerSep) {
		if strings.TrimSpace(part) != "" {
			out = append(out, part)
		}
	}
	return out
}

func examAnswerHas(raw, opt string) bool {
	for _, part := range splitExamAnswer(raw) {
		if part == opt {
			return true
		}
	}
	return false
}

func toggleExamAnswer(raw, opt string) string {
	parts := splitExamAnswer(raw)
	out := parts[:0]
	found := false
	for _, part := range parts {
		if part == opt {
			found = true
			continue
		}
		out = append(out, part)
	}
	if !found {
		out = append(out, opt)
	}
	return strings.Join(out, examAnswerSep)
}

func examKindLabel(kind core.QuestionKind) string {
	switch kind {
	case core.QuestionMulti:
		return "多选"
	case core.QuestionBool:
		return "判断"
	case core.QuestionEssay:
		return "简答"
	default:
		return "单选"
	}
}

func (a *App) submitExamAnswers() {
	a.submitExamAnswersAtDeadline(false)
}

// submitExamAnswersAtDeadline sends the current answers. The deadline timer
// passes allowExpired=true so auto-collection still runs at the exact deadline,
// while manual clicks after the deadline remain blocked.
func (a *App) submitExamAnswersAtDeadline(allowExpired bool) {
	a.loadActivePaper()
	a.mu.Lock()
	if a.activePaper == nil || a.opts.Exam == nil || a.examSubmitting {
		a.mu.Unlock()
		return
	}
	if allowExpired {
		if a.examResult != nil && !a.examReopened {
			a.mu.Unlock()
			return
		}
	} else if a.examLockedLocked(time.Now()) {
		a.mu.Unlock()
		return
	}
	a.examSubmitting = true
	paperID := a.activePaper.ID
	ans := make(map[string][]string, len(a.examAnswers))
	keys := make([]string, 0, len(a.examAnswers))
	for k := range a.examAnswers {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if parts := splitExamAnswer(a.examAnswers[k]); len(parts) > 0 {
			ans[k] = parts
		}
	}
	a.mu.Unlock()

	sub := a.opts.Exam.SubmitAnswer(core.ExamSubmission{
		PaperID:   paperID,
		StudentID: a.studentID,
		Answers:   ans,
		Submitted: time.Now(),
	})
	if err := a.sendControl(protocol.MsgExamAnswer, sub); err != nil {
		a.mu.Lock()
		a.examSubmitting = false
		a.statusNote = "测验提交失败，请重试: " + err.Error()
		a.mu.Unlock()
		return
	}
	a.mu.Lock()
	if a.examTimer != nil {
		a.examTimer.Stop()
		a.examTimer = nil
	}
	subCopy := sub
	a.examResult = &subCopy
	a.examReopened = false
	a.examSubmitting = false
	a.examGraded = false
	a.examRejected = ""
	a.statusNote = "测验已提交，等待教师评分"
	a.mu.Unlock()
	a.Invalidate()
}

func (a *App) loadActivePaper() {
	if a.opts.Exam == nil {
		return
	}
	p := a.opts.Exam.GetActivePaper()
	if p != nil {
		a.activePaper = p
	}
}

func (a *App) ExamResult() *core.ExamSubmission { return a.examResult }

// HandleExamResult applies a score pushed by the teacher after grading essay
// answers. It only updates the student's own pending result for the same
// paper; unsolicited scores for another paper or a reopened exam are ignored.
func (a *App) HandleExamResult(result core.ExamSubmission) {
	a.mu.Lock()
	if a.activePaper == nil || a.examResult == nil || a.examReopened {
		a.mu.Unlock()
		return
	}
	if result.PaperID != "" && result.PaperID != a.activePaper.ID {
		a.mu.Unlock()
		return
	}
	a.examResult.Score = result.Score
	a.examResult.MaxScore = result.MaxScore
	if result.EssayScores != nil {
		a.examResult.EssayScores = result.EssayScores
	}
	a.examGraded = true
	a.statusNote = fmt.Sprintf("教师已评分：%d / %d 分", result.Score, result.MaxScore)
	a.mu.Unlock()
	a.Invalidate()
}

// HandleExamRejected rolls back the local "submitted" state when the teacher
// refused the answer sheet (deadline passed, paper gone), so the client stops
// showing a submission the teacher never recorded. "locked" means the teacher
// already holds this student's sheet, which is what the client shows anyway.
func (a *App) HandleExamRejected(rej core.ExamRejection) {
	if rej.Code == "locked" {
		return
	}
	a.mu.Lock()
	if a.activePaper == nil || (rej.PaperID != "" && a.activePaper.ID != rej.PaperID) {
		a.mu.Unlock()
		return
	}
	a.examResult = nil
	a.examSubmitting = false
	a.examGraded = false
	a.examReopened = false
	a.examRejected = rej.Code
	if rej.Code == "closed" {
		a.statusNote = "提交未送达：已超过截止时间，教师端未记录本次答卷"
	} else {
		a.statusNote = "提交未送达，请重新提交"
	}
	a.mu.Unlock()
	a.Invalidate()
}

// HandleExamPublished is called when the teacher distributes a paper. A new
// paper id resets answers/result; receiving the same paper again (for example
// after a reconnect) keeps existing progress.
func (a *App) HandleExamPublished(paper core.ExamPaper) {
	a.mu.Lock()
	if a.activePaper == nil || a.activePaper.ID != paper.ID {
		a.examAnswers = make(map[string]string)
		a.examResult = nil
		a.examReopened = false
		a.examSubmitting = false
		a.examGraded = false
		a.examRejected = ""
	}
	p := paper
	a.activePaper = &p
	a.examDeadlinePaper = paper.ID
	a.examDeadline = time.Time{}
	if paper.DurationSec > 0 {
		// Compute the local deadline from the receive time so a wrong student
		// machine clock cannot extend or shorten the exam unexpectedly.
		a.examDeadline = time.Now().Add(time.Duration(paper.DurationSec) * time.Second)
	}
	a.scheduleExamDeadlineLocked(paper.ID)
	a.mu.Unlock()
	a.OpenMode(ModeExam)
	a.Invalidate()
}

// ReopenExam clears the local submitted state after the teacher unlocks this
// student, allowing the answers to be edited and submitted again.
func (a *App) ReopenExam(paperID string) {
	a.mu.Lock()
	if a.activePaper == nil || (paperID != "" && a.activePaper.ID != paperID) {
		a.mu.Unlock()
		return
	}
	a.examResult = nil
	a.examReopened = true
	a.examSubmitting = false
	a.examGraded = false
	a.examRejected = ""
	a.statusNote = "教师已解锁本科目，可修改后重新提交"
	a.mu.Unlock()
	a.Invalidate()
}

func (a *App) scheduleExamDeadlineLocked(paperID string) {
	if a.examTimer != nil {
		a.examTimer.Stop()
		a.examTimer = nil
	}
	if paperID == "" || a.examDeadline.IsZero() {
		return
	}
	delay := time.Until(a.examDeadline)
	if delay < 0 {
		delay = 0
	}
	a.examTimer = time.AfterFunc(delay, func() {
		a.mu.Lock()
		// A sheet the teacher already refused is not sent again: the retry
		// would only flip the UI back to "submitted" until the next refusal.
		due := a.activePaper != nil && a.activePaper.ID == paperID &&
			a.examResult == nil && !a.examReopened && !a.examSubmitting && a.examRejected == ""
		a.mu.Unlock()
		if due {
			a.submitExamAnswersAtDeadline(true)
		}
	})
}

func (a *App) examLockedLocked(now time.Time) bool {
	if a.examReopened {
		return false
	}
	if a.examResult != nil {
		return true
	}
	return !a.examDeadline.IsZero() && !now.Before(a.examDeadline)
}
