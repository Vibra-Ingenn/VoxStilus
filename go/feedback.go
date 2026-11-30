package main

import (
	"encoding/binary"
	"math"
	"sync"
)

// PreviewSink receives internal recording state transitions and live in-memory transcripts
// without stealing Wayland window focus. A future zero-Cgo wlr-layer-shell overlay
// (with keyboard_interactivity: none) can implement PreviewSink and call registerPreviewSink().
type PreviewSink interface {
	OnPreview(state, text string)
}

var (
	previewSinksMu sync.RWMutex
	previewSinks   []PreviewSink
)

func registerPreviewSink(sink PreviewSink) {
	if sink == nil {
		return
	}
	previewSinksMu.Lock()
	previewSinks = append(previewSinks, sink)
	previewSinksMu.Unlock()
}

func emitPreviewState(state, text string) {
	previewSinksMu.RLock()
	sinks := append([]PreviewSink(nil), previewSinks...)
	previewSinksMu.RUnlock()
	for _, s := range sinks {
		s.OnPreview(state, text)
	}
}

// Pre-generated 16kHz s16le mono PCM earcons so start/stop chimes play with zero allocation.
var (
	startChimePCM = buildTwoToneChime(587.33, 880.0, 26, 36) // Crisp ascending D5 -> A5
	stopChimePCM  = buildTwoToneChime(659.25, 440.0, 24, 34) // Gentle descending E5 -> A4
)

func generateTonePCM(freqHz float64, durMs int, peak float64) []byte {
	const sampleRate = 16000
	samples := (sampleRate * durMs) / 1000
	if samples <= 0 {
		return nil
	}
	out := make([]byte, samples*2)
	fadeSamples := samples / 4
	if fadeSamples < 1 {
		fadeSamples = 1
	}
	for i := 0; i < samples; i++ {
		env := 1.0
		if i < fadeSamples {
			env = 0.5 * (1.0 - math.Cos(math.Pi*float64(i)/float64(fadeSamples)))
		} else if i >= samples-fadeSamples {
			rem := samples - 1 - i
			env = 0.5 * (1.0 - math.Cos(math.Pi*float64(rem)/float64(fadeSamples)))
		}
		t := float64(i) / float64(sampleRate)
		val := math.Sin(2.0*math.Pi*freqHz*t) * peak * env
		s16 := int16(math.Round(val * 32767.0))
		binary.LittleEndian.PutUint16(out[i*2:i*2+2], uint16(s16))
	}
	return out
}

func buildTwoToneChime(freqA, freqB float64, msA, msB int) []byte {
	leadSilence := make([]byte, (16000*60/1000)*2) // 60ms wake-up pad for idle USB/PipeWire sinks
	a := generateTonePCM(freqA, msA, 0.24)
	b := generateTonePCM(freqB, msB, 0.22)
	tailSilence := make([]byte, (16000*50/1000)*2) // 50ms tail so PipeWire drains cleanly
	out := make([]byte, 0, len(leadSilence)+len(a)+len(b)+len(tailSilence))
	out = append(out, leadSilence...)
	out = append(out, a...)
	out = append(out, b...)
	out = append(out, tailSilence...)
	return out
}

func emitStatusFeedback(cfg Config, active bool) {
	if cfg.AudioFeedback {
		if active {
			playRawChimeAsync(startChimePCM)
		} else {
			playRawChimeAsync(stopChimePCM)
		}
	}
	if cfg.NotifyFeedback {
		sendNonStealingNotifyAsync(active)
	}
}
