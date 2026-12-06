package main

import (
	"fmt"
	"log"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"
)

const minSpeechPCMBytes = 16000 // ~0.50s at 16kHz 16-bit mono

const version = "1.0.0"

func printUsage() {
	fmt.Fprintf(os.Stdout, `VoxStilus (Talk-n' Type) — local hold-to-talk voice keyboard for Linux (Wayland).

Usage:
  voxstilus                 Run the dictation daemon (mic, hotkey, paste, settings UI on 127.0.0.1:18081)
  voxstilus --settings      Open the settings UI in a browser window
  voxstilus --train         Open the settings UI on the voice-training tab
  voxstilus --version       Print version and exit
  voxstilus --help, -h      Show this help and exit

Configuration:
  ~/.config/voxstilus/config.json   Hold key, STT URL, dictionary, Janus cleanup, etc.

Environment (optional overrides):
  VOXSTILUS_STT_URL          Speech-to-text HTTP endpoint (OpenAI-style /v1/audio/transcriptions)
  VOXSTILUS_WHISPER_MODEL    Local GGML model path for bundled whisper-server
  VOXSTILUS_TERMINAL=1       Force Ctrl+Shift+V paste in terminal windows
  XDG_CONFIG_HOME            Base directory for config (default ~/.config)

Stop the daemon:
  If started in a terminal: Ctrl+C
  If installed via install.sh: systemctl --user stop voxstilus.service
`)
}

