package main

import (
	"bytes"
	"encoding/binary"
	"log"
	"math"
	"os/exec"
	"strings"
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

var chimeLogOnce sync.Once

func playRawChimeAsync(pcm []byte) {
	if len(pcm) == 0 {
		return
	}
	// Prefer paplay with an explicit client name & 100% stream volume so WirePlumber's
	// saved pw-cat/Notification stream-restore levels (e.g. 0.000512 after ducking) never silence it.
	if paplay, err := exec.LookPath("paplay"); err == nil {
		go func() {
			cmd := exec.Command(paplay, "--raw", "--format=s16le", "--rate=16000", "--channels=1", "--client-name=voxstilus-chime", "--volume=65536")
			cmd.Stdin = bytes.NewReader(pcm)
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			if err := cmd.Run(); err != nil {
				log.Printf("[AUDIO] paplay chime failed (%v): %s", err, strings.TrimSpace(stderr.String()))
				return
			}
			chimeLogOnce.Do(func() {
				log.Printf("[AUDIO] start/stop chime played via paplay (voxstilus-chime)")
			})
		}()
		return
	}
	pwCat, err := exec.LookPath("pw-cat")
	if err != nil {
		chimeLogOnce.Do(func() {
			log.Printf("[AUDIO] chime disabled: neither paplay nor pw-cat found in PATH (%v)", err)
		})
		return
	}
	go func() {
		cmd := exec.Command(pwCat, "--playback", "--raw", "--format=s16", "--rate=16000", "--channels=1", "--latency=20ms", "--volume=1.0", "-")
		cmd.Stdin = bytes.NewReader(pcm)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			log.Printf("[AUDIO] pw-cat chime failed (%v): %s", err, strings.TrimSpace(stderr.String()))
			return
		}
		chimeLogOnce.Do(func() {
			log.Printf("[AUDIO] start/stop chime played via pw-cat")
		})
	}()
}

func sendNonStealingNotifyAsync(active bool) {
	p, err := exec.LookPath("notify-send")
	if err != nil {
		return
	}
	body := "Recording started (hold key to dictate)"
	if !active {
		body = "Transcribing & pasting..."
	}
	go func() {
		_ = exec.Command(p, "-a", "VoxStilus", "-u", "low", "-t", "900", "-h", "int:transient:1", "VoxStilus", body).Run()
	}()
}

func sendLearnedNotifyAsync(oldWord, newWord string) {
	p, err := exec.LookPath("notify-send")
	if err != nil {
		return
	}
	body := "Learned: \"" + oldWord + "\" -> \"" + newWord + "\""
	go func() {
		_ = exec.Command(p, "-a", "VoxStilus", "-u", "low", "-t", "2500", "-h", "int:transient:1", "VoxStilus", body).Run()
	}()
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
