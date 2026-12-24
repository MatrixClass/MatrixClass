package media

import (
	"errors"

	"nexlab/internal/core"
)

// ErrScreenUnavailable reports that a requested display index does not exist.
var ErrScreenUnavailable = errors.New("media: requested screen is unavailable")

// ListScreens reports the displays that can be broadcast, primary first.
// Indexes are stable for the lifetime of a capture session; they are the same
// indexes accepted by CaptureOptions.Screen and BroadcastConfig.Screens.
func ListScreens() ([]core.ScreenInfo, error) {
	return listScreens()
}

// PrimaryScreenIndex returns the index of the primary display, or 0.
func PrimaryScreenIndex(screens []core.ScreenInfo) int {
	for _, s := range screens {
		if s.Primary {
			return s.Index
		}
	}
	return 0
}

// ResolveScreens turns a teacher screen selection into display indexes that
// exist right now. An empty selection means the primary display only, and
// unknown indexes are dropped, so a broadcast never fails because a monitor
// was unplugged between opening the picker and pressing start.
func ResolveScreens(requested []int, available []core.ScreenInfo) []int {
	valid := make(map[int]bool, len(available))
	for _, s := range available {
		valid[s.Index] = true
	}
	var out []int
	seen := make(map[int]bool, len(requested))
	for _, idx := range requested {
		if !valid[idx] || seen[idx] {
			continue
		}
		seen[idx] = true
		out = append(out, idx)
	}
	if len(out) == 0 {
		return []int{PrimaryScreenIndex(available)}
	}
	return out
}
