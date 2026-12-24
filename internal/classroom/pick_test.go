package classroom

import (
	"errors"
	"math/rand"
	"testing"

	"nexlab/internal/core"
)

func pickStudents() []core.StudentInfo {
	return []core.StudentInfo{
		{ID: "stu-01", StudentNo: "20260101", MachineName: "PC-01", Status: core.StatusOnline, CheckedIn: true},
		{ID: "stu-02", StudentNo: "20260102", MachineName: "PC-02", Status: core.StatusOnline, CheckedIn: false},
		{ID: "stu-03", StudentNo: "20260103", MachineName: "PC-03", Status: core.StatusOffline, CheckedIn: true},
		{ID: "stu-04", StudentNo: "20260104", MachineName: "PC-04", Status: core.StatusLocked, CheckedIn: true},
	}
}

func TestDrawStudentExcludesOffline(t *testing.T) {
	rnd := rand.New(rand.NewSource(7))
	for i := 0; i < 20; i++ {
		cand, err := DrawStudent(pickStudents(), nil, PickScopeAll, 1, rnd)
		if err != nil {
			t.Fatalf("draw: %v", err)
		}
		if cand.Student.Status == core.StatusOffline || cand.Student.ID == "stu-03" {
			t.Fatalf("offline machine was drawn: %+v", cand.Student)
		}
		if cand.PoolSize != 3 {
			t.Fatalf("pool size = %d, want 3 (offline excluded)", cand.PoolSize)
		}
	}
}

func TestDrawStudentScopeCheckedIn(t *testing.T) {
	rnd := rand.New(rand.NewSource(11))
	seen := map[string]bool{}
	for i := 0; i < 10; i++ {
		cand, err := DrawStudent(pickStudents(), nil, PickScopeCheckedIn, 1, rnd)
		if err != nil {
			t.Fatalf("draw: %v", err)
		}
		if !cand.Student.CheckedIn {
			t.Fatalf("drew a student who did not check in: %+v", cand.Student)
		}
		seen[cand.Student.ID] = true
	}
	if seen["stu-02"] {
		t.Fatal("stu-02 never checked in and must not be drawn")
	}
}

func TestDrawStudentAvoidsRepeatsThenStartsNewCycle(t *testing.T) {
	students := pickStudents()[:2] // two online students
	rnd := rand.New(rand.NewSource(3))
	drawn := []string{}
	cycle := 1
	seen := map[string]bool{}
	for i := 0; i < 2; i++ {
		cand, err := DrawStudent(students, drawn, PickScopeOnline, cycle, rnd)
		if err != nil {
			t.Fatalf("draw %d: %v", i, err)
		}
		if cand.NewCycle {
			t.Fatalf("draw %d should not start a new cycle yet", i)
		}
		if seen[cand.Student.ID] {
			t.Fatalf("student %s drawn twice in one cycle", cand.Student.ID)
		}
		seen[cand.Student.ID] = true
		drawn = append(drawn, cand.Student.ID)
		cycle = cand.Cycle
		if want := 1 - i; cand.Remaining != want {
			t.Fatalf("draw %d remaining = %d, want %d", i, cand.Remaining, want)
		}
	}
	cand, err := DrawStudent(students, drawn, PickScopeOnline, cycle, rnd)
	if err != nil {
		t.Fatalf("draw after full cycle: %v", err)
	}
	if !cand.NewCycle || cand.Cycle != 2 {
		t.Fatalf("expected a new cycle 2, got %+v", cand)
	}
	if cand.Remaining != 1 {
		t.Fatalf("after new cycle remaining = %d, want 1", cand.Remaining)
	}
}

func TestDrawStudentStaleDrawnEntriesIgnored(t *testing.T) {
	students := pickStudents()
	// The drawn list can hold IDs that are no longer eligible (student left the
	// room, or the machine went offline). Those must not block the cycle.
	cand, err := DrawStudent(students, []string{"stu-01", "stu-04", "stu-gone"}, PickScopeAll, 1, rand.New(rand.NewSource(5)))
	if err != nil {
		t.Fatalf("draw: %v", err)
	}
	if cand.NewCycle {
		t.Fatalf("one eligible student was still left; no new cycle expected: %+v", cand)
	}
	if cand.Student.ID != "stu-02" {
		t.Fatalf("drew %s, want stu-02", cand.Student.ID)
	}
	if cand.Remaining != 0 {
		t.Fatalf("remaining = %d, want 0", cand.Remaining)
	}
}

func TestDrawStudentNoCandidates(t *testing.T) {
	empty := []core.StudentInfo{}
	if _, err := DrawStudent(empty, nil, PickScopeAll, 1, nil); !errors.Is(err, ErrNoPickCandidate) {
		t.Fatalf("err = %v, want ErrNoPickCandidate", err)
	}
	allOffline := []core.StudentInfo{{ID: "stu-01", Status: core.StatusOffline}}
	if _, err := DrawStudent(allOffline, nil, PickScopeAll, 1, nil); !errors.Is(err, ErrNoPickCandidate) {
		t.Fatalf("err = %v, want ErrNoPickCandidate", err)
	}
}
