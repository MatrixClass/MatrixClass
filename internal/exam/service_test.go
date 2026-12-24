package exam

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"nexlab/internal/core"
)

func samplePaper() core.ExamPaper {
	return core.ExamPaper{
		ID:          "paper-1",
		Title:       "Computer Networks Quiz",
		DurationSec: 600,
		Questions: []core.ExamQuestion{
			{ID: "q1", Kind: core.QuestionSingle, Prompt: "KCP uses which transport?", Options: []string{"TCP", "UDP"}, Answer: []string{"UDP"}, Points: 20},
			{ID: "q2", Kind: core.QuestionMulti, Prompt: "Permissive licenses?", Options: []string{"MIT", "BSD", "GPL", "Apache-2.0"}, Answer: []string{"MIT", "BSD", "Apache-2.0"}, Points: 30},
			{ID: "q3", Kind: core.QuestionBool, Prompt: "FEC recovers lost shards.", Options: []string{"True", "False"}, Answer: []string{"True"}, Points: 20},
			{ID: "q4", Kind: core.QuestionEssay, Prompt: "Explain ARQ.", Points: 30},
		},
	}
}

func TestPublishGradeAndStats(t *testing.T) {
	svc := NewService()
	paper := samplePaper()
	svc.PublishPaper(paper)

	active := svc.GetActivePaper()
	if active == nil || active.ID != "paper-1" {
		t.Fatalf("unexpected active paper: %+v", active)
	}

	sub1 := svc.SubmitAnswer(core.ExamSubmission{
		PaperID:   "paper-1",
		StudentID: "stu-1",
		Answers: map[string][]string{
			"q1": {"UDP"},
			"q2": {"Apache-2.0", "MIT", "BSD"},
			"q3": {"True"},
			"q4": {"Automatic Repeat reQuest"},
		},
	})
	if sub1.Score != 70 || sub1.MaxScore != 100 {
		t.Fatalf("expected 70/100 before essay grading, got %d/%d", sub1.Score, sub1.MaxScore)
	}

	graded, err := svc.GradeEssay("paper-1", "stu-1", "q4", 30)
	if err != nil {
		t.Fatalf("GradeEssay failed: %v", err)
	}
	if graded.Score != 100 {
		t.Fatalf("expected 100 after essay grading, got %d", graded.Score)
	}

	sub2 := svc.SubmitAnswer(core.ExamSubmission{
		PaperID:   "paper-1",
		StudentID: "stu-2",
		Answers: map[string][]string{
			"q1": {"TCP"},
			"q2": {"MIT", "BSD"},
			"q3": {"true"},
		},
	})
	if sub2.Score != 20 {
		t.Fatalf("expected 20 for stu-2, got %d", sub2.Score)
	}

	stats := svc.ComputeStats("paper-1")
	if stats.TotalSubmitted != 2 || stats.AverageScore != 60 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
	if stats.QuestionRates["q1"] != 0.5 || stats.QuestionRates["q3"] != 1.0 {
		t.Fatalf("unexpected question rates: %+v", stats.QuestionRates)
	}
}

func TestImportExportJSONAndCSV(t *testing.T) {
	svc := NewService()
	raw, err := json.Marshal(samplePaper())
	if err != nil {
		t.Fatalf("marshal failed: %v", err)
	}
	imported, err := svc.ImportPaperJSON(raw)
	if err != nil {
		t.Fatalf("ImportPaperJSON failed: %v", err)
	}
	if imported.Title != "Computer Networks Quiz" {
		t.Fatalf("unexpected title: %s", imported.Title)
	}
	exported, err := svc.ExportPaperJSON(imported.ID)
	if err != nil || !strings.Contains(string(exported), "paper-1") {
		t.Fatalf("ExportPaperJSON failed: err=%v", err)
	}

	svc.SubmitAnswer(core.ExamSubmission{
		PaperID:   "paper-1",
		StudentID: "stu-1",
		Answers:   map[string][]string{"q1": {"UDP"}},
	})
	csvBytes, err := svc.ExportResultsCSV("paper-1")
	if err != nil {
		t.Fatalf("ExportResultsCSV failed: %v", err)
	}
	if !strings.Contains(string(csvBytes), "paper-1,stu-1,20,100") {
		t.Fatalf("unexpected csv output:\n%s", string(csvBytes))
	}
	jsonBytes, err := svc.ExportResultsJSON("paper-1")
	if err != nil || !strings.Contains(string(jsonBytes), "stu-1") {
		t.Fatalf("ExportResultsJSON failed: %v", err)
	}
}

func TestRedactedPaperClearsAnswersWithoutMutatingSource(t *testing.T) {
	paper := samplePaper()
	red := RedactedPaper(paper)
	for _, q := range red.Questions {
		if len(q.Answer) != 0 {
			t.Fatalf("question %s still has answer %v", q.ID, q.Answer)
		}
	}
	if len(paper.Questions[0].Answer) == 0 {
		t.Fatalf("source paper was mutated")
	}
	red.Questions[0].Options[0] = "changed"
	if paper.Questions[0].Options[0] == "changed" {
		t.Fatalf("redacted paper shares option slice with source")
	}
	data, _ := json.Marshal(red)
	if strings.Contains(string(data), `"answer"`) {
		t.Fatalf("redacted JSON still contains answers: %s", data)
	}
}

