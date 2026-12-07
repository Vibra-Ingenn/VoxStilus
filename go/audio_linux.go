//go:build linux

package main

import (
	"fmt"
	"math"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// AudioRecorder captures 16kHz mono s16le raw PCM by spawning pw-record --raw into a fixed ring buffer.
type AudioRecorder struct {
	mu     sync.Mutex
	cmd    *exec.Cmd
	ring   *pcmRingBuffer
	doneCh chan struct{}
}

func (r *AudioRecorder) Start(micDevice string, onChunk func([]byte)) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cmd != nil {
		return nil
	}
	if r.ring == nil {
		r.ring = newPCMRingBuffer(defaultMaxRingBytes)
	} else {
		r.ring.Reset()
	}
	args := []string{"--raw", "--latency=40ms", "--format=s16", "--rate=16000", "--channels=1"}
	if micDevice != "" {
		args = append(args, "--target="+micDevice)
	}
	args = append(args, "-")
	cmd := exec.Command("pw-record", args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("pw-record stdout pipe: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start pw-record: %w", err)
	}
	r.cmd = cmd
	r.doneCh = make(chan struct{})
	go func() {
		defer close(r.doneCh)
		tmp := make([]byte, liveChunkBytes)
		var pending []byte
		for {
			n, err := stdout.Read(tmp)
			if n > 0 {
				r.mu.Lock()
				r.ring.Write(tmp[:n])
				r.mu.Unlock()
				if onChunk != nil {
					pending = append(pending, tmp[:n]...)
					for len(pending) >= liveChunkBytes {
						chunkCopy := append([]byte(nil), pending[:liveChunkBytes]...)
						pending = pending[liveChunkBytes:]
						onChunk(chunkCopy)
					}
				}
			}
			if err != nil {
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
	cmd := r.cmd
	done := r.doneCh
	r.cmd = nil
	r.mu.Unlock()

	if cmd == nil {
		return nil
	}
	if cmd.Process != nil {
		_ = cmd.Process.Signal(syscall.SIGINT)
		if done != nil {
			select {
			case <-done:
			case <-time.After(150 * time.Millisecond):
				_ = cmd.Process.Kill()
			}
		} else {
			_ = cmd.Process.Kill()
		}
	}
	_ = cmd.Wait()
	if done != nil {
		<-done
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ring == nil {
		return nil
	}
	return r.ring.Bytes()
}

type VolumeDucker struct {
	mu          sync.Mutex
	duckTo      float64
	pausedMedia bool
	streams     []duckedStream
}

func NewVolumeDucker(duckTo float64) *VolumeDucker {
	return &VolumeDucker{duckTo: duckTo}
}

func (d *VolumeDucker) Duck(enabled bool) {
	if !enabled {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()

	if !d.pausedMedia {
		if pPath, err := exec.LookPath("playerctl"); err == nil {
			if out, err := exec.Command(pPath, "status").Output(); err == nil {
				if strings.EqualFold(strings.TrimSpace(string(out)), "Playing") {
					if exec.Command(pPath, "pause").Run() == nil {
						d.pausedMedia = true
					}
				}
			}
		}
	}

	if len(d.streams) > 0 {
		return
	}
	pactlPath, err := exec.LookPath("pactl")
	if err != nil {
		return
	}
	out, err := exec.Command(pactlPath, "-f", "json", "list", "sink-inputs").Output()
	if err != nil {
		return
	}
	targetPct := int(math.Round(d.duckTo * 100))
	if targetPct < 1 {
		targetPct = 1
	}
	for _, s := range parseActivePlaybackStreams(out) {
		numStr := strings.TrimSuffix(strings.TrimSpace(s.prevPct), "%")
		if curPct, err := strconv.Atoi(numStr); err == nil && curPct <= targetPct {
			continue
		}
		if exec.Command(pactlPath, "set-sink-input-volume", strconv.Itoa(s.index), fmt.Sprintf("%d%%", targetPct)).Run() == nil {
			d.streams = append(d.streams, s)
		}
	}
}

func (d *VolumeDucker) Restore() {
	d.mu.Lock()
	streams := d.streams
	d.streams = nil
	resume := d.pausedMedia
	d.pausedMedia = false
	d.mu.Unlock()

	if resume {
		if pPath, err := exec.LookPath("playerctl"); err == nil {
			_ = exec.Command(pPath, "play").Run()
		}
	}
	if len(streams) > 0 {
		if pactlPath, err := exec.LookPath("pactl"); err == nil {
			for _, s := range streams {
				_ = exec.Command(pactlPath, "set-sink-input-volume", strconv.Itoa(s.index), s.prevPct).Run()
			}
		}
	}
}
