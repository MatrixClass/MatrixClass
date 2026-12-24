package protocol

import (
	"bytes"
	"testing"
)

func TestScreenFrameRoundTrip(t *testing.T) {
	payload := []byte{0x28, 0xB5, 0x2F, 0xFD, 0x01, 0x02}
	for _, index := range []int{0, 1, 2, screenFrameMaxIndex} {
		encoded := EncodeScreenFrame(index, payload)
		if !HasScreenFrameHeader(encoded) {
			t.Fatalf("index %d: header missing", index)
		}
		gotIndex, gotFrame := DecodeScreenFrame(encoded)
		if gotIndex != index {
			t.Fatalf("index %d decoded as %d", index, gotIndex)
		}
		if !bytes.Equal(gotFrame, payload) {
			t.Fatalf("index %d: frame payload changed", index)
		}
	}
}

func TestEncodeScreenFrameClampsOutOfRangeIndex(t *testing.T) {
	for _, index := range []int{-3, screenFrameMaxIndex + 1} {
		gotIndex, _ := DecodeScreenFrame(EncodeScreenFrame(index, []byte{1, 2, 3}))
		if gotIndex != 0 {
			t.Fatalf("index %d clamped to %d, want 0", index, gotIndex)
		}
	}
}

func TestDecodeScreenFrameKeepsLegacyPayload(t *testing.T) {
	// A legacy single-screen payload must pass through untouched, otherwise
	// old and new peers could not interoperate during a rolling upgrade.
	legacy := []byte{0x28, 0xB5, 0x2F, 0xFD, 0x10, 0x20}
	index, frame := DecodeScreenFrame(legacy)
	if index != 0 {
		t.Fatalf("legacy payload decoded as screen %d", index)
	}
	if !bytes.Equal(frame, legacy) {
		t.Fatal("legacy payload was modified")
	}
	if HasScreenFrameHeader(legacy) {
		t.Fatal("legacy payload detected as a multi-screen frame")
	}
	// Annex-B H.264 starts with a zero byte and must not be mistaken either.
	h264 := []byte{0x00, 0x00, 0x00, 0x01, 0x67}
	if HasScreenFrameHeader(h264) {
		t.Fatal("h264 payload detected as a multi-screen frame")
	}
	if idx, f := DecodeScreenFrame(h264); idx != 0 || !bytes.Equal(f, h264) {
		t.Fatal("h264 payload was modified")
	}
}

func TestDecodeScreenFrameRejectsShortBuffers(t *testing.T) {
	for _, short := range [][]byte{nil, {0xAC}, {0xAC, 0x11}, {0xAC, 0x11, 0x02}} {
		index, frame := DecodeScreenFrame(short)
		if index != 0 {
			t.Fatalf("short payload decoded as screen %d", index)
		}
		if len(frame) != len(short) {
			t.Fatal("short payload was resized")
		}
	}
	// Truncated header (3 bytes of a 4-byte header) must be treated as legacy.
	if HasScreenFrameHeader([]byte{0xAC, 0x11, 0x03}) {
		t.Fatal("truncated header accepted")
	}
}
