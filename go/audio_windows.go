//go:build windows

package main

import (
	"fmt"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

var (
	winmmAudioDLL        = syscall.NewLazyDLL("winmm.dll")
	kernel32AudioDLL     = syscall.NewLazyDLL("kernel32.dll")
	procWaveInGetNumDevs = winmmAudioDLL.NewProc("waveInGetNumDevs")
	procWaveInGetDevCaps = winmmAudioDLL.NewProc("waveInGetDevCapsW")
	procWaveInOpen       = winmmAudioDLL.NewProc("waveInOpen")
	procWaveInPrepHdr    = winmmAudioDLL.NewProc("waveInPrepareHeader")
	procWaveInAddBuffer  = winmmAudioDLL.NewProc("waveInAddBuffer")
	procWaveInStart      = winmmAudioDLL.NewProc("waveInStart")
	procWaveInStop       = winmmAudioDLL.NewProc("waveInStop")
	procWaveInReset      = winmmAudioDLL.NewProc("waveInReset")
	procWaveInUnprepHdr  = winmmAudioDLL.NewProc("waveInUnprepareHeader")
	procWaveInClose      = winmmAudioDLL.NewProc("waveInClose")
	procCreateEventW     = kernel32AudioDLL.NewProc("CreateEventW")
	procWaitSingleObj    = kernel32AudioDLL.NewProc("WaitForSingleObject")
	procCloseHandleAudio = kernel32AudioDLL.NewProc("CloseHandle")
)

const (
	waveMapper     = ^uintptr(0) // WAVE_MAPPER ((UINT)-1)
	callbackEvent  = 0x00050000
	waveFormatPCM  = 1
	whdrDone       = 0x00000001
	winmmWaitMs    = 60
	numWaveBuffers = 6
	waveBufferSize = 1600 // 50ms at 16kHz 16-bit mono (32000 B/s)
)

type waveFormatEx struct {
	FormatTag      uint16
	Channels       uint16
	SamplesPerSec  uint32
	AvgBytesPerSec uint32
	BlockAlign     uint16
	BitsPerSample  uint16
	CbSize         uint16
}

type waveHdr struct {
	Data          uintptr
	BufferLength  uint32
	BytesRecorded uint32
	User          uintptr
	Flags         uint32
	Loops         uint32
	Next          uintptr
	Reserved      uintptr
}

type waveInCapsW struct {
	Mid           uint16
	Pid           uint16
	DriverVersion uint32
	Pname         [32]uint16
	Formats       uint32
	Channels      uint16
	Reserved1     uint16
}

func resolveWaveInDeviceID(micDevice string) uintptr {
	target := strings.TrimSpace(micDevice)
	if target == "" {
		return waveMapper
	}
	n, _, _ := procWaveInGetNumDevs.Call()
	for i := uintptr(0); i < n; i++ {
		var caps waveInCapsW
		ret, _, _ := procWaveInGetDevCaps.Call(i, uintptr(unsafe.Pointer(&caps)), unsafe.Sizeof(caps))
		if ret == 0 {
			name := syscall.UTF16ToString(caps.Pname[:])
			if strings.EqualFold(name, target) {
				return i
			}
		}
	}
	return waveMapper
}

func listWindowsMicSources() []string {
	n, _, _ := procWaveInGetNumDevs.Call()
	var sources []string
	for i := uintptr(0); i < n; i++ {
		var caps waveInCapsW
		ret, _, _ := procWaveInGetDevCaps.Call(i, uintptr(unsafe.Pointer(&caps)), unsafe.Sizeof(caps))
		if ret == 0 {
			name := strings.TrimSpace(syscall.UTF16ToString(caps.Pname[:]))
			if name != "" {
				sources = append(sources, name)
			}
		}
	}
	return sources
}

// AudioRecorder captures 16kHz mono s16le raw PCM via winmm waveIn* into a fixed ring buffer.
type AudioRecorder struct {
	mu      sync.Mutex
	active  bool
	hWaveIn uintptr
	hEvent  uintptr
	stopCh  chan struct{}
	doneCh  chan struct{}
	ring    *pcmRingBuffer
	hdrs    []waveHdr
	bufs    [][]byte
}

func (r *AudioRecorder) Start(micDevice string, onChunk func([]byte)) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.active {
		return nil
	}
	if r.ring == nil {
		r.ring = newPCMRingBuffer(defaultMaxRingBytes)
	} else {
		r.ring.Reset()
	}

	ev, _, err := procCreateEventW.Call(0, 0, 0, 0)
	if ev == 0 {
		return fmt.Errorf("CreateEventW failed: %w", err)
	}

	wfx := waveFormatEx{
		FormatTag:      waveFormatPCM,
		Channels:       1,
		SamplesPerSec:  16000,
		BitsPerSample:  16,
		BlockAlign:     2,
		AvgBytesPerSec: 32000,
		CbSize:         0,
	}

	devID := resolveWaveInDeviceID(micDevice)
	var hWaveIn uintptr
	ret, _, _ := procWaveInOpen.Call(
		uintptr(unsafe.Pointer(&hWaveIn)),
		devID,
		uintptr(unsafe.Pointer(&wfx)),
		ev,
		0,
		callbackEvent,
	)
	if ret != 0 {
		_, _, _ = procCloseHandleAudio.Call(ev)
		return fmt.Errorf("waveInOpen failed (mmresult=%d)", ret)
	}

	hdrs := make([]waveHdr, numWaveBuffers)
	bufs := make([][]byte, numWaveBuffers)
	for i := 0; i < numWaveBuffers; i++ {
		bufs[i] = make([]byte, waveBufferSize)
		hdrs[i] = waveHdr{
			Data:         uintptr(unsafe.Pointer(&bufs[i][0])),
			BufferLength: waveBufferSize,
		}
		if res, _, _ := procWaveInPrepHdr.Call(hWaveIn, uintptr(unsafe.Pointer(&hdrs[i])), unsafe.Sizeof(hdrs[i])); res != 0 {
			_, _, _ = procWaveInClose.Call(hWaveIn)
			_, _, _ = procCloseHandleAudio.Call(ev)
			return fmt.Errorf("waveInPrepareHeader failed (mmresult=%d)", res)
		}
		if res, _, _ := procWaveInAddBuffer.Call(hWaveIn, uintptr(unsafe.Pointer(&hdrs[i])), unsafe.Sizeof(hdrs[i])); res != 0 {
			_, _, _ = procWaveInClose.Call(hWaveIn)
			_, _, _ = procCloseHandleAudio.Call(ev)
			return fmt.Errorf("waveInAddBuffer failed (mmresult=%d)", res)
		}
	}

	if res, _, _ := procWaveInStart.Call(hWaveIn); res != 0 {
		_, _, _ = procWaveInReset.Call(hWaveIn)
		_, _, _ = procWaveInClose.Call(hWaveIn)
		_, _, _ = procCloseHandleAudio.Call(ev)
		return fmt.Errorf("waveInStart failed (mmresult=%d)", res)
	}

	r.active = true
	r.hWaveIn = hWaveIn
	r.hEvent = ev
	r.hdrs = hdrs
	r.bufs = bufs
	r.stopCh = make(chan struct{})
	r.doneCh = make(chan struct{})

	stopCh := r.stopCh
	doneCh := r.doneCh

	go func() {
		defer close(doneCh)
		var pending []byte
		for {
			_, _, _ = procWaitSingleObj.Call(ev, winmmWaitMs)
			stopping := false
			select {
			case <-stopCh:
				stopping = true
			default:
			}

			for i := range hdrs {
				if hdrs[i].Flags&whdrDone == 0 {
					continue
				}
				recBytes := int(hdrs[i].BytesRecorded)
				if recBytes > 0 && recBytes <= len(bufs[i]) {
					chunk := bufs[i][:recBytes]
					r.mu.Lock()
					if r.ring != nil {
						r.ring.Write(chunk)
					}
					r.mu.Unlock()
					if onChunk != nil {
						pending = append(pending, chunk...)
						for len(pending) >= liveChunkBytes {
							chunkCopy := append([]byte(nil), pending[:liveChunkBytes]...)
							pending = pending[liveChunkBytes:]
							onChunk(chunkCopy)
						}
					}
				}
				if !stopping {
					hdrs[i].BytesRecorded = 0
					hdrs[i].Flags &^= whdrDone
					_, _, _ = procWaveInAddBuffer.Call(hWaveIn, uintptr(unsafe.Pointer(&hdrs[i])), unsafe.Sizeof(hdrs[i]))
				}
			}

			if stopping {
				if onChunk != nil && len(pending) >= 2 {
					aligned := len(pending) &^ 1
					if aligned > 0 {
						chunkCopy := append([]byte(nil), pending[:aligned]...)
						onChunk(chunkCopy)
					}
				}
				return
			}
		}
	}()

	return nil
}

