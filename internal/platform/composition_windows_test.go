//go:build windows

package platform

import "testing"

func TestBasicThemeRefcountsCaptures(t *testing.T) {
	var sets []bool
	b := &basicTheme{set: func(off bool) { sets = append(sets, off) }}

	r1 := b.acquire()
	r2 := b.acquire()
	if len(sets) != 1 || !sets[0] {
		t.Fatalf("two captures must switch Basic once, got %v", sets)
	}
	r1()
	r1() // a second release must not restore Aero while capture 2 runs
	if len(sets) != 1 {
		t.Fatalf("first release restored too early: %v", sets)
	}
	r2()
	if len(sets) != 2 || sets[1] {
		t.Fatalf("last release must restore Aero, got %v", sets)
	}
}
