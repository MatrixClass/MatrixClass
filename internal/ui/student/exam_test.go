package student

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"nexlab/internal/core"
	"nexlab/internal/exam"
	"nexlab/internal/ui/demo"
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

func TestRejectedSubmissionIsNotResentAtDeadline(t *testing.T) {
	svc := exam.NewService()
	paper := core.ExamPaper{ID: "paper-retry", DurationSec: 60, Questions: []core.ExamQuestion{{ID: "q1", Kind: core.QuestionSingle, Prompt: "1+1", Options: []string{"1", "2"}, Answer: []string{"2"}, Points: 10}}}
	svc.PublishPaper(paper)
	app := New(Options{
		StudentID: "stu-01", Channel: "301机房",
		Services: Services{
			Transport: demo.NewTransport("301机房", 1), Media: demo.NewMedia(), Control: demo.NewControl(),
			Classroom: demo.NewClassroom(), Files: demo.NewFileTransfer(), Exam: svc,
		},
	})
	defer app.Close()
	app.HandleExamPublished(paper)
	app.mu.Lock()
	app.examAnswers["q1"] = "2"
	app.mu.Unlock()
	app.SubmitExam()
	app.mu.Lock()
	if app.examResult == nil {
		app.mu.Unlock()
		t.Fatal("first submission was not sent")
	}
	app.mu.Unlock()

	app.HandleExamRejected(core.ExamRejection{PaperID: paper.ID, Code: "closed"})

	// The countdown is still running: the refusal must be visible now, not
	// only once the local deadline passes.
	tester := ui.NewTester(app.View, 920, 560)
	tester.Frame()
	if !tester.HasText("提交未被教师端接受") || tester.HasText("剩余") {
		t.Fatal("a refused sheet must show the refusal while the countdown still runs")
	}

	// The local deadline still comes: firing it must not send the refused
	// sheet again (the retry would show 已提交 until the teacher refuses it).
	app.mu.Lock()
	app.examDeadline = time.Now().Add(100 * time.Millisecond)
	app.scheduleExamDeadlineLocked(paper.ID)
	app.mu.Unlock()
	time.Sleep(400 * time.Millisecond)
	app.mu.Lock()
	defer app.mu.Unlock()
	if app.examResult != nil || app.examRejected != "closed" {
		t.Fatalf("refused sheet was resent at the deadline: result=%v rejected=%q", app.examResult, app.examRejected)
	}
}

func TestExamRejectionRollsBackSubmittedState(t *testing.T) {
	svc := exam.NewService()
	paper := core.ExamPaper{ID: "paper-reject", DurationSec: 0, Questions: []core.ExamQuestion{{ID: "q1", Kind: core.QuestionSingle, Prompt: "1+1", Options: []string{"1", "2"}, Answer: []string{"2"}, Points: 10}}}
	svc.PublishPaper(paper)
	app := New(Options{
		StudentID: "stu-01", Channel: "301机房",
		Services: Services{
			Transport: demo.NewTransport("301机房", 1), Media: demo.NewMedia(), Control: demo.NewControl(),
			Classroom: demo.NewClassroom(), Files: demo.NewFileTransfer(), Exam: svc,
		},
	})
	defer app.Close()
	app.HandleExamPublished(paper)
	app.mu.Lock()
	app.examAnswers["q1"] = "2"
	app.mu.Unlock()
	app.SubmitExam()

	// A late submission is refused by the teacher: the client must stop
	// claiming it was submitted.
	app.mu.Lock()
	app.examDeadline = time.Now().Add(-time.Minute)
	app.mu.Unlock()
	app.HandleExamRejected(core.ExamRejection{PaperID: paper.ID, Code: "closed"})
	app.mu.Lock()
	if app.examResult != nil || app.examRejected != "closed" {
		app.mu.Unlock()
		t.Fatalf("closed rejection must roll back: result=%v rejected=%q", app.examResult, app.examRejected)
	}
	app.mu.Unlock()
	tester := ui.NewTester(app.View, 920, 560)
	tester.Frame()
	if tester.HasText("已提交") || !tester.HasText("提交未被教师端接受") {
		t.Fatal("rejected late sheet must not look submitted")
	}

	// "locked" means the teacher already holds this student's sheet: keep it.
	sub := core.ExamSubmission{PaperID: paper.ID, StudentID: "stu-01"}
	app.mu.Lock()
	app.examResult = &sub
	app.mu.Unlock()
	app.HandleExamRejected(core.ExamRejection{PaperID: paper.ID, Code: "locked"})
	app.mu.Lock()
	defer app.mu.Unlock()
	if app.examResult == nil {
		t.Fatal("locked rejection must keep the submitted state")
	}
}
