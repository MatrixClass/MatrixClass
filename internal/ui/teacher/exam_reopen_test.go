package teacher

import (
	"path/filepath"
	"testing"
	"time"

	"nexlab/internal/core"
	"nexlab/internal/exam"
	"nexlab/internal/store"
	"nexlab/internal/ui/demo"
)

func TestReopenedStudentStaysUnlockedAfterTeacherRestart(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "teacher.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	paper := core.ExamPaper{
		ID: "paper-reopen", Title: "解锁重交", DurationSec: 60, PublishedAt: time.Now().Add(-2 * time.Hour),
		Questions: []core.ExamQuestion{{ID: "q1", Kind: core.QuestionSingle, Prompt: "1+1", Options: []string{"1", "2"}, Answer: []string{"2"}, Points: 10}},
	}
	svc := exam.NewService()
	svc.PublishPaper(paper)
	if err := db.SaveExamPaper(paper); err != nil {
		t.Fatal(err)
	}
	graded, err := svc.SubmitAnswerChecked(core.ExamSubmission{
		PaperID: paper.ID, StudentID: "stu-01", Answers: map[string][]string{"q1": {"1"}},
	}, paper.PublishedAt.Add(time.Minute))
	if err != nil {
		t.Fatalf("first submit: %v", err)
	}
	if err := db.SaveExamSubmission(graded); err != nil {
		t.Fatal(err)
	}

	newApp := func(examSvc *exam.Service) *App {
		return New(Options{
			TeacherID: "teacher-test", TeacherName: "教师端", Channel: "301机房", Store: db,
			Services: Services{
				Transport: demo.NewTransport("301机房", 6), Media: demo.NewMedia(), Control: demo.NewControl(),
				Classroom: demo.NewClassroom(), Files: demo.NewFileTransfer(), Exam: examSvc,
			},
		})
	}

	app := newApp(svc)
	app.reopenExamSubmission(paper.ID, "stu-01")
	if err := app.Close(); err != nil {
		t.Fatal(err)
	}

	// Teacher restarts: a fresh exam service loaded from the same database.
	restarted := exam.NewService()
	after := newApp(restarted)
	defer after.Close()
	if _, err := restarted.SubmitAnswerChecked(core.ExamSubmission{
		PaperID: paper.ID, StudentID: "stu-01", Answers: map[string][]string{"q1": {"2"}},
	}, time.Now()); err != nil {
		t.Fatalf("reopened student rejected after teacher restart: %v", err)
	}
}