func main() {
	for _, arg := range os.Args[1:] {
		switch arg {
		case "--help", "-h":
			printUsage()
			os.Exit(0)
		case "--version":
			fmt.Fprintf(os.Stdout, "VoxStilus %s\n", version)
			os.Exit(0)
		case "--settings":
			os.Exit(openWebUI(""))
		case "--train":
			os.Exit(openWebUI("?tab=train"))
		}
	}

	log.SetFlags(log.Ltime)
	cfg := loadConfig()
	log.Printf("VoxStilus (Pure Go, CGO_ENABLED=0, headless) starting | key=%s mode=%s stt=%s", cfg.HoldKey, cfg.TriggerMode, cfg.STTEndpoint)

	if err := globalUInput.Init(); err != nil {
		log.Printf("[INPUT] direct /dev/uinput note (%v); ydotool/wtype fallback active", err)
	} else {
		log.Printf("[INPUT] persistent /dev/uinput virtual keyboard ready")
	}
	if err := globalClipboard.EnsureConnected(); err != nil {
		log.Printf("[CLIPBOARD] wayland data-control note (%v); wl-copy fallback active", err)
	} else {
		log.Printf("[CLIPBOARD] pure-Go Wayland data-control service active")
	}

	go prewarmSTT(cfg)
	go func() {
		if err := startWebUI("127.0.0.1:18081"); err != nil {
			log.Printf("[UI] server stopped: %v", err)
		}
	}()

	recorder := &AudioRecorder{}
	ducker := NewVolumeDucker(0.08)

	var sessionMu sync.Mutex
	var recording bool
	var sessionStart time.Time
	var lastCommittedRunes int
	var lastCommittedText string
	var lastCommittedApp string
	var lastCommittedAt time.Time
	var liveTranscriptBuf strings.Builder
	liveTranscriptBuf.Grow(4096)
	var stopPreview chan struct{}
	var previewDone chan struct{}

	onPress := func() {
		sessionMu.Lock()
		defer sessionMu.Unlock()
		if recording {
			return
		}
		cancelPendingClipboardRestore()
		cfg = loadConfig()
		recording = true
		sessionStart = time.Now()
		liveTranscriptBuf.Reset()
		emitStatusFeedback(cfg, true)
		ducker.Duck(cfg.AutoDuckMedia)

		if err := recorder.Start(cfg.MicDevice, nil); err != nil {
			log.Printf("record start error: %v", err)
			ducker.Restore()
			recording = false
			return
		}

		// Accumulate live partials strictly in RAM — never touch window focus or inject keys mid-speech.
		curCfg := cfg
		sp := make(chan struct{})
		pd := make(chan struct{})
		stopPreview = sp
		previewDone = pd
		emitPreviewState("recording", "")
		log.Printf("[LISTENING] speak now (in-memory preview only — no focus steal or external typing)")

		go func() {
			defer close(pd)
			ticker := time.NewTicker(450 * time.Millisecond)
			defer ticker.Stop()
			for {
				select {
				case <-sp:
					return
				case <-ticker.C:
					snap := recorder.Snapshot()
					if len(snap) < minSpeechPCMBytes {
						continue
					}
					snapRMS := pcmRMS(snap)
					if snapRMS < curCfg.MicSilenceThreshold {
						continue
					}
					raw, err := transcribePCM(snap, curCfg)
					if err != nil {
						continue
					}
					snapDur := float64(len(snap)) / 32000.0
					if isShortOrSilentJunk(raw, snapDur, snapRMS, curCfg.CustomWordsPrompt) {
						continue
					}
					preview := processText(raw, curCfg)
					if preview == "" {
						continue
					}
					sessionMu.Lock()
					changed := preview != liveTranscriptBuf.String()
					if changed {
						liveTranscriptBuf.Reset()
						liveTranscriptBuf.WriteString(preview)
					}
					sessionMu.Unlock()
					if changed {
						log.Printf("[INTERNAL PREVIEW] %q", preview)
						emitPreviewState("recording", preview)
					}
				}
			}
		}()
	}

	onRelease := func() {
		sessionMu.Lock()
		if !recording {
			sessionMu.Unlock()
			return
		}
		recording = false
		sp := stopPreview
		pd := previewDone
		stopPreview = nil
		previewDone = nil
		if sp != nil {
			close(sp)
		}
		pcm := recorder.Stop()
		ducker.Restore()
		curCfg := cfg
		durSec := time.Since(sessionStart).Seconds()
		prevRunes := lastCommittedRunes
		sessionMu.Unlock()

		emitStatusFeedback(curCfg, false)

		if pd != nil {
			<-pd
		}
		emitPreviewState("transcribing", "")

		if len(pcm) < minSpeechPCMBytes { // < 0.50s
			emitPreviewState("idle", "")
			log.Printf("[IDLE] too short (%d bytes, %.2fs < 0.50s)", len(pcm), float64(len(pcm))/32000.0)
			return
		}
		rms := pcmRMS(pcm)
		if rms < curCfg.MicSilenceThreshold {
			emitPreviewState("idle", "")
			log.Printf("[IDLE] silence (rms=%.5f < %.5f)", rms, curCfg.MicSilenceThreshold)
			return
		}

		log.Printf("[TRANSCRIBING] %d bytes PCM (rms=%.4f)...", len(pcm), rms)
		rawText, err := transcribePCM(pcm, curCfg)
		if err != nil {
			emitPreviewState("idle", "")
			log.Printf("[ERROR] STT failed: %v", err)
			return
		}
		if isShortOrSilentJunk(rawText, durSec, rms, curCfg.CustomWordsPrompt) {
			emitPreviewState("idle", "")
			log.Printf("[IDLE] ignored short/silent junk %q (dur=%.2fs rms=%.5f)", rawText, durSec, rms)
			return
		}

		if isScratchCommand(rawText) {
			if prevRunes > 0 {
				if err := sendBackspaces(prevRunes); err != nil {
					log.Printf("[ERROR] scratch erase failed: %v", err)
				} else {
					sessionMu.Lock()
					lastCommittedRunes = 0
					lastCommittedText = ""
					sessionMu.Unlock()
				}
			}
			emitPreviewState("idle", "")
			return
		}

		finalText := refineWithJanus(processText(rawText, curCfg), curCfg)
		if finalText == "" {
			emitPreviewState("idle", "")
			log.Printf("[IDLE] empty transcript")
			return
		}

		curApp := focusedAppID()
		brokeCtx := consumeUserBrokeContext()
		sessionMu.Lock()
		prevText := lastCommittedText
		prevApp := lastCommittedApp
		prevAt := lastCommittedAt
		sessionMu.Unlock()

		pasteText := finalText
		if prevText != "" && time.Since(prevAt) <= 90*time.Second &&
			(curApp == "" || prevApp == "" || curApp == prevApp) &&
			!brokeCtx {
			pasteText = formatConsecutivePaste(prevText, finalText)
		}

		sessionMu.Lock()
		liveTranscriptBuf.Reset()
		liveTranscriptBuf.WriteString(finalText)
		sessionMu.Unlock()

		emitPreviewState("idle", finalText)
		log.Printf("[PASTING] %q", pasteText)
		if err := atomicPasteWithPreserve(pasteText, curCfg.PreserveClipboard); err != nil {
			log.Printf("[ERROR] paste failed: %v", err)
			appendDeliveryFailure(pasteText, "PASTE_FAIL")
		} else {
			sessionMu.Lock()
			lastCommittedRunes = len([]rune(pasteText))
			lastCommittedText = finalText
			lastCommittedApp = curApp
			lastCommittedAt = time.Now()
			sessionMu.Unlock()
			globalEditTracker.OnCommit(finalText)
		}
		go saveSessionRecording(pcm, finalText, durSec, curCfg.RecordingRetentionHours)
	}

	stopCh := make(chan struct{})
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	listener := NewKeyListener(cfg.HoldKey, cfg.TriggerMode, onPress, onRelease)
	go listener.Run(stopCh)

	<-sigCh
	close(stopCh)
	ducker.Restore()
	stopSTTServer()
	globalClipboard.Close()
	globalUInput.Close()
	log.Printf("VoxStilus exiting cleanly")
}
