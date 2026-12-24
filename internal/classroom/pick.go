package classroom

import (
	"errors"
	"math/rand"

	"nexlab/internal/core"
)

// PickScope limits which students a random pick may draw. 一线课堂里"随机抽人"
// 通常只在在线或已签到的学生里抽，否则会抽到没开机或没来的机位。
type PickScope string

const (
	PickScopeAll       PickScope = "all"
	PickScopeOnline    PickScope = "online"
	PickScopeCheckedIn PickScope = "checked_in"
)

// ErrNoPickCandidate is returned when nobody can be drawn (empty class, or
// nobody matches the scope).
var ErrNoPickCandidate = errors.New("classroom: no student available to draw")

// PickCandidate describes one draw result.
type PickCandidate struct {
	Student core.StudentInfo
	// PoolSize is how many students were eligible before removing the ones
	// already drawn in this cycle.
	PoolSize int
	// Remaining is how many eligible students are left in this cycle after the
	// draw. Zero means the next draw starts a new cycle.
	Remaining int
	// Cycle counts how many times the class has been fully drawn (1-based).
	Cycle int
	// NewCycle reports whether this draw started a new cycle because everyone
	// eligible had already been drawn.
	NewCycle bool
}

// PickEligible filters students by scope. Offline machines are never eligible:
// asking a machine that is not there to answer is the classic annoyance.
func PickEligible(students []core.StudentInfo, scope PickScope) []core.StudentInfo {
	out := make([]core.StudentInfo, 0, len(students))
	for _, st := range students {
		if st.ID == "" || st.Status == core.StatusOffline {
			continue
		}
		if scope == PickScopeCheckedIn && !st.CheckedIn {
			continue
		}
		out = append(out, st)
	}
	return out
}

// DrawStudent picks a random student that has not been drawn yet in the current
// cycle. When everyone eligible has been drawn it starts a new cycle instead of
// refusing, so a long lesson can keep drawing. drawn is the ID list from the
// previous draws of this cycle. A nil rnd means math/rand's default source.
func DrawStudent(students []core.StudentInfo, drawn []string, scope PickScope, cycle int, rnd *rand.Rand) (PickCandidate, error) {
	eligible := PickEligible(students, scope)
	if len(eligible) == 0 {
		return PickCandidate{}, ErrNoPickCandidate
	}
	if rnd == nil {
		rnd = rand.New(rand.NewSource(rand.Int63()))
	}
	if cycle < 1 {
		cycle = 1
	}
	seen := make(map[string]struct{}, len(drawn))
	for _, id := range drawn {
		seen[id] = struct{}{}
	}
	pool := make([]core.StudentInfo, 0, len(eligible))
	for _, st := range eligible {
		if _, done := seen[st.ID]; done {
			continue
		}
		pool = append(pool, st)
	}
	newCycle := false
	if len(pool) == 0 {
		// Everybody eligible was already drawn: start over.
		pool = eligible
		cycle++
		newCycle = true
	}
	idx := rnd.Intn(len(pool))
	return PickCandidate{
		Student:   pool[idx],
		PoolSize:  len(eligible),
		Remaining: len(pool) - 1,
		Cycle:     cycle,
		NewCycle:  newCycle,
	}, nil
}
