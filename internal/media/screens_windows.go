//go:build windows

package media

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"unsafe"

	"github.com/ebitengine/purego"
	"golang.org/x/sys/windows"

	"nexlab/internal/core"
)

// Windows monitor enumeration. The teacher UI needs the list of displays to
// pick what to broadcast, and the capture path needs each monitor's virtual
// desktop rectangle to crop the requested display out of the desktop surface.

var (
	procEnumDisplayMonitors = user32.NewProc("EnumDisplayMonitors")
	procGetMonitorInfoW     = user32.NewProc("GetMonitorInfoW")
)

const monitorInfoPrimaryFlag = 0x1

type winRect struct {
	Left   int32
	Top    int32
	Right  int32
	Bottom int32
}

type winMonitorInfoEx struct {
	CbSize    uint32
	RcMonitor winRect
	RcWork    winRect
	DwFlags   uint32
	SzDevice  [32]uint16
}

// winMonitor is one enumerated display in virtual-desktop coordinates.
type winMonitor struct {
	Name    string
	X       int
	Y       int
	Width   int
	Height  int
	Primary bool
}

// enumerateWinMonitors lists the displays with the primary one first, so the
// index handed to CaptureScreenIndex has the same meaning as ScreenInfo.Index.
func enumerateWinMonitors() ([]winMonitor, error) {
	if err := user32.Load(); err != nil {
		return nil, err
	}
	var out []winMonitor
	var enumErr error
	cb := purego.NewCallback(func(hMonitor, _ uintptr, _ uintptr, _ uintptr) uintptr {
		var mi winMonitorInfoEx
		mi.CbSize = uint32(unsafe.Sizeof(mi))
		ok, _, err := procGetMonitorInfoW.Call(hMonitor, uintptr(unsafe.Pointer(&mi)))
		if ok == 0 {
			if enumErr == nil {
				enumErr = fmt.Errorf("media: GetMonitorInfo failed: %v", err)
			}
			return 1 // keep enumerating
		}
		name := strings.TrimSpace(windows.UTF16ToString(mi.SzDevice[:]))
		out = append(out, winMonitor{
			Name:    name,
			X:       int(mi.RcMonitor.Left),
			Y:       int(mi.RcMonitor.Top),
			Width:   int(mi.RcMonitor.Right - mi.RcMonitor.Left),
			Height:  int(mi.RcMonitor.Bottom - mi.RcMonitor.Top),
			Primary: mi.DwFlags&monitorInfoPrimaryFlag != 0,
		})
		return 1
	})
	ok, _, err := procEnumDisplayMonitors.Call(0, 0, cb, 0)
	if ok == 0 {
		if enumErr != nil {
			return nil, enumErr
		}
		return nil, fmt.Errorf("media: EnumDisplayMonitors failed: %v", err)
	}
	valid := out[:0]
	for _, m := range out {
		if m.Width > 0 && m.Height > 0 {
			valid = append(valid, m)
		}
	}
	out = valid
	if len(out) == 0 {
		return nil, errors.New("media: no display found")
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Primary != out[j].Primary {
			return out[i].Primary
		}
		if out[i].X != out[j].X {
			return out[i].X < out[j].X
		}
		return out[i].Y < out[j].Y
	})
	return out, nil
}

// listScreens reports the displays available for broadcast, primary first.
func listScreens() ([]core.ScreenInfo, error) {
	monitors, err := enumerateWinMonitors()
	if err != nil {
		return nil, err
	}
	out := make([]core.ScreenInfo, 0, len(monitors))
	for i, m := range monitors {
		out = append(out, core.ScreenInfo{
			Index:   i,
			Name:    m.Name,
			X:       m.X,
			Y:       m.Y,
			Width:   m.Width,
			Height:  m.Height,
			Primary: m.Primary,
		})
	}
	return out, nil
}

// monitorRectForIndex returns the virtual-desktop rectangle of one display.
func monitorRectForIndex(index int) (winMonitor, error) {
	monitors, err := enumerateWinMonitors()
	if err != nil {
		return winMonitor{}, err
	}
	if index < 0 || index >= len(monitors) {
		return winMonitor{}, fmt.Errorf("%w: screen %d", ErrScreenUnavailable, index)
	}
	return monitors[index], nil
}
