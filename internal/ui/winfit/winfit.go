// Package winfit shrinks window requests to the primary display's work area.
//
// Small screens (800x600, 1024x768) and DPI-scaled laptops (1366x768 at 150%
// is 911x512 logical) would otherwise get a window larger than the screen,
// centered partly off it, and a minimum size that keeps it larger than the
// screen when resized.
package winfit

import "github.com/egoist/mygo"

// Apply clamps Width/Height and MinWidth/MinHeight of opts to the primary
// display's work area.
func Apply(opts mygo.WindowOptions) mygo.WindowOptions {
	wa := mygo.Screen.PrimaryDisplay().WorkArea
	opts.Width, opts.Height, opts.MinWidth, opts.MinHeight = fit(opts.Width, opts.Height, opts.MinWidth, opts.MinHeight, wa.Width, wa.Height)
	return opts
}

func fit(w, h, minW, minH, areaW, areaH int) (int, int, int, int) {
	if areaW > 0 {
		w = min(w, areaW)
		minW = min(minW, w)
	}
	if areaH > 0 {
		h = min(h, areaH)
		minH = min(minH, h)
	}
	return w, h, minW, minH
}
