package main

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

var calibrationPhrases = func() []string {
	p := []string{
		"Alabama, Mississippi, and Minnesota.",
		"Massachusetts, Connecticut, and Illinois.",
		"Hawaii, Arkansas, and Albuquerque.",
		"Pennsylvania, Tennessee, and Oklahoma.",
		"Wyoming, Wisconsin, and Oregon.",
		"Their code is over there, and they're testing it.",
	}
	p = append(p, platformCalibrationPhrases()...)
	p = append(p,
		"Janus, Vibra-Ingenn, and Talk-n' Type.",
		"Open the settings file and save config dot json.",
		"Use camel case user ID and snake case max retries.",
		"Anyway, basically, I just wanted to get that working right now.",
		"So instead of waiting until the end, keep live streaming internal.",
		"Wednesday, February, and thoroughly.",
		"Specifically, statistics, and architecture.",
		"Entrepreneurship and bureaucracy.",
		"Parallel processing and asynchronous callbacks.",
		"She sells seashells, crisp speech, and clear pronunciation.",
	)
	return p
}()

var trainerTokenRe = regexp.MustCompile(`[A-Za-z0-9][A-Za-z0-9'_-]*`)

// diffHeardVsExpected aligns tokens between heard and expected using LCS and extracts
// short misheard replacement spans [(heard, expected)].
func diffHeardVsExpected(expected, heard string) [][2]string {
	expToks := trainerTokenRe.FindAllString(expected, -1)
	hrdToks := trainerTokenRe.FindAllString(heard, -1)
	if len(expToks) == 0 || len(hrdToks) == 0 {
		return nil
	}
	m, n := len(hrdToks), len(expToks)
	dp := make([][]int, m+1)
	for i := range dp {
		dp[i] = make([]int, n+1)
	}
	for i := m - 1; i >= 0; i-- {
		hi := strings.ToLower(hrdToks[i])
		for j := n - 1; j >= 0; j-- {
			if hi == strings.ToLower(expToks[j]) {
				dp[i][j] = dp[i+1][j+1] + 1
			} else if dp[i+1][j] >= dp[i][j+1] {
				dp[i][j] = dp[i+1][j]
			} else {
				dp[i][j] = dp[i][j+1]
			}
		}
	}

	type match struct{ i, j int }
	var matches []match
	i, j := 0, 0
	for i < m && j < n {
		if strings.ToLower(hrdToks[i]) == strings.ToLower(expToks[j]) {
			matches = append(matches, match{i, j})
			i++
			j++
		} else if dp[i+1][j] >= dp[i][j+1] {
			i++
		} else {
			j++
		}
	}
	matches = append(matches, match{m, n})

	var pairs [][2]string
	prevI, prevJ := 0, 0
	for _, cur := range matches {
		if cur.i > prevI && cur.j > prevJ {
			di := cur.i - prevI
			dj := cur.j - prevJ
			if di <= 4 && dj <= 3 {
				hrdSpan := strings.TrimSpace(strings.Join(hrdToks[prevI:cur.i], " "))
				expSpan := strings.TrimSpace(strings.Join(expToks[prevJ:cur.j], " "))
				if hrdSpan != "" && expSpan != "" && !strings.EqualFold(hrdSpan, expSpan) {
					if _, isStop := learnerStopwords[strings.ToLower(hrdSpan)]; isStop {
						continue
					}
					if _, isStopExp := learnerStopwords[strings.ToLower(expSpan)]; isStopExp {
						continue
					}
					pairs = append(pairs, [2]string{strings.ToLower(hrdSpan), expSpan})
				}
			}
		}
		prevI = cur.i + 1
		prevJ = cur.j + 1
	}
	return pairs
}

func customHeardToPairs(expected, heard string) [][2]string {
	exp := strings.TrimSpace(expected)
	if exp == "" {
		return nil
	}
	cleaned := strings.TrimSpace(soundTagRe.ReplaceAllString(heard, " "))
	cleaned = multiSpaceRe.ReplaceAllString(cleaned, " ")
	if !strings.HasSuffix(exp, ".") && !strings.HasSuffix(exp, "!") && !strings.HasSuffix(exp, "?") && !strings.HasSuffix(exp, ",") {
		cleaned = strings.TrimRight(cleaned, ".,!?;:\"'")
	}
	cleaned = strings.TrimSpace(cleaned)
	if cleaned == "" || cleaned == exp {
		return nil
	}
	return [][2]string{{strings.ToLower(cleaned), exp}}
}

type previewEvent struct {
	State string `json:"state"`
	Text  string `json:"text"`
}

var (
	sseMu      sync.Mutex
	sseClients = map[chan string]struct{}{}
	lastEvt    = previewEvent{State: "idle", Text: ""}
)

type webUIPreviewSink struct{}

func (webUIPreviewSink) OnPreview(state, text string) {
	publishInternalPreview(state, text)
}

