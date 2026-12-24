//go:build windows && (amd64 || arm64)

package video

// Windows 7 has Media Foundation 1.1: no IMFMediaEngine and no
// MFCreateDXGIDeviceManager, but the Source Reader (mfreadwrite.dll) and
// the system's H.264 decoder (msmpeg2vdec.dll) still decode into memory.
// This fallback engine plays a video with them: NV12 frames copied out of
// the samples into a ring, as the GStreamer engine does on Linux, paced by
// the wall clock. It has no sound.

import (
	"errors"
	"fmt"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/egoist/mygo/internal/gpu/d3d11/device"
	"github.com/egoist/mygo/internal/media"
	"github.com/egoist/mygo/internal/scene"
)

var (
	procMFCreateSourceReaderFromURL = syscall.NewLazyDLL(device.SystemDir() + `\mfreadwrite.dll`).NewProc("MFCreateSourceReaderFromURL")
	procMFCreateMediaTypeMF7        = syscall.NewLazyDLL(device.SystemDir() + `\mfplat.dll`).NewProc("MFCreateMediaType")
	procCoUninitializeMF7           = syscall.NewLazyDLL(`ole32.dll`).NewProc("CoUninitialize")

	mf7Once sync.Once
	mf7Err  error
)

var (
	mf7MTMajorType     = guid{0x48eba18e, 0xf8c9, 0x4687, [8]byte{0xbf, 0x11, 0x0a, 0x74, 0xc9, 0xf9, 0x6a, 0x8f}}
	mf7MTSubtype       = guid{0xf7e34c9a, 0x42e8, 0x4714, [8]byte{0xb7, 0x4b, 0xcb, 0x29, 0xd7, 0x2c, 0x35, 0xe5}}
	mf7MTFrameSize     = guid{0x1652c33d, 0xd6b2, 0x4012, [8]byte{0xb8, 0x34, 0x72, 0x03, 0x08, 0x49, 0xa3, 0x7d}}
	mf7MediaTypeVideo  = guid{0x73646976, 0x0000, 0x0010, [8]byte{0x80, 0x00, 0x00, 0xaa, 0x00, 0x38, 0x9b, 0x71}}
	mf7VideoFormatNV12 = guid{0x3231564e, 0x0000, 0x0010, [8]byte{0x80, 0x00, 0x00, 0xaa, 0x00, 0x38, 0x9b, 0x71}}
	mf7MediaSourceGUID = guid{0xffffffff, 0xffff, 0xffff, [8]byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff}}
	iidIMF2DBuffer     = guid{0x7dc9d5f9, 0x9ed9, 0x44ec, [8]byte{0x9b, 0xbf, 0x06, 0x00, 0xbb, 0x58, 0x9f, 0xbb}}
)

// The methods of the interfaces, by their places in the vtables.
const (
	mf7FirstVideoStream = 0xfffffffc

	mf7AttrGetUINT64 = 8
	mf7AttrSetGUID   = 24

	mf7ReaderGetCurrentMediaType = 6
	mf7ReaderSetCurrentMediaType = 7
	mf7ReaderSetCurrentPosition  = 8
	mf7ReaderReadSample          = 9

	mf7BufferLock   = 3
	mf7BufferUnlock = 4

	mf7Buffer2Lock2D   = 4
	mf7Buffer2Unlock2D = 5

	mf7SampleContiguous = 41

	mf7FlagError       = 0x1
	mf7FlagEndOfStream = 0x2
	mf7FlagTypeChanged = 0x20

	mf7PropVariantI8 = 20
)

func loadMF7() error {
	mf7Once.Do(func() {
		for _, p := range []*syscall.LazyProc{procMFCreateSourceReaderFromURL, procMFCreateMediaTypeMF7} {
			if err := p.Find(); err != nil {
				mf7Err = fmt.Errorf("%w: %v", ErrUnsupported, err)
				return
			}
		}
		const mfVersion, mfStartupFull = 0x00020070, 0
		if hr, _, _ := procMFStartup.Call(mfVersion, mfStartupFull); failed(hr) {
			mf7Err = fmt.Errorf("%w: MFStartup: %#x", ErrUnsupported, uint32(hr))
		}
	})
	return mf7Err
}

// mf7Frame is a frame of the ring: NV12 planes in Go memory.
type mf7Frame struct {
	surface scene.Surface
	w, h    int
}

