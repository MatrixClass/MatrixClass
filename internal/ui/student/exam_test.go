package student

import (
	"testing"
	"time"

	"nexlab/internal/core"
	"nexlab/internal/exam"
)

func TestExamLocksAfterSubmitAndUnlocksOnTeacherReopen(t *testing.T) {
	svc := exam.NewService()
	paper := core.ExamPaper{
		ID:          "paper-ui",
		Title:       "UI Lock",
		DurationSec: 0,
		Questions:   []core.ExamQuestion{{ID: "q1", Kind: core.QuestionSingle, Prompt: "1+1", Options: []string{"1", "2"}, Answer: []string{"2"}, Points: 10}},
	}
	svc.PublishPaper(paper)
	app := New(Options{Services: Services{Exam: svc}})
	app.HandleExamPublished(paper)

	now := time.Now()
	app.mu.Lock()
	if app.examLockedLocked(now) {
		t.Fatal("fresh paper must not be locked")
	}
	sub := core.ExamSubmission{PaperID: paper.ID, StudentID: app.studentID, Answers: map[string][]string{"q1": {"2"}}}
	app.examResult = &sub
	if !app.examLockedLocked(now) {
		t.Fatal("submitted paper must be locked")
	}
	app.mu.Unlock()

	app.ReopenExam(paper.ID)
	app.mu.Lock()
	defer app.mu.Unlock()
	if app.examResult != nil || !app.examReopened {
		t.Fatalf("reopen should clear result and set reopened: result=%v reopened=%v", app.examResult, app.examReopened)
	}
	if app.examLockedLocked(now) {
		t.Fatal("teacher-reopened paper must be editable again")
	}
}

func TestExamExpiresAtDeadlineUnlessReopened(t *testing.T) {
	svc := exam.NewService()
	paper := core.ExamPaper{ID: "paper-expire", DurationSec: 0, Questions: []core.ExamQuestion{{ID: "q1", Prompt: "Q"}}}
	svc.PublishPaper(paper)
	app := New(Options{Services: Services{Exam: svc}})
	app.HandleExamPublished(paper)
	deadline := time.Now().Add(-time.Second)
	app.mu.Lock()
	app.examDeadline = deadline
	if !app.examLockedLocked(time.Now()) {
		t.Fatal("paper must lock once the local deadline passed")
	}
	app.mu.Unlock()

	app.ReopenExam(paper.ID)
	app.mu.Lock()
	defer app.mu.Unlock()
	if app.examLockedLocked(time.Now()) {
		t.Fatal("teacher reopen must allow late submission")
	}
}
