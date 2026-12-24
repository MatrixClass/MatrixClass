package teacher

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"nexlab/internal/core"
	"nexlab/internal/exam"
	"nexlab/internal/protocol"
	"nexlab/internal/store"
	"nexlab/internal/ui/demo"
)

func newGradedEssayFixture(t *testing.T) (*App, *exam.Service, *store.Store, *demo.Transport, core.ExamPaper) {
	t.Helper()
	svc := exam.NewService()
	paper := core.ExamPaper{
		ID:          "paper-essay",
		Title:       "简答批改测试",
		DurationSec: 3600,
		PublishedAt: time.Now(),
		Questions: []core.ExamQuestion{
			{ID: "q1", Kind: core.QuestionSingle, Prompt: "单选题", Options: []string{"A", "B"}, Answer: []string{"A"}, Points: 20},
			{ID: "q2", Kind: core.QuestionEssay, Prompt: "简述 TCP 三次握手", Points: 30},
			{ID: "q3", Kind: core.QuestionEssay, Prompt: "简述 UDP 特点", Points: 50},
		},
	}
	svc.PublishPaper(paper)
	sub := core.ExamSubmission{
		PaperID: paper.ID, StudentID: "stu-01", Submitted: time.Now(),
		Answers: map[string][]string{"q1": {"A"}, "q2": {"客户端发 SYN，服务端回 SYN+ACK，客户端再 ACK"}, "q3": {}},
	}
	graded, err := svc.SubmitAnswerChecked(sub, time.Now())
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	db, err := store.Open(filepath.Join(t.TempDir(), "teacher.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := db.SaveExamSubmission(graded); err != nil {
		t.Fatalf("save submission: %v", err)
	}
	tr := demo.NewTransport("301机房", 6)
	app := New(Options{
		TeacherID: "teacher-test", TeacherName: "教师端", Channel: "301机房", Store: db,
		Services: Services{
			Transport: tr, Media: demo.NewMedia(), Control: demo.NewControl(),
			Classroom: demo.NewClassroom(), Files: demo.NewFileTransfer(), Exam: svc,
		},
	})
	t.Cleanup(func() { _ = app.Close() })
	return app, svc, db, tr, paper
}

func TestTeacherGradesEssayAndExportsUpdatedScore(t *testing.T) {
	app, svc, db, tr, paper := newGradedEssayFixture(t)
	tester := ui.NewTester(app.View, 1400, 900)
	tester.Frame()
	if err := tester.Click("随堂测验"); err != nil {
		t.Fatalf("open exam tab: %v", err)
	}
	tester.Frame()
	if err := tester.Click("批改"); err != nil {
		t.Fatalf("open essay grading panel: %v", err)
	}
	tester.Frame()
	if !tester.HasText("简答题批改") || !tester.HasText("学生作答：客户端发 SYN") {
		t.Fatal("grading panel must show the student's raw essay answer")
	}
	if !tester.HasText("第 1 题 [简答] 简述 TCP 三次握手（满分 30 分）") {
		t.Fatal("grading panel missing essay question prompt and max points")
	}

	// q2 before grading carried no points; give 25 of 30.
	app.essayGradeInputs["stu-01"]["q2"] = "25"
	// Out-of-range and non-numeric handling: q3 gets an over-max value, clamped to 50.
	app.essayGradeInputs["stu-01"]["q3"] = "999"
	if err := tester.Click("保存评分"); err != nil {
		t.Fatalf("click 保存评分: %v", err)
	}
	tester.Frame()

	got, ok := svc.Submission(paper.ID, "stu-01")
	if !ok {
		t.Fatal("submission missing")
	}
	// q1 20 + q2 25 + q3 clamped 50 = 95 / 100
	if got.Score != 95 || got.MaxScore != 100 {
		t.Fatalf("score not recomputed: %d / %d", got.Score, got.MaxScore)
	}
	if got.EssayScores["q2"] != 25 || got.EssayScores["q3"] != 50 {
		t.Fatalf("essay scores wrong: %+v", got.EssayScores)
	}
	if !strings.Contains(app.statusNote, "95 / 100") {
		t.Fatalf("status note missing score: %q", app.statusNote)
	}

	// Persisted essay scores survive a reload from SQLite.
	subs, err := db.LoadExamSubmissions(paper.ID)
	if err != nil || len(subs) != 1 {
		t.Fatalf("load submissions: %v (%d)", err, len(subs))
	}
	if subs[0].Score != 95 || subs[0].MaxScore != 100 || subs[0].EssayScores["q2"] != 25 {
		t.Fatalf("persisted grading wrong: %+v", subs[0])
	}

	// The student receives MsgExamResult with the recomputed total.
	waitForTeacherFileTasks(t, time.Second, func() bool { return countSent(tr, protocol.MsgExamResult) >= 1 })
	var result core.ExamSubmission
	for _, env := range tr.Broadcasts() {
		if env.Type == protocol.MsgExamResult {
			if len(env.TargetIDs) != 1 || env.TargetIDs[0] != "stu-01" {
				t.Fatalf("result sent to wrong targets: %v", env.TargetIDs)
			}
			if err := json.Unmarshal(env.Payload, &result); err != nil {
				t.Fatalf("decode result: %v", err)
			}
			break
		}
	}
	if result.Score != 95 || result.MaxScore != 100 || result.EssayScores["q3"] != 50 {
		t.Fatalf("result payload wrong: %+v", result)
	}
	if len(result.Answers) != 0 {
		t.Fatal("result payload must not echo answers back")
	}

	// Export reflects the teacher's essay points.
	csv, err := svc.ExportResultsCSV(paper.ID)
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	if !strings.Contains(string(csv), "95") || !strings.Contains(string(csv), "100") {
		t.Fatalf("exported CSV missing updated score:\n%s", csv)
	}

	// The list shows the refreshed total.
	if !tester.HasText("95 / 100 分") {
		t.Fatal("submission list did not refresh total score")
	}

	// A non-integer point value is rejected without changing scores.
	app.essayGradeInputs["stu-01"]["q2"] = "abc"
	if app.saveEssayGrades(paper.ID, "stu-01") {
		t.Fatal("non-numeric points must be rejected")
	}
	if got, _ := svc.Submission(paper.ID, "stu-01"); got.Score != 95 {
		t.Fatalf("score changed after invalid input: %d", got.Score)
	}
}