func init() {
	registerPreviewSink(webUIPreviewSink{})
}

func publishInternalPreview(state, text string) {
	evt := previewEvent{State: state, Text: text}
	raw, err := json.Marshal(evt)
	if err != nil {
		return
	}
	msg := string(raw)
	sseMu.Lock()
	lastEvt = evt
	for ch := range sseClients {
		select {
		case ch <- msg:
		default:
		}
	}
	sseMu.Unlock()
}

func saveFullConfig(cfg Config) error {
	path := configFilePath()
	doc := map[string]any{}
	if data, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(data, &doc)
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	var updated map[string]any
	if err := json.Unmarshal(raw, &updated); err != nil {
		return err
	}
	for k, v := range updated {
		doc[k] = v
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(out, '\n'), 0o644)
}

func startWebUI(addr string) error {
	var trainMu sync.Mutex
	var trainRec AudioRecorder

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(webUIHTML))
	})

	mux.HandleFunc("/api/events", func(w http.ResponseWriter, r *http.Request) {
		flusher, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "streaming unsupported", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")

		ch := make(chan string, 16)
		sseMu.Lock()
		sseClients[ch] = struct{}{}
		initData, _ := json.Marshal(lastEvt)
		sseMu.Unlock()

		defer func() {
			sseMu.Lock()
			delete(sseClients, ch)
			sseMu.Unlock()
		}()

		fmt.Fprintf(w, "data: %s\n\n", initData)
		flusher.Flush()

		for {
			select {
			case <-r.Context().Done():
				return
			case msg := <-ch:
				fmt.Fprintf(w, "data: %s\n\n", msg)
				flusher.Flush()
			}
		}
	})

	mux.HandleFunc("/api/config", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"config":          loadConfig(),
				"mics":            listMicSources(),
				"phrases":         calibrationPhrases,
				"start_at_signin": isAutoStartEnabled(),
			})
			return
		}
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			Config        Config `json:"config"`
			Restart       bool   `json:"restart"`
			StartAtSignIn *bool  `json:"start_at_signin,omitempty"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if err := saveFullConfig(req.Config); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if req.StartAtSignIn != nil {
			_ = setAutoStartEnabled(*req.StartAtSignIn)
		}
		if req.Restart {
			go func() {
				time.Sleep(150 * time.Millisecond)
				restartBackgroundService()
			}()
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
	})

	mux.HandleFunc("/api/train/start", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		trainMu.Lock()
		defer trainMu.Unlock()
		cfg := loadConfig()
		if err := trainRec.Start(cfg.MicDevice, nil); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
	})

	mux.HandleFunc("/api/train/stop", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			Expected string `json:"expected"`
			Mode     string `json:"mode"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)

		trainMu.Lock()
		pcm := trainRec.Stop()
		trainMu.Unlock()

		cfg := loadConfig()
		heard, err := transcribeWAV(encodeWAV(pcm), cfg)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		var learned [][2]string
		if req.Mode == "custom" {
			learned = customHeardToPairs(req.Expected, heard)
		} else {
			learned = diffHeardVsExpected(req.Expected, heard)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"heard":   heard,
			"learned": learned,
		})
	})

	mux.HandleFunc("/api/train/save", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			Pairs       [][2]string `json:"pairs"`
			PromptTerms []string    `json:"prompt_terms"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		cfg := loadConfig()
		if cfg.CustomDictionary == nil {
			cfg.CustomDictionary = map[string]string{}
		}
		existingPrompt := []string{}
		seen := map[string]bool{}
		for _, p := range strings.Split(cfg.CustomWordsPrompt, ",") {
			t := strings.TrimSpace(p)
			if t != "" {
				existingPrompt = append(existingPrompt, t)
				seen[strings.ToLower(t)] = true
			}
		}
		added := 0
		for _, pair := range req.Pairs {
			src := strings.ToLower(strings.TrimSpace(pair[0]))
			dst := strings.TrimSpace(pair[1])
			if src != "" && dst != "" {
				if _, isStop := learnerStopwords[src]; isStop {
					continue
				}
				if _, isStopDst := learnerStopwords[strings.ToLower(dst)]; isStopDst {
					continue
				}
				if cfg.CustomDictionary[src] != dst {
					cfg.CustomDictionary[src] = dst
					added++
				}
				if !seen[strings.ToLower(dst)] {
					existingPrompt = append(existingPrompt, dst)
					seen[strings.ToLower(dst)] = true
				}
			}
		}
		for _, rawTerm := range req.PromptTerms {
			term := strings.TrimSpace(rawTerm)
			if term != "" && !seen[strings.ToLower(term)] {
				existingPrompt = append(existingPrompt, term)
				seen[strings.ToLower(term)] = true
			}
		}
		cfg.CustomWordsPrompt = strings.Join(existingPrompt, ", ")
		if err := saveFullConfig(cfg); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		go prewarmSTT(cfg)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "added": added})
	})

	mux.HandleFunc("/api/health", func(w http.ResponseWriter, r *http.Request) {
		cfg := loadConfig()
		mics := listMicSources()
		binPath, _ := findWhisperServerBin()
		_, modelErr := os.Stat(cfg.WhisperModelPath)
		sttOnline := isTCPOpen("127.0.0.1:18080")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"stt_online":   sttOnline,
			"stt_endpoint": cfg.STTEndpoint,
			"bin_found":    binPath != "",
			"model_found":  modelErr == nil,
			"model_path":   cfg.WhisperModelPath,
			"mic_count":    len(mics),
			"mics":         mics,
			"hold_key":     cfg.HoldKey,
			"last_event":   lastEvt,
		})
	})

	mux.HandleFunc("/api/heal/restart-stt", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		stopSTTServer()
		cfg := loadConfig()
		err := ensureWhisperServer(cfg)
		w.Header().Set("Content-Type", "application/json")
		if err != nil {
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": err.Error()})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "message": "Speech engine restarted OK"})
	})

	mux.HandleFunc("/api/heal/test-chime", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		playRawChimeAsync(startChimePCM)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
	})

	mux.HandleFunc("/api/heal/clean-stopwords", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		cfg := loadConfig()
		removed := 0
		for k, v := range cfg.CustomDictionary {
			if _, stopK := learnerStopwords[strings.ToLower(strings.TrimSpace(k))]; stopK {
				delete(cfg.CustomDictionary, k)
				removed++
				continue
			}
			if _, stopV := learnerStopwords[strings.ToLower(strings.TrimSpace(v))]; stopV {
				delete(cfg.CustomDictionary, k)
				removed++
			}
		}
		if err := saveFullConfig(cfg); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "removed": removed})
	})

	log.Printf("[UI] Pure-Go Settings & Live Preview UI listening on http://%s", addr)
	return http.ListenAndServe(addr, mux)
}

func openWebUI(query string) int {
	const addr = "127.0.0.1:18081"
	startedLocal := false
	if !isTCPOpen(addr) {
		startedLocal = true
		go func() {
			if err := startWebUI(addr); err != nil {
				log.Printf("[UI] server error: %v", err)
			}
		}()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) && !isTCPOpen(addr) {
			time.Sleep(50 * time.Millisecond)
		}
	}

	targetURL := "http://" + addr + "/" + query
	if err := openBrowserURL(targetURL, startedLocal); err != nil {
		fmt.Printf("Open VoxStilus UI in your browser: %s\n", targetURL)
		if startedLocal {
			select {}
		}
		return 0
	}
	return 0
}

const webUIHTML = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>VoxStilus (Talk-n' Type)</title>
<link rel="icon" type="image/svg+xml" href="data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 64 64'%3E%3Crect width='64' height='64' rx='14' fill='%23111112' stroke='%23272727' stroke-width='3'/%3E%3Cpath d='M14 34h6l4-14 6 26 6-22 4 10h10' fill='none' stroke='%23f7f8f8' stroke-width='4' stroke-linecap='round' stroke-linejoin='round'/%3E%3C/svg%3E">
<style>
  :root {
    --bg:#111112;
    --bg-2:#161718;
    --bg-hover:#232425;
    --line:#272727;
    --line-2:#2c2c2c;
    --line-focus:#3a3a3a;
    --text:#f7f8f8;
    --text-2:#8a8f98;
    --text-3:#62666d;
    --ok:#27a644;
    --warn:#f0bf00;
    --bad:#eb5757;
    --text-head: #f7f8f8;
    --bg-3: #161718;
    --bg-active: #232425;
    --mono: ui-monospace, "JetBrains Mono", "Cascadia Code", Consolas, monospace;
  }
  * { box-sizing: border-box; font-family: "Inter Variable", Inter, "Segoe UI Variable", "Segoe UI", system-ui, sans-serif; }
  body { margin: 0; background: var(--bg); color: var(--text); padding: 24px 20px 40px; font-size: 14px; line-height: 1.5; -webkit-font-smoothing: antialiased; }
  .wrap { max-width: 780px; margin: 0 auto; }
  .banner {
    background: var(--bg-2);
    border: 1px solid var(--line);
    border-radius: 8px;
    padding: 18px 20px;
    display: flex;
    align-items: center;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: 12px;
    margin-bottom: 14px;
  }
  .banner h1 {
    margin: 0;
    font-size: 20px;
    font-weight: 590;
    color: var(--text-head);
    letter-spacing: -0.015em;
    cursor: pointer;
    user-select: none;
  }
  .banner p { margin: 2px 0 0; color: var(--text-2); font-size: 13px; }
  .preview {
    background: var(--bg-2);
    border: 1px solid var(--line);
    border-radius: 8px;
    padding: 12px 16px;
    margin-bottom: 14px;
    display: flex;
    align-items: center;
    gap: 10px;
  }
  .dot { width: 8px; height: 8px; border-radius: 50%; background: var(--text-3); flex: none; }
  .dot.recording { background: var(--bad); box-shadow: 0 0 0 3px rgba(235,87,87,0.18); }
  .dot.transcribing { background: var(--warn); box-shadow: 0 0 0 3px rgba(240,191,0,0.18); }
  .preview-text { font-size: 13px; color: var(--text); min-height: 18px; }
  .tabs { display: flex; flex-wrap: wrap; gap: 4px; margin-bottom: 12px; border-bottom: 1px solid var(--line); padding-bottom: 8px; }
  .tab {
    background: transparent;
    color: var(--text-2);
    border: 1px solid transparent;
    padding: 7px 13px;
    border-radius: 8px;
    cursor: pointer;
    font-size: 14px;
    font-weight: 510;
    transition: background 120ms ease, color 120ms ease, border-color 120ms ease;
  }
  .tab:hover { background: var(--bg-hover); border-color: var(--line-2); color: var(--text-head); }
  .tab:active { background: var(--bg-active); color: #ffffff; }
  .tab.active { background: var(--bg-3); color: var(--text-head); border-color: var(--line-2); }
  .panel { display: none; background: var(--bg-2); border: 1px solid var(--line); border-radius: 8px; padding: 18px; }
  .panel.active { display: block; }
  label { display: block; font-size: 12px; font-weight: 510; color: var(--text-2); margin: 12px 0 5px; }
  label:first-child { margin-top: 0; }
  input[type=text], input[type=number], select, textarea {
    width: 100%;
    background: var(--bg);
    color: var(--text);
    border: 1px solid var(--line-2);
    border-radius: 8px;
    padding: 8px 10px;
    font-size: 13px;
    outline: none;
  }
  input[type=text]:focus, input[type=number]:focus, select:focus, textarea:focus {
    border-color: var(--text-2);
    box-shadow: 0 0 0 1px var(--line-2);
  }
  textarea { min-height: 82px; font-family: var(--mono); }
  .chk { display: flex; align-items: center; gap: 8px; margin: 10px 0; color: var(--text); font-size: 13px; font-weight: 400; cursor: pointer; }
  .row { display: flex; flex-wrap: wrap; gap: 8px; align-items: center; margin-top: 16px; }
  button {
    background: transparent;
    color: var(--text-2);
    border: 1px solid transparent;
    border-radius: 8px;
    padding: 8px 14px;
    cursor: pointer;
    font-size: 14px;
    font-weight: 510;
    transition: background 120ms ease, color 120ms ease, border-color 120ms ease;
  }
  button:hover { background: var(--bg-hover); border-color: var(--line-2); color: var(--text-head); }
  button:active { background: var(--bg-active); color: #ffffff; }
  button.primary { font-weight:600; }
  .status { font-size: 13px; color: var(--ok); margin-top: 12px; min-height: 18px; }
  .phrase { font-size: 18px; font-weight: 590; color: var(--text-head); margin: 10px 0; }
  .subbox { border: 1px solid var(--line); border-radius: 8px; padding: 14px; margin-bottom: 16px; background: var(--bg); }
  .subhead { font-size: 11px; color: var(--text-2); letter-spacing: 0.06em; text-transform: uppercase; font-weight: 590; margin-bottom: 4px; }
  .footer-motto { margin: 28px auto 8px; text-align: center; font-style: italic; font-size: 13px; letter-spacing: 0.02em; color: var(--text-3); }
  .banner h1.brand-swap { animation: brand-fade .4s ease-in-out; }
  @keyframes brand-fade { 50% { opacity: .35; } }
  @media (prefers-reduced-motion: reduce) {
    .banner h1.brand-swap { animation: none; }
  }
  @media (max-width: 600px) {
    body { padding: 14px 12px 28px; }
    .panel { padding: 14px; }
    .tabs { gap: 2px; }
    .tab { padding: 6px 10px; font-size: 13px; }
  }
</style>
</head>
<body>
<div class="wrap">
  <div class="banner">
    <div>
      <h1 id="brandTitle" data-text="VoxStilus" title="VoxStilus / Talk-n' Type (click to switch)">VoxStilus</h1>
      <p>Talk instead of type. Runs on your own PC.</p>
    </div>
  </div>
  <div class="preview">
    <div id="dot" class="dot"></div>
    <div id="previewText" class="preview-text">Idle — hold trigger key to dictate</div>
  </div>
  <div class="tabs">
    <button class="tab active" onclick="showTab('input',this)">Input &amp; Audio</button>
    <button class="tab" onclick="showTab('cleanup',this)">Cleanup &amp; Dictionary</button>
    <button class="tab" onclick="showTab('models',this)">Models &amp; Prompt</button>
    <button class="tab" onclick="showTab('train',this)">Train My Voice</button>
    <button class="tab" onclick="showTab('health',this); refreshHealth();">Health &amp; Self-Heal</button>
  </div>

  <div id="tab-input" class="panel active">
    <label>Trigger Mode</label>
    <select id="trigger_mode"><option value="hold">Hold to Talk</option><option value="toggle">Tap to Toggle</option></select>
    <label>Trigger Key (e.g. KEY_RIGHTCTRL, KEY_RIGHTALT, KEY_F13)</label>
    <input type="text" id="hold_key">
    <label>Microphone Device (empty = System Default)</label>
    <select id="mic_device"><option value="">System Default</option></select>
    <label>Sentence Pause (ms)</label>
    <input type="number" id="sentence_pause_ms">
    <label>Recording Retention (hours)</label>
    <input type="number" id="recording_retention_hours">
    <label class="chk"><input type="checkbox" id="start_at_signin"> Start VoxStilus automatically at Windows sign-in</label>
    <label class="chk"><input type="checkbox" id="auto_duck_media"> Auto-duck speakers &amp; pause media while recording</label>
    <label class="chk"><input type="checkbox" id="preserve_clipboard"> Preserve existing clipboard (save before paste &amp; restore after)</label>
    <label class="chk"><input type="checkbox" id="audio_feedback"> Play subtle audio chime on recording start/stop (zero focus steal)</label>
    <label class="chk"><input type="checkbox" id="notify_feedback"> Show transient desktop notification on recording start/stop</label>
  </div>

  <div id="tab-cleanup" class="panel">
    <label class="chk"><input type="checkbox" id="remove_filler_words"> Remove filler words (um, uh) &amp; word stutters</label>
    <label class="chk"><input type="checkbox" id="enable_voice_commands"> Enable voice commands &amp; Code Mode (camel/snake case, new line, scratch that)</label>
    <label>Custom Dictionary (spoken = replacement, one per line)</label>
    <textarea id="custom_dictionary"></textarea>
    <label>Voice Snippets (trigger = expansion, one per line)</label>
    <textarea id="voice_snippets"></textarea>
    <label class="chk"><input type="checkbox" id="janus_enabled"> Enable local AI grammar cleanup (Recommended: Janus API Gateway)</label>
    <label>Chat Completions Endpoint (Janus Windows :8990/v1/chat/completions or Linux :8080)</label>
    <input type="text" id="janus_url" placeholder="http://127.0.0.1:8990/v1/chat/completions">
    <label>Model Name (optional with Janus; set for Ollama / LM Studio)</label>
    <input type="text" id="janus_model" placeholder="leave blank for Janus auto-routing">
  </div>

  <div id="tab-models" class="panel">
    <label>STT HTTP Endpoint</label>
    <input type="text" id="stt_endpoint">
    <label>Whisper Model Path (.bin)</label>
    <input type="text" id="whisper_model_path">
    <label>Custom Words Prompt (one short natural sentence &mdash; avoid comma lists)</label>
    <textarea id="custom_words_prompt"></textarea>
  </div>

  <div id="tab-train" class="panel">
    <div class="subbox">
      <div class="subhead">Custom Word or Website Training</div>
      <p style="font-size:12px;color:var(--text-2);margin:0 0 10px">Type any tricky website, name, or phrase (e.g., <code>adeptuscamini.com</code>), click <b>Record Take</b>, say it out loud, then click <b>Stop</b>. Record 2&ndash;3 takes if it hears slight variations, then save.</p>
      <label style="margin-top:0">Target Text to Type</label>
      <input type="text" id="customTarget" placeholder="e.g., adeptuscamini.com">
      <div id="customHeard" style="font-size:13px;color:var(--text-2);margin:8px 0">Type your target above and click Record Take.</div>
      <textarea id="customLearned" placeholder="Staged rules appear here as: misheard = target (editable, one per line)"></textarea>
      <div class="row">
        <button id="customRecBtn" class="primary" onclick="toggleCustomRec()">Record Take</button>
        <button onclick="clearCustomStaged()">Clear</button>
        <button class="primary" onclick="saveCustomTraining()">Save Custom Rules</button>
      </div>
    </div>

    <div style="border-top:1px solid var(--line);padding-top:14px">
      <div class="subhead">Guided 20-Phrase Calibration</div>
      <div id="trainProgress" style="font-size:11px;color:var(--text-3);letter-spacing:0.06em">PHRASE 1</div>
      <div id="trainPhrase" class="phrase"></div>
      <div id="trainHeard" style="font-size:13px;color:var(--text-2);margin-bottom:8px">Click Record, speak clearly, then Stop.</div>
      <textarea id="trainLearned" readonly placeholder="Learned corrections will appear here..."></textarea>
      <div class="row">
        <button id="recBtn" class="primary" onclick="toggleTrainRec()">Record</button>
        <button onclick="nextPhrase()">Next / Skip</button>
        <button class="primary" onclick="saveTraining()">Finish &amp; Save Rules</button>
      </div>
    </div>
  </div>

  <div id="tab-health" class="panel">
    <div class="subbox">
      <div class="subhead">Live System Check</div>
      <div id="healthList" style="font-size:13px;line-height:1.8;color:var(--text)">Checking...</div>
      <div class="row">
        <button class="primary" onclick="healRestartSTT()">Restart Speech Engine</button>
        <button onclick="healTestChime()">Test Start Chime</button>
        <button onclick="healCleanStopwords()">Clean Bad Dictionary Words</button>
        <button onclick="refreshHealth()">Refresh Check</button>
        <button onclick="copyDiag()">Copy Diagnostic Summary</button>
      </div>
      <div id="healStatus" class="status"></div>
    </div>
    <p style="font-size:12px;color:var(--text-2);margin:0">Note: Windows blocks pasting into elevated (Run as Administrator) windows while VoxStilus runs as a normal user. If dictation works in Notepad but not in a specific terminal, run that terminal as a normal user.</p>
  </div>

  <div class="row">
    <button class="primary" onclick="saveCfg(false)">Save Settings</button>
    <button onclick="saveCfg(true)">Save &amp; Apply</button>
  </div>
  <div id="status" class="status"></div>
  <p class="footer-motto" lang="la" title="We refuse to accept the same broken things, we build differently!">Recusamus eadem fracta accipere. Nos aliter aedificamus.</p>
</div>
<script>
let phrases = [], pIdx = 0, recActive = false, learnedPairs = [];
let customRecActive = false, customTargets = [];
const es = new EventSource('/api/events');
es.onmessage = (e) => {
  const d = JSON.parse(e.data);
  const dot = document.getElementById('dot');
  const txt = document.getElementById('previewText');
  dot.className = 'dot ' + (d.state || '');
  if (d.state === 'recording') txt.textContent = d.text ? ('Recording: ' + d.text) : 'Recording — speak now...';
  else if (d.state === 'transcribing') txt.textContent = 'Transcribing...';
  else if (d.state === 'notice') txt.textContent = d.text || 'Please try saying that again.';
  else txt.textContent = d.text ? ('Last: ' + d.text) : 'Idle — hold trigger key to dictate';
};
(function() {
  const el = document.getElementById('brandTitle');
  if (!el) return;
  const names = ["VoxStilus (Talk-n' Type)", "Talk-n' Type (VoxStilus)"];
  let idx = 0;
  el.addEventListener('click', () => {
    idx = (idx + 1) % names.length;
    el.textContent = names[idx];
  });
})();
function showTab(name, btn) {
  document.querySelectorAll('.tab').forEach(b => b.classList.remove('active'));
  document.querySelectorAll('.panel').forEach(p => p.classList.remove('active'));
  if (btn) btn.classList.add('active');
  document.getElementById('tab-' + name).classList.add('active');
}
function mapToLines(m) { return Object.entries(m || {}).map(([k,v]) => k + ' = ' + v).join('\n'); }
function linesToMap(t) {
  const out = {};
  for (const raw of t.split('\n')) {
    const line = raw.trim();
    if (!line || !line.includes('=')) continue;
    const idx = line.indexOf('=');
    const k = line.slice(0, idx).trim(), v = line.slice(idx + 1).trim();
    if (k) out[k] = v;
  }
  return out;
}
async function load() {
  const res = await fetch('/api/config');
  const data = await res.json();
  const c = data.config;
  phrases = data.phrases || [];
  const micSel = document.getElementById('mic_device');
  micSel.innerHTML = '<option value="">System Default</option>';
  (data.mics || []).forEach(m => {
    const opt = document.createElement('option'); opt.value = m; opt.textContent = m; micSel.appendChild(opt);
  });
  document.getElementById('trigger_mode').value = c.trigger_mode || 'hold';
  document.getElementById('hold_key').value = c.hold_key || 'KEY_RIGHTCTRL';
  micSel.value = c.mic_device || '';
  document.getElementById('sentence_pause_ms').value = c.sentence_pause_ms || 700;
  document.getElementById('recording_retention_hours').value = c.recording_retention_hours || 24;
  document.getElementById('start_at_signin').checked = !!data.start_at_signin;
  document.getElementById('auto_duck_media').checked = !!c.auto_duck_media;
  document.getElementById('preserve_clipboard').checked = c.preserve_clipboard !== false;
  document.getElementById('audio_feedback').checked = c.audio_feedback !== false;
  document.getElementById('notify_feedback').checked = !!c.notify_feedback;
  document.getElementById('remove_filler_words').checked = !!c.remove_filler_words;
  document.getElementById('enable_voice_commands').checked = !!c.enable_voice_commands;
  document.getElementById('custom_dictionary').value = mapToLines(c.custom_dictionary);
  document.getElementById('voice_snippets').value = mapToLines(c.voice_snippets);
  document.getElementById('janus_enabled').checked = !!c.janus_enabled;
  document.getElementById('janus_url').value = c.janus_url || '';
  document.getElementById('janus_model').value = c.janus_model || '';
  document.getElementById('stt_endpoint').value = c.stt_endpoint || '';
  document.getElementById('whisper_model_path').value = c.whisper_model_path || '';
  document.getElementById('custom_words_prompt').value = c.custom_words_prompt || '';
  refreshPhrase();
  if (new URLSearchParams(location.search).get('tab') === 'train') {
    showTab('train', document.querySelectorAll('.tab')[3]);
  }
}
async function saveCfg(restart) {
  const cfg = {
    trigger_mode: document.getElementById('trigger_mode').value,
    hold_key: document.getElementById('hold_key').value.trim() || 'KEY_RIGHTCTRL',
    mic_device: document.getElementById('mic_device').value,
    sentence_pause_ms: parseInt(document.getElementById('sentence_pause_ms').value, 10) || 700,
    recording_retention_hours: parseInt(document.getElementById('recording_retention_hours').value, 10) || 24,
    auto_duck_media: document.getElementById('auto_duck_media').checked,
    preserve_clipboard: document.getElementById('preserve_clipboard').checked,
    audio_feedback: document.getElementById('audio_feedback').checked,
    notify_feedback: document.getElementById('notify_feedback').checked,
    remove_filler_words: document.getElementById('remove_filler_words').checked,
    enable_voice_commands: document.getElementById('enable_voice_commands').checked,
    custom_dictionary: linesToMap(document.getElementById('custom_dictionary').value),
    voice_snippets: linesToMap(document.getElementById('voice_snippets').value),
    janus_enabled: document.getElementById('janus_enabled').checked,
    janus_url: document.getElementById('janus_url').value.trim(),
    janus_model: document.getElementById('janus_model').value.trim(),
    stt_endpoint: document.getElementById('stt_endpoint').value.trim(),
    whisper_model_path: document.getElementById('whisper_model_path').value.trim(),
    custom_words_prompt: document.getElementById('custom_words_prompt').value.trim(),
  };
  const startAtSignIn = document.getElementById('start_at_signin').checked;
  await fetch('/api/config', {
    method:'POST',
    headers:{'Content-Type':'application/json'},
    body:JSON.stringify({config:cfg, restart, start_at_signin: startAtSignIn})
  });
  document.getElementById('status').textContent = restart ? '✓ Saved & applied settings.' : '✓ Saved settings.';
}
function refreshPhrase() {
  if (!phrases.length) return;
  if (pIdx >= phrases.length) {
    document.getElementById('trainProgress').textContent = 'CALIBRATION COMPLETE';
    document.getElementById('trainPhrase').textContent = 'All phrases done! Click Finish & Save Rules.';
    return;
  }
  document.getElementById('trainProgress').textContent = 'PHRASE ' + (pIdx + 1) + ' OF ' + phrases.length;
  document.getElementById('trainPhrase').textContent = phrases[pIdx];
  document.getElementById('trainHeard').textContent = 'Click Record, speak clearly, then Stop.';
}
async function toggleTrainRec() {
  const btn = document.getElementById('recBtn');
  if (!recActive) {
    recActive = true; btn.textContent = 'Stop';
    document.getElementById('trainHeard').textContent = 'Listening...';
    await fetch('/api/train/start', {method:'POST'});
  } else {
    recActive = false; btn.textContent = 'Record';
    const expected = phrases[pIdx] || '';
    const res = await fetch('/api/train/stop', { method:'POST', headers:{'Content-Type':'application/json'}, body:JSON.stringify({expected}) });
    const data = await res.json();
    document.getElementById('trainHeard').textContent = 'Heard: ' + (data.heard || '(empty)');
    (data.learned || []).forEach(p => {
      learnedPairs.push(p);
      document.getElementById('trainLearned').value += p[0] + ' = ' + p[1] + '\n';
    });
    pIdx++; refreshPhrase();
  }
}
async function toggleCustomRec() {
  const btn = document.getElementById('customRecBtn');
  const target = document.getElementById('customTarget').value.trim();
  if (!customRecActive) {
    if (!target) {
      document.getElementById('customHeard').textContent = 'Type the exact word or website first (for example: adeptuscamini.com).';
      return;
    }
    customRecActive = true; btn.textContent = 'Stop';
    document.getElementById('customHeard').textContent = 'Listening... say "' + target + '" now.';
    await fetch('/api/train/start', {method:'POST'});
  } else {
    customRecActive = false; btn.textContent = 'Record Take';
    const res = await fetch('/api/train/stop', {
      method:'POST',
      headers:{'Content-Type':'application/json'},
      body:JSON.stringify({expected: target, mode: 'custom'})
    });
    const data = await res.json();
    const heard = data.heard || '';
    if (target && !customTargets.includes(target)) customTargets.push(target);
    if (!heard) {
      document.getElementById('customHeard').textContent = 'Heard: (empty) — try holding closer to mic.';
      return;
    }
    const pairs = data.learned || [];
    if (pairs.length === 0) {
      document.getElementById('customHeard').textContent = 'Heard exact match: "' + heard + '". Click Save Custom Rules to boost it in Whisper vocabulary.';
    } else {
      const box = document.getElementById('customLearned');
      const curLines = box.value.split('\n').map(s => s.trim()).filter(Boolean);
      pairs.forEach(p => {
        const line = p[0] + ' = ' + p[1];
        if (!curLines.includes(line)) curLines.push(line);
      });
      box.value = curLines.join('\n') + '\n';
      document.getElementById('customHeard').textContent = 'Heard: "' + heard + '" -> staged rule for "' + target + '". Record another take or click Save Custom Rules.';
    }
  }
}
function clearCustomStaged() {
  document.getElementById('customLearned').value = '';
  document.getElementById('customHeard').textContent = 'Cleared staged rules.';
  customTargets = [];
}
async function saveCustomTraining() {
  const target = document.getElementById('customTarget').value.trim();
  const promptTerms = [...customTargets];
  if (target && !promptTerms.includes(target)) promptTerms.push(target);
  const parsedMap = linesToMap(document.getElementById('customLearned').value);
  const pairs = Object.entries(parsedMap).map(([k, v]) => [k, v]);
  if (pairs.length === 0 && promptTerms.length === 0) {
    document.getElementById('status').textContent = 'Nothing staged yet — type a target and record a take first.';
    return;
  }
  const res = await fetch('/api/train/save', {
    method:'POST',
    headers:{'Content-Type':'application/json'},
    body:JSON.stringify({pairs, prompt_terms: promptTerms})
  });
  const d = await res.json();
  document.getElementById('status').textContent = '✓ Saved custom rules (' + (d.added || 0) + ' new dictionary entries) & updated Whisper prompt!';
  load();
}
function nextPhrase() { pIdx++; refreshPhrase(); }
async function saveTraining() {
  const res = await fetch('/api/train/save', { method:'POST', headers:{'Content-Type':'application/json'}, body:JSON.stringify({pairs:learnedPairs}) });
  const d = await res.json();
  document.getElementById('status').textContent = '✓ Saved ' + (d.added || 0) + ' voice calibration rules!';
  load();
}
let lastHealthData = null;
async function refreshHealth() {
  const res = await fetch('/api/health');
  const h = await res.json();
  lastHealthData = h;
  const rows = [
    'Speech Engine (whisper-server): ' + (h.stt_online ? 'OK ✓ Running' : 'Issue ✗ Offline (click Restart Speech Engine)'),
    'Whisper Model File: ' + (h.model_found ? 'OK ✓ Found' : 'Issue ✗ Missing (' + (h.model_path || '') + ')'),
    'Microphones Detected: ' + (h.mic_count > 0 ? ('OK ✓ ' + h.mic_count + ' (' + (h.mics || []).join(', ') + ')') : 'Issue ✗ None detected'),
    'Trigger Key: ' + (h.hold_key || 'KEY_RIGHTCTRL'),
  ];
  document.getElementById('healthList').innerHTML = rows.map(r => '<div>' + r.replace(/</g,'&lt;') + '</div>').join('');
}
async function healRestartSTT() {
  document.getElementById('healStatus').textContent = 'Restarting speech engine...';
  const res = await fetch('/api/heal/restart-stt', {method:'POST'});
  const d = await res.json();
  document.getElementById('healStatus').textContent = d.ok ? '✓ Speech engine restarted and ready.' : ('✗ Restart failed: ' + (d.error || 'unknown'));
  refreshHealth();
}
async function healTestChime() {
  await fetch('/api/heal/test-chime', {method:'POST'});
  document.getElementById('healStatus').textContent = '✓ Played start chime — did you hear it?';
}
async function healCleanStopwords() {
  const res = await fetch('/api/heal/clean-stopwords', {method:'POST'});
  const d = await res.json();
  document.getElementById('healStatus').textContent = '✓ Cleaned ' + (d.removed || 0) + ' accidental stopword rules.';
  load();
}
async function copyDiag() {
  if (!lastHealthData) await refreshHealth();
  const h = lastHealthData || {};
  const txt = [
    'VoxStilus Diagnostic Summary',
    'Speech Engine Online: ' + !!h.stt_online,
    'Model Found: ' + !!h.model_found,
    'Microphones: ' + (h.mic_count || 0),
    'Trigger Key: ' + (h.hold_key || '')
  ].join('\n');
  await navigator.clipboard.writeText(txt);
  document.getElementById('healStatus').textContent = '✓ Diagnostic summary copied to clipboard (no transcripts included).';
}
load();
</script>
</body>
</html>`