// mf7Engine plays a video with the Source Reader, decoding into memory.
type mf7Engine struct {
	quit chan struct{}
	done chan struct{}

	mu      sync.Mutex
	ring    [3]mf7Frame
	shown   int
	latest  int
	changed bool
	w, h    int
	state   media.State
	err     error
	wake    func()
	// The playback's controls, written by the main thread.
	playing bool
	loop    bool
	seekTo  time.Duration
	seekSet bool
	pos     time.Duration
	closed  bool
}

func newMF7Engine(s source) (media.Engine, error) {
	if err := loadMF7(); err != nil {
		return nil, err
	}
	if s.data != nil {
		return nil, fmt.Errorf("%w: video in memory on Windows 7", ErrUnsupported)
	}
	e := &mf7Engine{shown: -1, latest: -1, quit: make(chan struct{}), done: make(chan struct{})}
	go e.run(s.url)
	return e, nil
}

func (e *mf7Engine) fail(err error) {
	e.mu.Lock()
	e.state, e.err = media.Failed, err
	e.mu.Unlock()
	if w := e.wake; w != nil {
		w()
	}
}

func (e *mf7Engine) run(url string) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(e.done)
	procCoInitializeEx.Call(0, 0) // COINIT_MULTITHREADED
	defer procCoUninitializeMF7.Call()

	reader, err := openMF7Reader(url)
	if err != nil {
		e.fail(err)
		return
	}
	defer call(reader, comRelease)
	if !e.querySize(reader) {
		e.fail(errors.New("video: the source reader reports no picture size"))
		return
	}

	var (
		pending   uintptr // a sample read but not shown yet
		ts        time.Duration
		clockAt   time.Time // wall time the playback clock started at
		base      time.Duration
		haveShown bool
	)
	releasePending := func() {
		if pending != 0 {
			call(pending, comRelease)
			pending = 0
		}
	}
	defer releasePending()
	for {
		e.mu.Lock()
		closed, seekSet, seekTo := e.closed, e.seekSet, e.seekTo
		e.seekSet = false
		playing, loop := e.playing, e.loop
		e.mu.Unlock()
		if closed {
			return
		}
		if seekSet {
			releasePending()
			// A stream of Windows 7's HTTP source cannot seek: carry on
			// from where the video was.
			if mf7Seek(reader, seekTo) {
				clockAt, base, haveShown = time.Time{}, 0, false
			}
			continue
		}
		if pending == 0 {
			if !playing && haveShown {
				time.Sleep(15 * time.Millisecond)
				continue
			}
			sample, stamp, flags, err := mf7Read(reader)
			if err != nil {
				e.fail(err)
				return
			}
			if flags&mf7FlagEndOfStream != 0 {
				if loop && mf7Seek(reader, 0) {
					clockAt, base, haveShown = time.Time{}, 0, false
					continue
				}
				e.mu.Lock()
				e.state = media.Ended
				e.mu.Unlock()
				if w := e.wake; w != nil {
					w()
				}
				<-e.quit
				return
			}
			if sample == 0 {
				continue
			}
			if flags&mf7FlagTypeChanged != 0 {
				e.querySize(reader)
			}
			pending, ts = sample, stamp
		}
		if playing {
			if clockAt.IsZero() {
				base = ts
				clockAt = time.Now()
			}
			if due := clockAt.Add(ts - base); time.Now().Before(due) {
				time.Sleep(min(time.Until(due), 15*time.Millisecond))
				continue
			}
		}
		if err := e.show(pending, ts); err != nil {
			releasePending()
			e.fail(err)
			return
		}
		releasePending()
		haveShown = true
	}
}

