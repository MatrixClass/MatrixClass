package media

import (
	"errors"
	"sync"

	"nexlab/internal/core"
)

var _ core.MediaEngine = (*Manager)(nil)

type ManagerOptions struct {
	Capture       CaptureOptions
	PreferH264MFT bool
}

// Manager implements core.MediaEngine, combining screen capture,
// video/audio encoding & decoding, WASAPI audio capture/playback, and .nxlr recording.
type Manager struct {
	capturer      *ScreenCapturer
	videoCodec    *HybridVideoCodec
	audioCodec    *AudioCodec
	audio         *AudioEngine
	preferH264MFT bool

	recMu    sync.Mutex
	recorder *LessonRecorder

	// Multi-screen broadcast state: one capturer and one codec per additional
	// display, so each display is an independent stream with its own encoder
	// state (a single H.264 MFT would interleave the displays otherwise).
	screenMu        sync.Mutex
	screenCapturers map[int]*ScreenCapturer
	screenCodecs    map[int]*HybridVideoCodec
}

func NewManager(opts ManagerOptions) (*Manager, error) {
	vc, err := NewHybridVideoCodec(opts.PreferH264MFT)
	if err != nil {
		return nil, err
	}
	ac, err := NewAudioCodec()
	if err != nil {
		_ = vc.Close()
		return nil, err
	}
	return &Manager{
		capturer:      NewScreenCapturer(opts.Capture),
		videoCodec:    vc,
		audioCodec:    ac,
		audio:         NewAudioEngine(),
		preferH264MFT: opts.PreferH264MFT,
	}, nil
}

func (m *Manager) CaptureScreen() (*core.VideoFrame, error) {
	return m.capturer.CaptureScreen()
}

func (m *Manager) CaptureScreenMax(maxW, maxH int) (*core.VideoFrame, error) {
	return m.capturer.CaptureScreenScaled(maxW, maxH, m.preferH264MFT)
}

// CaptureScreenIndexMax captures one display of a multi-screen broadcast.
// Screen 0 (or a negative index) is the primary display and shares the default
// capturer, so single-screen behaviour is unchanged.
func (m *Manager) CaptureScreenIndexMax(screen, maxW, maxH int) (*core.VideoFrame, error) {
	if screen <= 0 {
		frame, err := m.capturer.CaptureScreenScaled(maxW, maxH, m.preferH264MFT)
		if frame != nil {
			frame.ScreenIndex = 0
		}
		return frame, err
	}
	capturer, err := m.screenCapturer(screen)
	if err != nil {
		return nil, err
	}
	frame, err := capturer.CaptureScreenScaled(maxW, maxH, m.preferH264MFT)
	if frame != nil {
		frame.ScreenIndex = screen
	}
	return frame, err
}

func (m *Manager) screenCapturer(screen int) (*ScreenCapturer, error) {
	m.screenMu.Lock()
	defer m.screenMu.Unlock()
	if c := m.screenCapturers[screen]; c != nil {
		return c, nil
	}
	screens, err := listScreens()
	if err != nil {
		return nil, err
	}
	found := false
	for _, s := range screens {
		if s.Index == screen {
			found = true
			break
		}
	}
	if !found {
		return nil, ErrScreenUnavailable
	}
	c := NewScreenCapturer(CaptureOptions{Screen: screen})
	if m.screenCapturers == nil {
		m.screenCapturers = make(map[int]*ScreenCapturer)
	}
	m.screenCapturers[screen] = c
	return c, nil
}

// ScreenFrameChanged reports whether the given display produced a new frame.
func (m *Manager) ScreenFrameChanged(screen int) bool {
	if screen <= 0 {
		return m.capturer.LastFrameChanged()
	}
	m.screenMu.Lock()
	c := m.screenCapturers[screen]
	m.screenMu.Unlock()
	if c == nil {
		return true
	}
	return c.LastFrameChanged()
}

// EncodeScreenFrame encodes one display's frame with that display's own codec.
func (m *Manager) EncodeScreenFrame(frame *core.VideoFrame, quality int) ([]byte, error) {
	if frame == nil {
		return nil, ErrInvalidDimension
	}
	if frame.ScreenIndex <= 0 {
		return m.EncodeFrame(frame, quality)
	}
	codec, err := m.screenCodec(frame.ScreenIndex)
	if err != nil {
		return nil, err
	}
	encoded, err := codec.Encode(frame, quality)
	if err != nil {
		return nil, err
	}
	m.recMu.Lock()
	rec := m.recorder
	m.recMu.Unlock()
	if rec != nil {
		_ = rec.WriteVideo(frame.Seq, frame.Timestamp, frame.KeyFrame, encoded)
	}
	return encoded, nil
}

