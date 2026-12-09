//go:build linux

package main

import (
	"fmt"
	"os/exec"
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
	mu            sync.Mutex
	duckTo        float64
	pausedPlayers []string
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

	if len(d.pausedPlayers) > 0 {
		return
	}

	// Only pause/resume via playerctl; never call pactl set-sink-input-mute or
	// set-sink-input-volume because WirePlumber persists per-app mute/volume to
	// stream-properties, leaving streams that close while paused permanently muted.
	pPath, err := exec.LookPath("playerctl")
	if err != nil {
		return
	}
	out, err := exec.Command(pPath, "-l").Output()
	if err != nil {
		return
	}
	for _, player := range parsePlayerList(out) {
		st, err := exec.Command(pPath, "-p", player, "status").Output()
		if err != nil {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(string(st)), "Playing") {
			if exec.Command(pPath, "-p", player, "pause").Run() == nil {
				d.pausedPlayers = append(d.pausedPlayers, player)
			}
		}
	}
}

func (d *VolumeDucker) Restore() {
	d.mu.Lock()
	players := d.pausedPlayers
	d.pausedPlayers = nil
	d.mu.Unlock()

	if len(players) == 0 {
		return
	}
	pPath, err := exec.LookPath("playerctl")
	if err != nil {
		return
	}
	for _, p := range players {
		_ = exec.Command(pPath, "-p", p, "play").Run()
	}
}
