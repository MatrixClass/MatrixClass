//go:build windows

package media

import (
	"testing"
	"unsafe"
)

func TestCursorStructABI(t *testing.T) {
	if unsafe.Sizeof(cursorInfo{}) != 24 {
		t.Fatalf("cursorInfo size = %d, want 24", unsafe.Sizeof(cursorInfo{}))
	}
	if unsafe.Sizeof(iconInfo{}) != 32 || unsafe.Offsetof(iconInfo{}.HbmColor) != 24 {
		t.Fatalf("iconInfo layout = size %d, HbmColor offset %d", unsafe.Sizeof(iconInfo{}), unsafe.Offsetof(iconInfo{}.HbmColor))
	}
	if unsafe.Sizeof(bitmapObject{}) != 32 || unsafe.Offsetof(bitmapObject{}.BmBitsPixel) != 18 {
		t.Fatalf("bitmapObject layout = size %d, BmBitsPixel offset %d", unsafe.Sizeof(bitmapObject{}), unsafe.Offsetof(bitmapObject{}.BmBitsPixel))
	}
}

func TestOverlayCursorIgnoresInvalidFrame(t *testing.T) {
	overlayCursor(nil, 0, 0, 0, 0, 0, 0)
	overlayCursor(make([]byte, 16), 4, 4, 4, 4, 0, 0) // shorter than 4*4*4? no: exactly 64 needed
	overlayCursor(make([]byte, 64), 4, 4, 4, 4, 0, 0)
}

func TestBlendChannel(t *testing.T) {
	if got := blendChannel(255, 0, 255); got != 255 {
		t.Fatalf("opaque blend = %d", got)
	}
	if got := blendChannel(255, 0, 128); got != 128 {
		t.Fatalf("half blend = %d", got)
	}
}