func (m *Manager) screenCodec(screen int) (*HybridVideoCodec, error) {
	m.screenMu.Lock()
	defer m.screenMu.Unlock()
	if c := m.screenCodecs[screen]; c != nil {
		return c, nil
	}
	c, err := NewHybridVideoCodec(m.preferH264MFT)
	if err != nil {
		return nil, err
	}
	if m.screenCodecs == nil {
		m.screenCodecs = make(map[int]*HybridVideoCodec)
	}
	m.screenCodecs[screen] = c
	return c, nil
}

// ReleaseScreens closes capturers and codecs for displays that are no longer
// broadcast, so unplugging a monitor doesn't leak capture resources.
func (m *Manager) ReleaseScreens(keep []int) {
	keepSet := make(map[int]bool, len(keep))
	for _, idx := range keep {
		keepSet[idx] = true
	}
	m.screenMu.Lock()
	var released []func() error
	for idx, c := range m.screenCapturers {
		if keepSet[idx] {
			continue
		}
		released = append(released, c.Close)
		delete(m.screenCapturers, idx)
	}
	for idx, c := range m.screenCodecs {
		if keepSet[idx] {
			continue
		}
		released = append(released, c.Close)
		delete(m.screenCodecs, idx)
	}
	m.screenMu.Unlock()
	for _, closeFn := range released {
		_ = closeFn()
	}
}

func (m *Manager) CaptureBackend() CaptureBackend {
	return m.capturer.Backend()
}

func (m *Manager) LastFrameChanged() bool {
	return m.capturer.LastFrameChanged()
}

func (m *Manager) MFTAvailable() bool {
	return m.videoCodec.MFTAvailable()
}

func (m *Manager) EncodeFrame(frame *core.VideoFrame, quality int) ([]byte, error) {
	encoded, err := m.videoCodec.Encode(frame, quality)
	if err != nil {
		return nil, err
	}
	m.recMu.Lock()
	rec := m.recorder
	m.recMu.Unlock()
	if rec != nil && frame != nil {
		_ = rec.WriteVideo(frame.Seq, frame.Timestamp, frame.KeyFrame, encoded)
	}
	return encoded, nil
}

func (m *Manager) DecodeFrame(data []byte) (*core.VideoFrame, error) {
	return m.videoCodec.Decode(data)
}

func (m *Manager) EncodeAudioFrame(frame *core.AudioFrame) ([]byte, error) {
	encoded, err := m.audioCodec.Encode(frame)
	if err != nil {
		return nil, err
	}
	m.recMu.Lock()
	rec := m.recorder
	m.recMu.Unlock()
	if rec != nil && frame != nil {
		_ = rec.WriteAudio(frame.Seq, frame.Timestamp, encoded)
	}
	return encoded, nil
}

func (m *Manager) DecodeAudioFrame(data []byte) (*core.AudioFrame, error) {
	return m.audioCodec.Decode(data)
}

func (m *Manager) StartAudioCapture(loopback bool, onFrame func(*core.AudioFrame)) error {
	return m.audio.StartCapture(loopback, onFrame)
}

func (m *Manager) StopAudioCapture() error {
	return m.audio.StopCapture()
}

func (m *Manager) PlayAudioFrame(frame *core.AudioFrame) error {
	return m.audio.PlayFrame(frame)
}

func (m *Manager) SetVolume(vol float32) {
	m.audio.SetVolume(vol)
}

func (m *Manager) Volume() float32 {
	return m.audio.Volume()
}

func (m *Manager) StartRecording(path string, width, height int) error {
	rec, err := NewLessonRecorder(path, width, height)
	if err != nil {
		return err
	}
	m.recMu.Lock()
	prev := m.recorder
	m.recorder = rec
	m.recMu.Unlock()
	if prev != nil {
		_ = prev.Close()
	}
	return nil
}

func (m *Manager) StopRecording() error {
	m.recMu.Lock()
	rec := m.recorder
	m.recorder = nil
	m.recMu.Unlock()
	if rec == nil {
		return nil
	}
	return rec.Close()
}

func (m *Manager) RecordingStats() (RecorderStats, bool) {
	m.recMu.Lock()
	rec := m.recorder
	m.recMu.Unlock()
	if rec == nil {
		return RecorderStats{}, false
	}
	return rec.Stats(), true
}

func (m *Manager) Close() error {
	m.screenMu.Lock()
	screenCapturers := m.screenCapturers
	screenCodecs := m.screenCodecs
	m.screenCapturers = nil
	m.screenCodecs = nil
	m.screenMu.Unlock()
	var extra []error
	for _, c := range screenCapturers {
		extra = append(extra, c.Close())
	}
	for _, c := range screenCodecs {
		extra = append(extra, c.Close())
	}
	return errors.Join(append([]error{
		m.StopRecording(),
		m.audio.Close(),
		m.capturer.Close(),
		m.videoCodec.Close(),
		m.audioCodec.Close(),
	}, extra...)...)
}