// Snapshot returns a frame-aligned copy of PCM bytes captured so far in the ring buffer.
func (r *AudioRecorder) Snapshot() []byte {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ring == nil {
		return nil
	}
	return r.ring.Bytes()
}

func (r *AudioRecorder) Stop() []byte {
	r.mu.Lock()
	if !r.active {
		r.mu.Unlock()
		return nil
	}
	r.active = false
	hWaveIn := r.hWaveIn
	hEvent := r.hEvent
	stopCh := r.stopCh
	doneCh := r.doneCh
	hdrs := r.hdrs
	r.hWaveIn = 0
	r.hEvent = 0
	r.hdrs = nil
	r.bufs = nil
	r.mu.Unlock()

	if hWaveIn != 0 {
		_, _, _ = procWaveInStop.Call(hWaveIn)
		_, _, _ = procWaveInReset.Call(hWaveIn)
	}
	if stopCh != nil {
		close(stopCh)
	}
	if doneCh != nil {
		<-doneCh
	}
	if hWaveIn != 0 {
		for i := range hdrs {
			_, _, _ = procWaveInUnprepHdr.Call(hWaveIn, uintptr(unsafe.Pointer(&hdrs[i])), unsafe.Sizeof(hdrs[i]))
		}
		_, _, _ = procWaveInClose.Call(hWaveIn)
	}
	if hEvent != 0 {
		_, _, _ = procCloseHandleAudio.Call(hEvent)
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ring == nil {
		return nil
	}
	return r.ring.Bytes()
}

// VolumeDucker is phase 2 on Windows (no-op for now).
type VolumeDucker struct {
	duckTo float64
}

func NewVolumeDucker(duckTo float64) *VolumeDucker {
	return &VolumeDucker{duckTo: duckTo}
}

func (d *VolumeDucker) Duck(enabled bool) {}
func (d *VolumeDucker) Restore()          {}
