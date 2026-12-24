//go:build !windows

package media

import "nexlab/internal/core"

// listScreens reports a single display: the macOS and Linux capture backends
// read the whole desktop surface as one stream, so there is nothing to pick.
// Width and Height stay zero because the size is only known after a capture.
func listScreens() ([]core.ScreenInfo, error) {
	return []core.ScreenInfo{{Index: 0, Name: "主屏", Primary: true}}, nil
}
