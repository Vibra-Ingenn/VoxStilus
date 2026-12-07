//go:build windows

package main

import (
	"log"
	"sync"
	"syscall"
	"unsafe"
)

var (
	winmmFeedbackDLL = syscall.NewLazyDLL("winmm.dll")
	procPlaySoundW   = winmmFeedbackDLL.NewProc("PlaySoundW")

	startChimeWAV = encodeWAV(startChimePCM)
	stopChimeWAV  = encodeWAV(stopChimePCM)
	chimePlayMu   sync.Mutex
	chimeLogOnce  sync.Once
)

const (
	sndAsync     = 0x0001
	sndNodefault = 0x0002
	sndMemory    = 0x0004
)

func playRawChimeAsync(pcm []byte) {
	if len(pcm) == 0 {
		return
	}
	wav := stopChimeWAV
	if len(pcm) == len(startChimePCM) && &pcm[0] == &startChimePCM[0] {
		wav = startChimeWAV
	} else if len(pcm) != len(stopChimePCM) || &pcm[0] != &stopChimePCM[0] {
		wav = encodeWAV(pcm)
	}
	go func(buf []byte) {
		chimePlayMu.Lock()
		defer chimePlayMu.Unlock()
		ret, _, err := procPlaySoundW.Call(
			uintptr(unsafe.Pointer(&buf[0])),
			0,
			sndMemory|sndAsync|sndNodefault,
		)
		if ret == 0 {
			log.Printf("[AUDIO] PlaySoundW chime failed: %v", err)
			return
		}
		chimeLogOnce.Do(func() {
			log.Printf("[AUDIO] start/stop chime played via winmm PlaySoundW")
		})
	}(wav)
}

func sendNonStealingNotifyAsync(active bool) {
	if active {
		showTrayBalloon("VoxStilus", "Recording started (hold key to dictate)")
	} else {
		showTrayBalloon("VoxStilus", "Transcribing & pasting...")
	}
}

func sendLearnedNotifyAsync(oldWord, newWord string) {
	showTrayBalloon("VoxStilus", "Learned: \""+oldWord+"\" -> \""+newWord+"\"")
}
