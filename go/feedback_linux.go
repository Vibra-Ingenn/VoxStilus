//go:build linux

package main

import (
	"bytes"
	"log"
	"os/exec"
	"strings"
	"sync"
)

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
