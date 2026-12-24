package student

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"nexlab/internal/core"
	"nexlab/internal/exam"
	"nexlab/internal/ui/demo"
)

func TestStudentShowsTeacherEssayScore(t *testing.T) {
	svc := exam.NewService()
	paper := core.ExamPaper{
		ID: "paper-result", Title: "简答展示", PublishedAt: time.Now(),
		Questions: []core.ExamQuestion{
			{ID: "q1", Kind: core.QuestionSingle, Prompt: "1+1", Options: []string{"1", "2"}, Answer: []string{"2"}, Points: 10},
			{ID: "q2", Kind: core.QuestionEssay, Prompt: "谈谈你对局域网的理解", Points: 30},
		},
	}
	svc.PublishPaper(paper)
	app := New(Options{
		StudentID: "stu-01", StudentNo: "202601", MachineName: "LAB-PC01", Channel: "301机房",
		Services: Services{
			Transport: demo.NewTransport("301机房", 1), Media: demo.NewMedia(), Control: demo.NewControl(),
			Classroom: demo.NewClassroom(), Files: demo.NewFileTransfer(), Exam: svc,
		},
	})
	defer app.Close()
	app.HandleExamPublished(paper)
	app.mu.Lock()
	app.examAnswers["q1"] = "2"
	app.examAnswers["q2"] = "局域网是覆盖较小范围的计算机网络"
	app.mu.Unlock()
	app.SubmitExam()

	tester := ui.NewTester(app.View, 920, 560)
	tester.Frame()
	if !tester.HasText("已提交 · 由教师评分") {
		t.Fatal("ungraded submission should say 由教师评分")
	}

	// Score for another paper is ignored.
	app.HandleExamResult(core.ExamSubmission{PaperID: "other", Score: 99, MaxScore: 100})
	tester.Frame()
	if app.examGraded || tester.HasText("已评分") {
		t.Fatal("score for another paper must be ignored")
	}

	// Ungraded essay shows no per-question score until the teacher grades it.
	if tester.HasText("得分 22 分") {
		t.Fatal("unexpected essay score before grading")
	}
	app.HandleExamResult(core.ExamSubmission{
		PaperID: "paper-result", StudentID: "stu-01", Score: 32, MaxScore: 40,
		EssayScores: map[string]int{"q2": 22},
	})
	tester.Frame()
	if !app.examGraded {
		t.Fatal("graded flag not set")
	}
	if !tester.HasText("已评分 · 得分 32 / 40") {
		t.Fatal("graded badge missing total score")
	}
	if !tester.HasText("2. [简答] 谈谈你对局域网的理解 (30分) · 得分 22 分") {
		t.Fatal("graded essay question missing per-question score")
	}
	if app.statusNote != "教师已评分：32 / 40 分" {
		t.Fatalf("status note wrong: %q", app.statusNote)
	}
	if res := app.ExamResult(); res == nil || res.Score != 32 || res.EssayScores["q2"] != 22 {
		t.Fatalf("result not updated: %+v", res)
	}

	// Reopening clears the graded display; stale scores must not reapply.
	app.ReopenExam("paper-result")
	if app.examGraded {
		t.Fatal("reopen must clear graded flag")
	}
	tester.Frame()
	if tester.HasText("已评分") {
		t.Fatal("reopened exam still shows old grade")
	}
	app.HandleExamResult(core.ExamSubmission{PaperID: "paper-result", Score: 32, MaxScore: 40})
	if app.examGraded {
		t.Fatal("grade arriving after reopen must be ignored")
	}
}
