package media

import (
	"reflect"
	"testing"

	"nexlab/internal/core"
)

func TestListScreensAlwaysHasPrimaryFirst(t *testing.T) {
	screens, err := ListScreens()
	if err != nil {
		t.Fatalf("ListScreens: %v", err)
	}
	if len(screens) == 0 {
		t.Fatal("ListScreens returned no screen")
	}
	if !screens[0].Primary {
		t.Fatalf("first screen must be primary, got %+v", screens[0])
	}
	for i, s := range screens {
		if s.Index != i {
			t.Fatalf("screen %d has index %d, want %d", i, s.Index, i)
		}
	}
}

func TestResolveScreensFallsBackToPrimary(t *testing.T) {
	available := []core.ScreenInfo{
		{Index: 0, Primary: true},
		{Index: 1},
	}
	cases := []struct {
		name      string
		requested []int
		want      []int
	}{
		{"empty request means primary", nil, []int{0}},
		{"unknown index dropped", []int{7}, []int{0}},
		{"explicit selection kept", []int{1}, []int{1}},
		{"order preserved and deduped", []int{1, 0, 1}, []int{1, 0}},
	}
	for _, tc := range cases {
		if got := ResolveScreens(tc.requested, available); !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("%s: ResolveScreens(%v) = %v, want %v", tc.name, tc.requested, got, tc.want)
		}
	}
}

func TestPrimaryScreenIndex(t *testing.T) {
	if got := PrimaryScreenIndex([]core.ScreenInfo{{Index: 0}, {Index: 1}, {Index: 2, Primary: true}}); got != 2 {
		t.Fatalf("PrimaryScreenIndex = %d, want 2", got)
	}
	if got := PrimaryScreenIndex(nil); got != 0 {
		t.Fatalf("PrimaryScreenIndex(nil) = %d, want 0", got)
	}
}
