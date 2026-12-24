package protocol

// Multi-screen broadcasts multiplex several encoded video streams over the
// single broadcast channel (multicast or the per-session fallback). Frames of a
// multi-screen broadcast carry a 4-byte header that names the source display:
//
//	[0]=magicHi [1]=magicLo [2]=screenIndex [3]=flagHi
//
// Single-screen broadcasts keep the legacy payload unchanged (raw encoded
// bytes), so old student builds keep working until a teacher explicitly
// selects more than one display. The magic bytes are chosen so they can never
// be confused with a legacy payload: H.264 Annex B starts with 0x00, and the
// zstd frame magic is 0x28 0xB5 0x2F 0xFD.
const (
	screenFrameMagicHi    byte = 0xAC
	screenFrameMagicLo    byte = 0x11
	screenFrameFlagHi     byte = 0x5C
	screenFrameHeaderSize      = 4
	screenFrameMaxIndex        = 15
)

// EncodeScreenFrame prefixes an encoded frame with its source display index.
// Indexes outside [0,15] are clamped to 0 (the primary display).
func EncodeScreenFrame(index int, data []byte) []byte {
	if index < 0 || index > screenFrameMaxIndex {
		index = 0
	}
	out := make([]byte, screenFrameHeaderSize+len(data))
	out[0] = screenFrameMagicHi
	out[1] = screenFrameMagicLo
	out[2] = byte(index)
	out[3] = screenFrameFlagHi
	copy(out[screenFrameHeaderSize:], data)
	return out
}

// DecodeScreenFrame splits an incoming broadcast payload into its source
// display index and the encoded frame bytes. Payloads without the header are
// treated as legacy single-screen frames (index 0), so this is safe to run on
// every received frame.
func DecodeScreenFrame(data []byte) (index int, frame []byte) {
	if len(data) >= screenFrameHeaderSize &&
		data[0] == screenFrameMagicHi &&
		data[1] == screenFrameMagicLo &&
		data[3] == screenFrameFlagHi {
		return int(data[2]), data[screenFrameHeaderSize:]
	}
	return 0, data
}

// HasScreenFrameHeader reports whether data carries the multi-screen header.
func HasScreenFrameHeader(data []byte) bool {
	_, ok := screenFrameHeader(data)
	return ok
}

func screenFrameHeader(data []byte) (int, bool) {
	if len(data) < screenFrameHeaderSize {
		return 0, false
	}
	if data[0] != screenFrameMagicHi || data[1] != screenFrameMagicLo || data[3] != screenFrameFlagHi {
		return 0, false
	}
	return int(data[2]), true
}
