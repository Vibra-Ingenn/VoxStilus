package main

import (
	"context"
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
	fmt.Fprintf(os.Stdout, `VoxStilus (Talk-n' Type) — local hold-to-talk voice keyboard for Linux (Wayland) and Windows.

Usage:
  voxstilus                 Run the dictation daemon (mic, hotkey, paste, settings UI on 127.0.0.1:18081)
  voxstilus --settings      Open the settings UI in a browser window (or tray on Windows)
  voxstilus --train         Open the settings UI on the voice-training tab
  voxstilus --version       Print version and exit
  voxstilus --help, -h      Show this help and exit

Configuration:
  Linux:   ~/.config/voxstilus/config.json
  Windows: %%LOCALAPPDATA%%\VoxStilus\config.json

Environment (optional overrides):
  VOXSTILUS_STT_URL          Speech-to-text HTTP endpoint (OpenAI-style /v1/audio/transcriptions)
  VOXSTILUS_WHISPER_MODEL    Local GGML model path for bundled whisper-server
  VOXSTILUS_TERMINAL=1       Force Ctrl+Shift+V paste in terminal windows (Linux)
  XDG_CONFIG_HOME            Base directory for config on Linux (default ~/.config)

Stop the daemon:
  Linux terminal: Ctrl+C, or systemctl --user stop voxstilus.service after install.sh
  Windows: right-click tray icon → Quit VoxStilus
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
	if !ensureSingleInstance() {
		log.Printf("VoxStilus already running; opened settings UI and exiting duplicate instance")
		return
	}
	cfg := loadConfig()
	log.Printf("VoxStilus (Pure Go, CGO_ENABLED=0) starting | key=%s mode=%s stt=%s", cfg.HoldKey, cfg.TriggerMode, cfg.STTEndpoint)

	initPlatformInput()
	syncAutoStartWithConfig(cfg)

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
	var stopPreview context.CancelFunc
	var previewDone chan struct{}

	var noticeTimer *time.Timer
	showTransientNotice := func(msg string) {
		sessionMu.Lock()
		if noticeTimer != nil {
			noticeTimer.Stop()
		}
		emitPreviewState("notice", msg)
		noticeTimer = time.AfterFunc(3800*time.Millisecond, func() {
			sessionMu.Lock()
			stillIdle := !recording
			sessionMu.Unlock()
			if stillIdle {
				emitPreviewState("idle", "")
			}
		})
		sessionMu.Unlock()
	}

	onPress := func() {
		sessionMu.Lock()
		defer sessionMu.Unlock()
		if recording {
			return
		}
		if noticeTimer != nil {
			noticeTimer.Stop()
			noticeTimer = nil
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
		pCtx, cancelP := context.WithCancel(context.Background())
		pd := make(chan struct{})
		stopPreview = cancelP
		previewDone = pd
		emitPreviewState("recording", "")
		log.Printf("[LISTENING] speak now (in-memory preview only — no focus steal or external typing)")

		go func() {
			defer close(pd)
			ticker := time.NewTicker(1400 * time.Millisecond)
			defer ticker.Stop()
			const maxPreviewBytes = 32000 * 8 // cap preview window to last 8s so CPU whisper stays responsive
			for {
				select {
				case <-pCtx.Done():
					return
				case <-ticker.C:
					snap := recorder.Snapshot()
					if len(snap) < minSpeechPCMBytes {
						continue
					}
					if len(snap) > maxPreviewBytes {
						snap = snap[len(snap)-maxPreviewBytes:]
					}
					snapRMS := pcmRMS(snap)
					if snapRMS < curCfg.MicSilenceThreshold {
						continue
					}
					raw, err := transcribeWAVContext(pCtx, encodeWAV(snap), curCfg)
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
			sp()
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

		log.Printf("[RECORDED] duration=%.2fs bytes=%d", durSec, len(pcm))

		if len(pcm) < minSpeechPCMBytes { // < 0.50s
			log.Printf("[IDLE] too short (%d bytes, %.2fs < 0.50s)", len(pcm), float64(len(pcm))/32000.0)
			showTransientNotice("Too short — hold key slightly longer.")
			return
		}
		rms := pcmRMS(pcm)
		if rms < curCfg.MicSilenceThreshold {
			log.Printf("[IDLE] silence (rms=%.5f < %.5f)", rms, curCfg.MicSilenceThreshold)
			showTransientNotice("No audio detected — check mic and retry.")
			return
		}

		log.Printf("[TRANSCRIBING] %d bytes PCM (dur=%.2fs rms=%.4f)...", len(pcm), durSec, rms)
		wavBytes := encodeWAV(pcm)
		rawText, err := transcribeWAV(wavBytes, curCfg)
		if err != nil {
			log.Printf("[WARN] STT attempt 1 failed (%v); restarting whisper-server and retrying once...", err)
			stopSTTServer()
			time.Sleep(250 * time.Millisecond)
			rawText, err = transcribeWAV(wavBytes, curCfg)
		}
		if err != nil {
			log.Printf("[ERROR] STT failed after retry: %v", err)
			showTransientNotice("Engine restarted — please say that again.")
			go saveSessionRecording(pcm, "[STT_ERROR: "+err.Error()+"]", durSec, curCfg.RecordingRetentionHours)
			return
		}
		if isShortOrSilentJunk(rawText, durSec, rms, curCfg.CustomWordsPrompt) {
			log.Printf("[IDLE] ignored short/silent junk %q (dur=%.2fs rms=%.5f)", rawText, durSec, rms)
			showTransientNotice("Didn't catch that — please try again.")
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
			showTransientNotice("Paste blocked (Admin window?).")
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
	var stopOnce sync.Once
	triggerShutdown := func() {
		stopOnce.Do(func() {
			close(stopCh)
		})
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sigCh
		triggerShutdown()
	}()

	go startTray(stopCh, triggerShutdown)

	listener := NewKeyListener(cfg.HoldKey, cfg.TriggerMode, onPress, onRelease)
	go listener.Run(stopCh)

	<-stopCh
	ducker.Restore()
	stopSTTServer()
	closePlatformInput()
	log.Printf("VoxStilus exiting cleanly")
}