// openMF7Reader makes a Source Reader of a URL and asks it for NV12.
func openMF7Reader(url string) (uintptr, error) {
	u := bstr(url)
	var reader uintptr
	hr, _, _ := procMFCreateSourceReaderFromURL.Call(u, 0, uintptr(unsafe.Pointer(&reader)))
	procSysFreeString.Call(u)
	if failed(hr) || reader == 0 {
		return 0, fmt.Errorf("video: cannot open %s: %#x", url, uint32(hr))
	}
	var mt uintptr
	if hr, _, _ := procMFCreateMediaTypeMF7.Call(uintptr(unsafe.Pointer(&mt))); failed(hr) || mt == 0 {
		call(reader, comRelease)
		return 0, fmt.Errorf("video: MFCreateMediaType: %#x", uint32(hr))
	}
	defer call(mt, comRelease)
	call(mt, mf7AttrSetGUID, uintptr(unsafe.Pointer(&mf7MTMajorType)), uintptr(unsafe.Pointer(&mf7MediaTypeVideo)))
	call(mt, mf7AttrSetGUID, uintptr(unsafe.Pointer(&mf7MTSubtype)), uintptr(unsafe.Pointer(&mf7VideoFormatNV12)))
	if hr := call(reader, mf7ReaderSetCurrentMediaType, mf7FirstVideoStream, 0, mt); failed(hr) {
		call(reader, comRelease)
		return 0, fmt.Errorf("video: the source reader takes no NV12 output: %#x", uint32(hr))
	}
	return reader, nil
}

// mf7Read reads one sample: its time and stream flags; sample is 0 for a
// stream tick or the end.
func mf7Read(reader uintptr) (sample uintptr, ts time.Duration, flags uint32, err error) {
	var actual uint32
	var sampleTime int64
	hr := call(reader, mf7ReaderReadSample, mf7FirstVideoStream, 0,
		uintptr(unsafe.Pointer(&actual)), uintptr(unsafe.Pointer(&flags)),
		uintptr(unsafe.Pointer(&sampleTime)), uintptr(unsafe.Pointer(&sample)))
	if failed(hr) {
		return 0, 0, flags, fmt.Errorf("video: ReadSample: %#x", uint32(hr))
	}
	if flags&mf7FlagError != 0 {
		if sample != 0 {
			call(sample, comRelease)
		}
		return 0, 0, flags, errors.New("video: the source reader failed to read a sample")
	}
	if sample == 0 || sampleTime < 0 {
		if sample != 0 {
			call(sample, comRelease)
		}
		return 0, 0, flags, nil
	}
	return sample, time.Duration(sampleTime) * 100, flags, nil
}

func mf7Seek(reader uintptr, to time.Duration) bool {
	pv := make([]byte, 24)
	*(*uint16)(unsafe.Pointer(&pv[0])) = mf7PropVariantI8
	*(*int64)(unsafe.Pointer(&pv[8])) = int64(to / 100)
	return !failed(call(reader, mf7ReaderSetCurrentPosition,
		uintptr(unsafe.Pointer(&mf7MediaSourceGUID)), uintptr(unsafe.Pointer(&pv[0]))))
}

// show copies the sample's NV12 picture into the ring and makes it the
// latest frame.
func (e *mf7Engine) show(sample uintptr, ts time.Duration) error {
	var buf uintptr
	if hr := call(sample, mf7SampleContiguous, uintptr(unsafe.Pointer(&buf))); failed(hr) || buf == 0 {
		return fmt.Errorf("video: ConvertToContiguousBuffer: %#x", uint32(hr))
	}
	defer call(buf, comRelease)

	var data uintptr
	var pitch int
	var planes2D uintptr
	var locked2D bool
	if hr := call(buf, comQueryInterface, uintptr(unsafe.Pointer(&iidIMF2DBuffer)), uintptr(unsafe.Pointer(&planes2D))); !failed(hr) && planes2D != 0 {
		var p int32
		if hr := call(planes2D, mf7Buffer2Lock2D, uintptr(unsafe.Pointer(&data)), uintptr(unsafe.Pointer(&p))); !failed(hr) {
			pitch, locked2D = int(p), true
		}
	}
	if !locked2D {
		var maxLen, curLen uint32
		if hr := call(buf, mf7BufferLock, uintptr(unsafe.Pointer(&data)), uintptr(unsafe.Pointer(&maxLen)), uintptr(unsafe.Pointer(&curLen))); failed(hr) {
			if planes2D != 0 {
				call(planes2D, comRelease)
			}
			return fmt.Errorf("video: IMFMediaBuffer.Lock: %#x", uint32(hr))
		}
	}
	unlock := func() {
		if locked2D {
			call(planes2D, mf7Buffer2Unlock2D)
		} else {
			call(buf, mf7BufferUnlock)
		}
		if planes2D != 0 {
			call(planes2D, comRelease)
		}
	}
	e.mu.Lock()
	w, h := e.w, e.h
	e.mu.Unlock()
	if w <= 0 || h <= 0 {
		unlock()
		return errors.New("video: the picture has no size")
	}
	if !locked2D {
		pitch = w
	}
	cw, ch := (w+1)/2, (h+1)/2
	if pitch < w {
		unlock()
		return fmt.Errorf("video: the picture's pitch %d is narrower than %d", pitch, w)
	}
	src := unsafe.Slice((*byte)(cptr(data)), pitch*(h+ch))

	e.mu.Lock()
	i := 0
	for i == e.shown || i == e.latest {
		i++
	}
	e.mu.Unlock()
	f := &e.ring[i]
	f.w, f.h = w, h
	s := &f.surface
	s.Format = scene.SurfaceNV12
	s.Matrix = scene.BT709
	if h < 720 {
		s.Matrix = scene.BT601
	}
	planes := [2]struct {
		rowBytes, rows int
		off            int
	}{{w, h, 0}, {2 * cw, ch, pitch * h}}
	for p, pl := range planes {
		n := pl.rowBytes * pl.rows
		if cap(s.Planes[p].Pix) < n {
			s.Planes[p].Pix = make([]byte, n)
		}
		dst := s.Planes[p].Pix[:n]
		for y := range pl.rows {
			copy(dst[y*pl.rowBytes:][:pl.rowBytes], src[pl.off+y*pitch:][:pl.rowBytes])
		}
		s.Planes[p] = scene.Plane{Pix: dst, Stride: pl.rowBytes}
	}
	unlock()

	e.mu.Lock()
	e.latest, e.changed, e.w, e.h, e.pos = i, true, w, h, ts
	if e.state == media.Loading {
		e.state = media.Ready
	}
	wake := e.wake
	e.mu.Unlock()
	if wake != nil {
		wake()
	}
	return nil
}

