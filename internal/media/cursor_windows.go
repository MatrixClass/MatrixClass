//go:build windows

package media

import (
	"math"
	"unsafe"
)

var (
	procGetCursorInfo = user32.NewProc("GetCursorInfo")
	procGetIconInfo   = user32.NewProc("GetIconInfo")
	procGetObjectW    = gdi32.NewProc("GetObjectW")
	procGetDIBits     = gdi32.NewProc("GetDIBits")
)

const (
	cursorShowing = 0x1
	minCursorSize = 24 // keep a downscaled cursor findable in 320x180 monitor thumbnails
)

type cursorInfo struct {
	CbSize  uint32
	Flags   uint32
	HCursor uintptr
	PtX     int32
	PtY     int32
}

type iconInfo struct {
	FIcon    int32
	XHotspot uint32
	YHotspot uint32
	HbmMask  uintptr
	HbmColor uintptr
}

type bitmapObject struct {
	BmType       int32
	BmWidth      int32
	BmHeight     int32
	BmWidthBytes int32
	BmPlanes     uint16
	BmBitsPixel  uint16
	BmBits       uintptr
}

// overlayCursor composites the mouse cursor into a captured frame. Neither
// BitBlt nor DXGI Desktop Duplication includes the pointer, so shared screens
// and monitored screens would otherwise show no cursor at all. dst is RGBA
// (dstW x dstH); the capture covered the desktop area starting at originX/Y
// and was srcW x srcH before scaling.
func overlayCursor(dst []byte, dstW, dstH, srcW, srcH, originX, originY int) {
	if dstW <= 0 || dstH <= 0 || srcW <= 0 || srcH <= 0 || len(dst) < dstW*dstH*4 {
		return
	}
	if user32.Load() != nil || gdi32.Load() != nil {
		return
	}
	ci := cursorInfo{CbSize: uint32(unsafe.Sizeof(cursorInfo{}))}
	if r, _, _ := procGetCursorInfo.Call(uintptr(unsafe.Pointer(&ci))); r == 0 || ci.Flags&cursorShowing == 0 || ci.HCursor == 0 {
		return
	}
	var ii iconInfo
	if r, _, _ := procGetIconInfo.Call(ci.HCursor, uintptr(unsafe.Pointer(&ii))); r == 0 {
		return
	}
	defer func() {
		if ii.HbmMask != 0 {
			procDeleteObject.Call(ii.HbmMask)
		}
		if ii.HbmColor != 0 {
			procDeleteObject.Call(ii.HbmColor)
		}
	}()
	// shortcut: monochrome (mask-only) cursors are skipped; upgrade to mask
	// compositing if a classroom uses a 1-bit cursor scheme.
	if ii.HbmColor == 0 {
		return
	}
	var bm bitmapObject
	if r, _, _ := procGetObjectW.Call(ii.HbmColor, unsafe.Sizeof(bm), uintptr(unsafe.Pointer(&bm))); r == 0 || bm.BmWidth <= 0 || bm.BmHeight <= 0 {
		return
	}
	cw, ch := int(bm.BmWidth), int(bm.BmHeight)
	if cw*ch > 4096*4096 {
		return
	}
	pixels := make([]byte, cw*ch*4)
	bmi := bitmapInfo{}
	bmi.BmiHeader.BiSize = uint32(unsafe.Sizeof(bmi.BmiHeader))
	bmi.BmiHeader.BiWidth = int32(cw)
	bmi.BmiHeader.BiHeight = -int32(ch) // top-down
	bmi.BmiHeader.BiPlanes = 1
	bmi.BmiHeader.BiBitCount = 32
	hdc, _, _ := procGetDC.Call(0)
	if hdc == 0 {
		return
	}
	defer procReleaseDC.Call(0, hdc)
	if lines, _, _ := procGetDIBits.Call(hdc, ii.HbmColor, 0, uintptr(ch), uintptr(unsafe.Pointer(&pixels[0])), uintptr(unsafe.Pointer(&bmi)), dibRGBColors); lines == 0 {
		return
	}
	hasAlpha := false
	for i := 3; i < len(pixels); i += 4 {
		if pixels[i] != 0 {
			hasAlpha = true
			break
		}
	}
	if !hasAlpha {
		return
	}

	sx := float64(dstW) / float64(srcW)
	sy := float64(dstH) / float64(srcH)
	w := int(math.Round(float64(cw) * sx))
	h := int(math.Round(float64(ch) * sy))
	if w < minCursorSize && h > 0 {
		w = minCursorSize
	}
	if h < minCursorSize && w > 0 {
		h = minCursorSize
	}
	hotX := int(math.Round(float64(int(ci.PtX)-int(ii.XHotspot)-originX) * sx))
	hotY := int(math.Round(float64(int(ci.PtY)-int(ii.YHotspot)-originY) * sy))
	for dy := 0; dy < h; dy++ {
		py := hotY + dy
		if py < 0 || py >= dstH {
			continue
		}
		iy := dy * ch / h
		for dx := 0; dx < w; dx++ {
			px := hotX + dx
			if px < 0 || px >= dstW {
				continue
			}
			si := (iy*cw + dx*cw/w) * 4
			a := int(pixels[si+3])
			if a == 0 {
				continue
			}
			o := (py*dstW + px) * 4
			// icon DIB is BGRA, frame is RGBA
			dst[o+0] = blendChannel(pixels[si+2], dst[o+0], a)
			dst[o+1] = blendChannel(pixels[si+1], dst[o+1], a)
			dst[o+2] = blendChannel(pixels[si+0], dst[o+2], a)
		}
	}
}

func blendChannel(src, dst byte, a int) byte {
	return byte((int(src)*a + int(dst)*(255-a) + 127) / 255)
}
