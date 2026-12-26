package winfit

import "testing"

func TestFitClampsSizeAndMinimumToWorkArea(t *testing.T) {
	cases := []struct {
		name               string
		w, h, minW, minH   int
		areaW, areaH       int
		wantW, wantH       int
		wantMinW, wantMinH int
	}{
		{"800x600 screen", 1280, 800, 960, 600, 800, 600, 800, 600, 800, 600},
		{"1024x728 work area keeps 960 min", 1280, 800, 960, 600, 1024, 728, 1024, 728, 960, 600},
		{"1366x768 at 150% (911x472 logical)", 1280, 800, 960, 600, 911, 472, 911, 472, 911, 472},
		{"already fits", 460, 400, 420, 360, 1920, 1040, 460, 400, 420, 360},
		{"unknown work area leaves it alone", 1280, 800, 960, 600, 0, 0, 1280, 800, 960, 600},
	}
	for _, tc := range cases {
		w, h, minW, minH := fit(tc.w, tc.h, tc.minW, tc.minH, tc.areaW, tc.areaH)
		if w != tc.wantW || h != tc.wantH || minW != tc.wantMinW || minH != tc.wantMinH {
			t.Fatalf("%s: got %dx%d min %dx%d, want %dx%d min %dx%d", tc.name, w, h, minW, minH, tc.wantW, tc.wantH, tc.wantMinW, tc.wantMinH)
		}
	}
}