// querySize reads the picture's size from the reader's current video type.
func (e *mf7Engine) querySize(reader uintptr) bool {
	var mt uintptr
	if failed(call(reader, mf7ReaderGetCurrentMediaType, mf7FirstVideoStream, uintptr(unsafe.Pointer(&mt)))) || mt == 0 {
		return false
	}
	defer call(mt, comRelease)
	var v uint64
	if failed(call(mt, mf7AttrGetUINT64, uintptr(unsafe.Pointer(&mf7MTFrameSize)), uintptr(unsafe.Pointer(&v)))) {
		return false
	}
	w, h := int(v>>32), int(v&0xffffffff)
	if w <= 0 || h <= 0 {
		return false
	}
	e.mu.Lock()
	e.w, e.h = w, h
	e.mu.Unlock()
	return true
}

func (e *mf7Engine) SetWake(wake func()) { e.mu.Lock(); e.wake = wake; e.mu.Unlock() }

func (e *mf7Engine) Frame(time.Time) (media.Picture, bool, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.latest < 0 {
		return media.Picture{}, false, false
	}
	changed := e.changed
	e.shown, e.changed = e.latest, false
	f := &e.ring[e.shown]
	s := &f.surface
	w, h := f.w, f.h
	return media.Picture{Surface: s, W: w, H: h, RGBA: func(dst []byte) []byte { return s.RGBA(dst, w, h) }}, changed, true
}

func (e *mf7Engine) Interval() time.Duration { return 0 } // show wakes the window

func (e *mf7Engine) State() (media.State, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.state, e.err
}

func (e *mf7Engine) Size() (int, int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.w, e.h
}

func (e *mf7Engine) Duration() time.Duration { return 0 }

func (e *mf7Engine) Position() time.Duration {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.pos
}

func (e *mf7Engine) Play() {
	e.mu.Lock()
	e.playing = true
	e.mu.Unlock()
}

func (e *mf7Engine) Pause() {
	e.mu.Lock()
	e.playing = false
	e.mu.Unlock()
}

func (e *mf7Engine) Seek(d time.Duration) {
	e.mu.Lock()
	e.seekTo, e.seekSet = d, true
	e.mu.Unlock()
}

func (e *mf7Engine) SetLoop(loop bool) {
	e.mu.Lock()
	e.loop = loop
	e.mu.Unlock()
}

func (e *mf7Engine) SetRate(float64) {} // plays at the video's own rate

func (e *mf7Engine) SetVolume(float64) {} // no sound

func (e *mf7Engine) SetMuted(bool) {} // no sound

func (e *mf7Engine) Close() error {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return nil
	}
	e.closed = true
	e.mu.Unlock()
	close(e.quit)
	<-e.done
	return nil
}