func TestEssayScoresIgnoredFromPeerAndRestorable(t *testing.T) {
	svc := NewService()
	svc.PublishPaper(samplePaper())
	sub := svc.SubmitAnswer(core.ExamSubmission{
		PaperID:     "paper-1",
		StudentID:   "stu-1",
		Answers:     map[string][]string{"q1": {"UDP"}, "q4": {"text"}},
		EssayScores: map[string]int{"q4": 30},
	})
	if sub.Score != 20 || sub.EssayScores != nil {
		t.Fatalf("peer essay scores must be ignored, got score=%d essay=%v", sub.Score, sub.EssayScores)
	}
	graded, err := svc.GradeEssay("paper-1", "stu-1", "q4", 25)
	if err != nil {
		t.Fatalf("GradeEssay: %v", err)
	}
	if graded.Score != 45 || graded.EssayScores["q4"] != 25 {
		t.Fatalf("unexpected graded submission: %+v", graded)
	}

	// Simulate reload from persistence into a fresh service.
	fresh := NewService()
	fresh.PublishPaper(samplePaper())
	restored := fresh.RestoreSubmission(graded)
	if restored.Score != 45 || restored.EssayScores["q4"] != 25 {
		t.Fatalf("restore lost essay scores: %+v", restored)
	}
	if got := fresh.EssayScores("paper-1", "stu-1"); got["q4"] != 25 {
		t.Fatalf("EssayScores accessor: %v", got)
	}
	// A later resubmission keeps the teacher-side essay score.
	again := fresh.SubmitAnswer(core.ExamSubmission{PaperID: "paper-1", StudentID: "stu-1", Answers: map[string][]string{"q4": {"x"}}})
	if again.Score != 25 {
		t.Fatalf("expected essay score retained, got %d", again.Score)
	}
}

func TestSubmitAnswerCheckedLocksDuplicateUntilTeacherReopens(t *testing.T) {
	svc := NewService()
	svc.PublishPaper(samplePaper())
	now := time.Now()
	first, err := svc.SubmitAnswerChecked(core.ExamSubmission{
		PaperID:   "paper-1",
		StudentID: "stu-1",
		Answers:   map[string][]string{"q1": {"UDP"}},
	}, now)
	if err != nil {
		t.Fatalf("first submission rejected: %v", err)
	}
	if first.Score != 20 {
		t.Fatalf("unexpected first score: %d", first.Score)
	}
	if _, err := svc.SubmitAnswerChecked(core.ExamSubmission{
		PaperID:   "paper-1",
		StudentID: "stu-1",
		Answers:   map[string][]string{"q1": {"TCP"}},
	}, now.Add(time.Second)); !errors.Is(err, ErrSubmissionLocked) {
		t.Fatalf("expected ErrSubmissionLocked, got %v", err)
	}
	if got, ok := svc.Submission("paper-1", "stu-1"); !ok || got.Score != 20 {
		t.Fatalf("duplicate submission changed stored result: %+v ok=%v", got, ok)
	}
	if err := svc.ReopenSubmission("paper-1", "stu-1"); err != nil {
		t.Fatalf("ReopenSubmission: %v", err)
	}
	if _, ok := svc.Submission("paper-1", "stu-1"); ok {
		t.Fatal("reopen should discard the old submission")
	}
	second, err := svc.SubmitAnswerChecked(core.ExamSubmission{
		PaperID:   "paper-1",
		StudentID: "stu-1",
		Answers:   map[string][]string{"q1": {"UDP"}, "q3": {"True"}},
	}, now.Add(2*time.Second))
	if err != nil {
		t.Fatalf("resubmission after reopen rejected: %v", err)
	}
	if second.Score != 40 {
		t.Fatalf("unexpected second score: %d", second.Score)
	}
	if _, err := svc.SubmitAnswerChecked(core.ExamSubmission{
		PaperID:   "paper-1",
		StudentID: "stu-1",
		Answers:   map[string][]string{"q1": {"UDP"}},
	}, now.Add(3*time.Second)); !errors.Is(err, ErrSubmissionLocked) {
		t.Fatalf("reopened paper should lock again after resubmission, got %v", err)
	}
}

func TestSubmitAnswerCheckedRejectsLateSubmissionUnlessReopened(t *testing.T) {
	svc := NewService()
	paper := samplePaper()
	paper.PublishedAt = time.Now().Add(-time.Hour)
	svc.PublishPaper(paper)
	now := time.Now()
	if _, err := svc.SubmitAnswerChecked(core.ExamSubmission{
		PaperID:   "paper-1",
		StudentID: "late-stu",
		Answers:   map[string][]string{"q1": {"UDP"}},
	}, now); !errors.Is(err, ErrExamClosed) {
		t.Fatalf("expected ErrExamClosed, got %v", err)
	}
	if _, ok := svc.Submission("paper-1", "late-stu"); ok {
		t.Fatal("late submission must not be stored")
	}
	if err := svc.ReopenSubmission("paper-1", "late-stu"); err != nil {
		t.Fatal(err)
	}
	sub, err := svc.SubmitAnswerChecked(core.ExamSubmission{
		PaperID:   "paper-1",
		StudentID: "late-stu",
		Answers:   map[string][]string{"q1": {"UDP"}},
	}, now.Add(time.Second))
	if err != nil {
		t.Fatalf("teacher-reopened late submission rejected: %v", err)
	}
	if sub.Score != 20 {
		t.Fatalf("unexpected late submission score: %d", sub.Score)
	}
}

func TestSubmitAnswerCheckedRejectsUnknownPaper(t *testing.T) {
	svc := NewService()
	if _, err := svc.SubmitAnswerChecked(core.ExamSubmission{
		PaperID:   "missing",
		StudentID: "stu-1",
	}, time.Now()); !errors.Is(err, ErrPaperNotFound) {
		t.Fatalf("expected ErrPaperNotFound, got %v", err)
	}
}
