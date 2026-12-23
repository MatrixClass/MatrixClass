//go:build !windows

package student

import "github.com/egoist/mygo"

func roundBarRegion(*mygo.Window, int, int, float64) {}

func clearBarRegion(*mygo.Window) {}
