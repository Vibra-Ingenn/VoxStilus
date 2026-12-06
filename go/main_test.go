package main

import (
	"bytes"
	"encoding/binary"
	"io"
	"math"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestEncodeWAVHeader(t *testing.T) {
	pcm := make([]byte, 3200)
	wav := encodeWAV(pcm)
	if len(wav) != 44+len(pcm) {
		t.Fatalf("expected %d bytes, got %d", 44+len(pcm), len(wav))
	}
	if string(wav[:4]) != "RIFF" || string(wav[8:12]) != "WAVE" {
		t.Fatalf("invalid RIFF/WAVE header")
	}
	dataSize := binary.LittleEndian.Uint32(wav[40:44])
	if dataSize != uint32(len(pcm)) {
		t.Fatalf("expected data size %d, got %d", len(pcm), dataSize)
	}
	if !bytes.Equal(wav[44:], pcm) {
		t.Fatalf("PCM payload mismatch")
	}
}

func TestProcessTextDictionaryAndFillers(t *testing.T) {
	cfg := Config{
		RemoveFillerWords:   true,
		EnableVoiceCommands: true,
		CustomDictionary:    map[string]string{"kuda": "CUDA", "get hub": "GitHub"},
	}
	got := processText("Um, push kuda to get hub new line please.", cfg)
	want := "push CUDA to GitHub\nplease."
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestProcessTextStripsSoundTagsAndScratchThat(t *testing.T) {
	cfg := Config{
		RemoveFillerWords:   true,
		EnableVoiceCommands: true,
	}
	if got := processText("[blank_audio]", cfg); got != "" {
		t.Fatalf("expected empty for [blank_audio], got %q", got)
	}
	if got := processText("Scratch that.", cfg); got != "" {
		t.Fatalf("expected empty for Scratch that, got %q", got)
	}
	if got := processText("[Music] Hello world (laughs)", cfg); got != "Hello world" {
		t.Fatalf("expected 'Hello world', got %q", got)
	}
}

func TestStutterRemovalAndCodeMode(t *testing.T) {
	cfg := Config{
		RemoveFillerWords:   true,
		EnableVoiceCommands: true,
	}
	if got := removeWordStutters("the the quick brown fox"); got != "the quick brown fox" {
		t.Fatalf("stutter removal failed: got %q", got)
	}
	if got := applyCodeFormattingCommands("camel case user id"); got != "userId" {
		t.Fatalf("camel case failed: got %q", got)
	}
	if got := applyCodeFormattingCommands("snake case max retries"); got != "max_retries" {
		t.Fatalf("snake case failed: got %q", got)
	}
	if got := applyCodeFormattingCommands("pascal case voice trainer"); got != "VoiceTrainer" {
		t.Fatalf("pascal case failed: got %q", got)
	}
	if got := applyCodeFormattingCommands("kebab case talk to type"); got != "talk-to-type" {
		t.Fatalf("kebab case failed: got %q", got)
	}
	if got := applyCodeFormattingCommands("const case api key"); got != "API_KEY" {
		t.Fatalf("const case failed: got %q", got)
	}
	if got := processText("the the camel case user id double equals 5 semicolon", cfg); got != "the userId == 5;" {
		t.Fatalf("combined processText failed: got %q", got)
	}
}

func TestScratchCommandDetection(t *testing.T) {
	for _, s := range []string{"Scratch that.", "undo that!", "Undo last", "delete last sentence."} {
		if !isScratchCommand(s) {
			t.Fatalf("expected %q to be scratch command", s)
		}
	}
	if isScratchCommand("please scratch that bug later") {
		t.Fatalf("unexpected scratch match on normal sentence")
	}
}

func TestWhisperSilenceHallucinationGuard(t *testing.T) {
	for _, s := range []string{"Thank you for watching!", "Thanks for watching!", "you", ".", "[BLANK_AUDIO]"} {
		if !isWhisperSilenceHallucination(s, 0.014) {
			t.Fatalf("expected %q at low rms 0.014 to be treated as silence hallucination", s)
		}
	}
	if isWhisperSilenceHallucination("Thank you for watching!", 0.11) {
		t.Fatalf("did not expect normal-volume speech (rms 0.11) to be suppressed")
	}
	if isWhisperSilenceHallucination("Let's fix the clipboard bug.", 0.02) {
		t.Fatalf("did not expect real words at rms 0.02 to be suppressed")
	}
	if got := processText("Thanks for watching!\nof soft attack you don't do much damage", Config{}); got != "of soft attack you don't do much damage" {
		t.Fatalf("expected leading hallucination line stripped, got %q", got)
	}
	if got := processText("Subs by www.zeoranger.co.uk\nreal words here", Config{}); got != "real words here" {
		t.Fatalf("expected leading subs-by line stripped, got %q", got)
	}
}

func TestShortClipAndPromptEchoFiltering(t *testing.T) {
	prompt := "Adeptus Camini, Kvantum, KDE Plasma, VoxStilus"
	if !isShortOrSilentJunk("Thank you.", 0.70, 0.0055, prompt) {
		t.Fatalf("expected short 'Thank you.' at 0.70s to be dropped")
	}
	if !isShortOrSilentJunk("you", 0.90, 0.0496, prompt) {
		t.Fatalf("expected short 'you' at 0.90s regardless of rms to be dropped")
	}
	if !isShortOrSilentJunk("Subs by www.zeoranger.co.uk", 1.10, 0.05, prompt) {
		t.Fatalf("expected short 'Subs by ...' to be dropped")
	}
	if !isShortOrSilentJunk("Kvantum,", 1.30, 0.0107, prompt) {
		t.Fatalf("expected quiet prompt-word echo 'Kvantum,' to be dropped")
	}
	if !isShortOrSilentJunk("Kvantum, Kvantum, Kvantum, Kvantum,", 1.40, 0.018, prompt) {
		t.Fatalf("expected repeated quiet word to be dropped")
	}
	for _, realShort := range []string{"Yes.", "No.", "Okay."} {
		if isShortOrSilentJunk(realShort, 0.80, 0.12, prompt) {
			t.Fatalf("expected real short reply %q at rms 0.12 to be kept", realShort)
		}
	}
	if !isShortOrSilentJunk("Anti-Gravity, Gemini, Neon, Gemini, Hydrogen, Neon, Gemini, Neon, Gemini, Hydrogen,", 10.0, 0.08, prompt) {
		t.Fatalf("expected degenerate comma prompt leak to be dropped even at normal duration/rms")
	}
	if !isShortOrSilentJunk("Gemini, Neon, Gemini Hydrogen, Gemini Carbon, Neon Carbon, Gemini,", 9.0, 0.08, prompt) {
		t.Fatalf("expected repeated two-word prompt leak to be dropped")
	}
	if isShortOrSilentJunk("Yeah, Antigravity has Gemini Neon, Gemini Hydrogen, and Carbon.", 5.0, 0.08, prompt) {
		t.Fatalf("expected normal prose sentence mentioning hint words not to be dropped")
	}
}

func TestConsecutiveDictationSpacingAndPunctuation(t *testing.T) {
	if got := formatConsecutivePaste("I don't know", "Oh, you know what?"); got != ". Oh, you know what?" {
		t.Fatalf("expected period+space before new capitalized sentence, got %q", got)
	}
	if got := formatConsecutivePaste("I don't know.", "oh, you know what?"); got != " Oh, you know what?" {
		t.Fatalf("expected space+capital after period, got %q", got)
	}
	if got := formatConsecutivePaste("I want to", "go home"); got != " go home" {
		t.Fatalf("expected lowercase continuation space without extra period, got %q", got)
	}
	if got := formatConsecutivePaste("Hello", ", world"); got != ", world" {
		t.Fatalf("did not expect leading space before punctuation, got %q", got)
	}
}

func TestParseActivePlaybackStreams(t *testing.T) {
	raw := []byte(`[
		{"index": 10, "corked": true, "mute": false, "properties": {"application.name": "Firefox", "application.process.binary": "firefox"}},
		{"index": 11, "corked": false, "mute": false, "properties": {"application.name": "pw-cat", "application.process.binary": "pw-cat"}},
		{"index": 12, "corked": false, "mute": false, "properties": {"application.name": "Google Chrome", "application.process.binary": "chrome"}}
	]`)
	got := parseActivePlaybackStreams(raw)
	if len(got) != 1 || got[0].index != 12 || got[0].appName != "Google Chrome" {
		t.Fatalf("expected only active stream 12 (Google Chrome), got %#v", got)
	}
}

func TestResolveKeyCode(t *testing.T) {
	if resolveKeyCode("KEY_RIGHTALT") != 100 {
		t.Fatalf("expected 100 for KEY_RIGHTALT")
	}
	if resolveKeyCode("RIGHTALT") != 100 {
		t.Fatalf("expected 100 for RIGHTALT")
	}
}

func TestIsTerminalAppID(t *testing.T) {
	if !isTerminalAppID("com.system76.CosmicTerm") {
		t.Fatalf("expected CosmicTerm to be recognized as terminal")
	}
	if !isTerminalAppID("com.mitchellh.ghostty") {
		t.Fatalf("expected ghostty to be recognized as terminal")
	}
	if isTerminalAppID("antigravity-ide") {
		t.Fatalf("did not expect antigravity-ide to be recognized as terminal")
	}
}

func TestParseCosmicActiveAppID(t *testing.T) {
	sample := `
[ 1.0][rs] <- ext_foreign_toplevel_handle_v1@4278190083.app_id, (Some("com.system76.CosmicTerm"))
[ 1.1][rs] <- ext_foreign_toplevel_handle_v1@4278190084.app_id, (Some("antigravity-ide"))
[ 1.2][rs] -> zcosmic_toplevel_info_v1@5.get_cosmic_toplevel(zcosmic_toplevel_handle_v1@10, ext_foreign_toplevel_handle_v1@4278190083)
[ 1.3][rs] -> zcosmic_toplevel_info_v1@5.get_cosmic_toplevel(zcosmic_toplevel_handle_v1@11, ext_foreign_toplevel_handle_v1@4278190084)
[ 1.4][rs] <- zcosmic_toplevel_handle_v1@10.state, ([0, 0, 0, 0, 2, 0, 0, 0])
[ 1.5][rs] <- zcosmic_toplevel_handle_v1@11.state, ([1, 0, 0, 0])
`
	if got := parseCosmicActiveAppID(sample); got != "com.system76.CosmicTerm" {
		t.Fatalf("expected com.system76.CosmicTerm, got %q", got)
	}
}

func TestEditTrackerTailAndFuzzyLearn(t *testing.T) {
	var learned [][2]string
	et := NewEditTracker(func(oldWord, newWord string) {
		learned = append(learned, [2]string{oldWord, newWord})
	}, 20*time.Second)

	et.OnCommit("I am using kuda")
	for i := 0; i < 4; i++ {
		et.OnEvdevKey(evKeyBackspace, 1)
	}
	et.OnEvdevKey(evKeyLeftShift, 1)
	for _, kc := range []uint16{46, 22, 32, 30} { // C U D A
		et.OnEvdevKey(kc, 1)
	}
	et.OnEvdevKey(evKeyLeftShift, 0)
	if _, _, ok := et.OnEvdevKey(evKeySpace, 1); ok {
		t.Fatalf("expected 1st commit not to save immediately (requires 2 commits)")
	}

	et.OnCommit("I am using kuda on Linux")
	for i := 0; i < 4; i++ {
		et.OnEvdevKey(evKeyBackspace, 1)
	}
	et.OnEvdevKey(evKeyLeftShift, 1)
	for _, kc := range []uint16{46, 22, 32, 30} { // C U D A
		et.OnEvdevKey(kc, 1)
	}
	et.OnEvdevKey(evKeyLeftShift, 0)
	oldW, newW, ok := et.OnEvdevKey(evKeyEnter, 1)
	if !ok || oldW != "kuda" || newW != "CUDA" {
		t.Fatalf("expected fuzzy learn on 2nd commit (kuda, CUDA), got (%q, %q, %v)", oldW, newW, ok)
	}
	if len(learned) != 1 {
		t.Fatalf("expected 1 learned pair after 2nd commit, got %d", len(learned))
	}
}

func TestEditTrackerIgnoresPartialWordAndShortFuzzy(t *testing.T) {
	var learned [][2]string
	et := NewEditTracker(func(oldWord, newWord string) {
		learned = append(learned, [2]string{oldWord, newWord})
	}, 20*time.Second)

	// Simulate "to the model" -> user backspaces 3 chars ("del") and types "tto" to make "motto".
	// Must NOT fuzzy-match "tto" against short words like "to" or "it".
	et.OnCommit("it goes to the model")
	for i := 0; i < 3; i++ {
		et.OnEvdevKey(evKeyBackspace, 1)
	}
	for _, kc := range []uint16{20, 20, 24} { // t t o
		et.OnEvdevKey(kc, 1)
	}
	if _, _, ok := et.OnEvdevKey(evKeySpace, 1); ok || len(learned) != 0 {
		t.Fatalf("expected partial-word tail edit not to learn bogus rule, got %#v", learned)
	}

	// Simulate arrow key mid-sentence breaking tail tracking.
	et.OnCommit("check out it now")
	et.OnEvdevKey(105, 1) // Left arrow
	for i := 0; i < 2; i++ {
		et.OnEvdevKey(evKeyBackspace, 1)
	}
	for _, kc := range []uint16{20, 20, 24} {
		et.OnEvdevKey(kc, 1)
	}
	if _, _, ok := et.OnEvdevKey(evKeySpace, 1); ok || len(learned) != 0 {
		t.Fatalf("expected arrow key to reset EditTracker, got %#v", learned)
	}
}

func TestDiffHeardVsExpected(t *testing.T) {
	pairs := diffHeardVsExpected(
		"I'm pushing VoxStilus to GitHub and the AUR.",
		"I'm pushing vox stylus to get hub and the a you are.",
	)
	got := map[string]string{}
	for _, p := range pairs {
		got[p[0]] = p[1]
	}
	if got["vox stylus"] != "VoxStilus" {
		t.Fatalf("expected vox stylus -> VoxStilus, got %#v", got)
	}
	if got["get hub"] != "GitHub" {
		t.Fatalf("expected get hub -> GitHub, got %#v", got)
	}
	if got["a you are"] != "AUR" {
		t.Fatalf("expected a you are -> AUR, got %#v", got)
	}
}

func TestPCMRMS(t *testing.T) {
	silence := make([]byte, 3200)
	if got := pcmRMS(silence); got != 0 {
		t.Fatalf("expected 0 RMS for silence, got %f", got)
	}
	tone := make([]byte, 200)
	for i := 0; i < len(tone); i += 2 {
		binary.LittleEndian.PutUint16(tone[i:i+2], uint16(16384))
	}
	if got := pcmRMS(tone); math.Abs(got-0.5) > 0.001 {
		t.Fatalf("expected ~0.5 RMS, got %f", got)
	}
}

func TestPCMRingBuffer(t *testing.T) {
	ring := newPCMRingBuffer(10) // 10 bytes capacity (5 16-bit samples)
	ring.Write([]byte{1, 2, 3, 4, 5, 6, 7})
	got := ring.Bytes()
	want := []byte{1, 2, 3, 4, 5, 6}
	if !bytes.Equal(got, want) {
		t.Fatalf("pre-wrap aligned bytes got %v, want %v", got, want)
	}

	// Write 6 more bytes (total 13 written into 10-byte cap: 1..13; oldest whole sample starts at byte 5).
	ring.Write([]byte{8, 9, 10, 11, 12, 13})
	got = ring.Bytes()
	wantWrapOdd := []byte{5, 6, 7, 8, 9, 10, 11, 12}
	if !bytes.Equal(got, wantWrapOdd) {
		t.Fatalf("odd-wrap aligned bytes got %v, want %v", got, wantWrapOdd)
	}

	// Write 1 more byte (total 14 written: bytes 5..14 fit cleanly as 10 aligned bytes).
	ring.Write([]byte{14})
	got = ring.Bytes()
	wantWrapEven := []byte{5, 6, 7, 8, 9, 10, 11, 12, 13, 14}
	if !bytes.Equal(got, wantWrapEven) {
		t.Fatalf("even-wrap aligned bytes got %v, want %v", got, wantWrapEven)
	}

	// Verify oversized write keeps newest aligned window without expanding buffer.
	ring.Write([]byte{21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31, 32})
	got = ring.Bytes()
	wantOver := []byte{23, 24, 25, 26, 27, 28, 29, 30, 31, 32}
	if !bytes.Equal(got, wantOver) {
		t.Fatalf("oversized write got %v, want %v", got, wantOver)
	}
}

func TestCustomPhraseDictionaryAndLiterals(t *testing.T) {
	cfg := Config{
		RemoveFillerWords:   true,
		EnableVoiceCommands: true,
		CustomDictionary: map[string]string{
			"adapt us camini dot com": "adeptuscamini.com",
			"camini":                  "Kamini",
			"dollar path":             "$PATH",
		},
	}
	got := processText("Check out Adapt us Kamini dot com? Wait— adapt us camini dot com and dollar path.", cfg)
	// Longest match ("adapt us camini dot com") wins in a single pass without re-triggering "camini".
	want := "Check out Adapt us Kamini dot com? Wait— adeptuscamini.com and $PATH."
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestCustomHeardToPairs(t *testing.T) {
	pairs := customHeardToPairs("adeptuscamini.com", "[blank_audio] Adapt us camini dot com.")
	if len(pairs) != 1 || pairs[0][0] != "adapt us camini dot com" || pairs[0][1] != "adeptuscamini.com" {
		t.Fatalf("unexpected custom pairs: %#v", pairs)
	}
	if exact := customHeardToPairs("adeptuscamini.com", "adeptuscamini.com."); len(exact) != 0 {
		t.Fatalf("expected no dictionary override on exact lowercase match, got %#v", exact)
	}
	if cased := customHeardToPairs("adeptuscamini.com", "Adeptuscamini.com."); len(cased) != 1 || cased[0][1] != "adeptuscamini.com" {
		t.Fatalf("expected case-forcing rule when Whisper capitalizes URL, got %#v", cased)
	}
}

func TestUInputSequenceAndLayout(t *testing.T) {
	guiSteps := buildPasteKeySteps(false)
	if len(guiSteps) != 4 || guiSteps[0] != (keyAction{uinputKeyLeftCtrl, true}) || guiSteps[3] != (keyAction{uinputKeyLeftCtrl, false}) {
		t.Fatalf("unexpected GUI paste key sequence: %#v", guiSteps)
	}
	termSteps := buildPasteKeySteps(true)
	if len(termSteps) != 6 || termSteps[1] != (keyAction{uinputKeyLeftShift, true}) || termSteps[4] != (keyAction{uinputKeyLeftShift, false}) || termSteps[5] != (keyAction{uinputKeyLeftCtrl, false}) {
		t.Fatalf("unexpected terminal paste key sequence: %#v", termSteps)
	}
	ev := encodeInputEvent(uinputEvKey, uinputKeyLeftCtrl, 1)
	if len(ev) != 24 || binary.LittleEndian.Uint16(ev[16:18]) != uinputEvKey || binary.LittleEndian.Uint16(ev[18:20]) != uinputKeyLeftCtrl || binary.LittleEndian.Uint32(ev[20:24]) != 1 {
		t.Fatalf("unexpected input_event wire bytes: %x", ev)
	}
	setup := encodeUInputSetup("voxstilus-uinput")
	if len(setup) != 92 || !bytes.HasPrefix(setup[8:], []byte("voxstilus-uinput\x00")) {
		t.Fatalf("unexpected uinput_setup buffer")
	}
}

func TestWaylandWireFramingAndMimeFilter(t *testing.T) {
	bind := wlRegistryBindPayload(42, "zwlr_data_control_manager_v1", 2, 7)
	// name(4) + strLen(4) + "zwlr_data_control_manager_v1\0"(29 padded->32) + ver(4) + id(4) = 48
	if len(bind) != 48 {
		t.Fatalf("expected 48-byte bind payload, got %d", len(bind))
	}
	if binary.LittleEndian.Uint32(bind[0:4]) != 42 {
		t.Fatalf("expected global name 42")
	}
	iface, adv, ok := wlParseString(bind[4:])
	if !ok || iface != "zwlr_data_control_manager_v1" || adv != 36 {
		t.Fatalf("wlParseString got (%q, %d, %v)", iface, adv, ok)
	}
	if binary.LittleEndian.Uint32(bind[4+adv:8+adv]) != 2 || binary.LittleEndian.Uint32(bind[8+adv:12+adv]) != 7 {
		t.Fatalf("version/new_id mismatch in bind payload")
	}

	frame := wlBuildFrame(7, 1, []byte{1, 2, 3, 4})
	if binary.LittleEndian.Uint32(frame[0:4]) != 7 || binary.LittleEndian.Uint32(frame[4:8]) != (uint32(12)<<16|1) {
		t.Fatalf("unexpected frame header: %x", frame[:8])
	}

	if isSnapshotableMime("TARGETS") || isSnapshotableMime("SAVE_TARGETS") {
		t.Fatalf("expected X11 meta targets to be skipped during snapshot")
	}
	if !isSnapshotableMime("text/plain;charset=utf-8") || !isSnapshotableMime("image/png") || !isSnapshotableMime("UTF8_STRING") {
		t.Fatalf("expected standard MIME and UTF8_STRING to be snapshotable")
	}

	src := &activeClipSource{
		id:         99,
		byMime:     map[string][]byte{"text/plain;charset=utf-8": []byte("hello")},
		consumedCh: make(chan struct{}),
	}
	if got, ok := src.lookupMime("text/plain; charset=utf-8"); !ok || string(got) != "hello" {
		t.Fatalf("expected fuzzy text/plain mime lookup to succeed, got (%q, %v)", string(got), ok)
	}
	src.markConsumed()
	clip := newWaylandClipboard()
	clip.sources[99] = src
	if !clip.WaitConsumed(99, 50*time.Millisecond) {
		t.Fatalf("expected WaitConsumed to return true after markConsumed")
	}
}

type mockPreviewSink struct {
	events []string
}

func (m *mockPreviewSink) OnPreview(state, text string) {
	m.events = append(m.events, state+":"+text)
}

func TestFeedbackAndPreviewSinkHook(t *testing.T) {
	if len(startChimePCM) == 0 || len(startChimePCM)%2 != 0 || len(stopChimePCM) == 0 || len(stopChimePCM)%2 != 0 {
		t.Fatalf("chime PCM buffers must be non-empty and 2-byte aligned")
	}
	sink := &mockPreviewSink{}
	registerPreviewSink(sink)
	emitPreviewState("recording", "hello")
	if len(sink.events) == 0 || sink.events[len(sink.events)-1] != "recording:hello" {
		t.Fatalf("preview sink did not receive state update: %#v", sink.events)
	}
	if !strings.Contains(webUIHTML, "Talk-n' Type") || strings.Contains(webUIHTML, "Talk-n' Text") {
		t.Fatalf("webUIHTML should use Talk-n' Type brand name cleanly")
	}
}

func TestLiveWaylandClipboardRoundtrip(t *testing.T) {
	if os.Getenv("VOXSTILUS_LIVE_WAYLAND_TEST") != "1" {
		t.Skip("set VOXSTILUS_LIVE_WAYLAND_TEST=1 to run live compositor clipboard test")
	}
	clip := newWaylandClipboard()
	if err := clip.EnsureConnected(); err != nil {
		t.Fatalf("EnsureConnected failed: %v", err)
	}
	defer clip.Close()

	origSnap, err := clip.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(origSnap) > 0 {
		defer func() {
			// Restore original text synchronously via wl-copy so short-lived test process exit doesn't drop offer.
			for _, e := range origSnap {
				if e.Mime == "text/plain;charset=utf-8" || e.Mime == "text/plain" {
					cmd := exec.Command("wl-copy")
					cmd.Stdin = bytes.NewReader(e.Data)
					_ = cmd.Run()
					break
				}
			}
		}()
	}

	const probe = "voxstilus-live-wayland-clipboard-probe"
	srcID, err := clip.SetText(probe)
	if err != nil {
		t.Fatalf("SetText failed: %v", err)
	}
	if clip.WasCancelled(srcID) {
		t.Fatalf("source unexpectedly marked cancelled")
	}

	out, err := exec.Command("wl-paste", "--no-newline").Output()
	if err != nil {
		t.Fatalf("wl-paste failed reading from pure-Go data-control source: %v", err)
	}
	if string(out) != probe {
		t.Fatalf("wl-paste got %q, want %q", string(out), probe)
	}

	// Verify SetEntries restores multi-MIME entries cleanly back onto compositor.
	if len(origSnap) > 0 {
		restSrc, err := clip.SetEntries(origSnap)
		if err != nil {
			t.Fatalf("SetEntries restore failed: %v", err)
		}
		if clip.WasCancelled(restSrc) {
			t.Fatalf("restored source unexpectedly marked cancelled")
		}
		if !clip.WasCancelled(srcID) {
			t.Fatalf("expected temporary probe source %d to be cancelled after restore", srcID)
		}
	}
}

func TestClipboardManagerPrefetchDoesNotPrematurelyConsume(t *testing.T) {
	clip := newWaylandClipboard()
	srcID := uint32(77)
	src := &activeClipSource{
		id:        srcID,
		temporary: true,
		entries: []ClipboardEntry{
			{Mime: "x-kde-passwordManagerHint", Data: []byte("secret")},
			{Mime: "text/plain;charset=utf-8", Data: []byte("dictated words")},
		},
		byMime: map[string][]byte{
			"x-kde-passwordManagerHint": []byte("secret"),
			"text/plain;charset=utf-8":  []byte("dictated words"),
		},
		consumedCh: make(chan struct{}),
	}
	clip.stateMu.Lock()
	clip.sources[srcID] = src
	clip.latestOwnSrc = srcID
	clip.stateMu.Unlock()

	if !clip.IsOwnTemporarySelection() {
		t.Fatalf("expected IsOwnTemporarySelection() to be true")
	}

	// Simulate eager clipboard manager (e.g. dms) reading text/plain BEFORE ArmConsumption.
	var noFDs []int
	clip.dispatchEvent(srcID, dcSrcEvtSend, wlStringPayload("text/plain;charset=utf-8"), &noFDs)
	if clip.WaitConsumed(srcID, 30*time.Millisecond) {
		t.Fatalf("pre-arm background read must NOT mark clipboard as consumed")
	}

	// Arm right before Ctrl+V, then simulate a metadata hint read — still must NOT count.
	clip.ArmConsumption(srcID)
	clip.dispatchEvent(srcID, dcSrcEvtSend, wlStringPayload("x-kde-passwordManagerHint"), &noFDs)
	if clip.WaitConsumed(srcID, 30*time.Millisecond) {
		t.Fatalf("metadata hint MIME read must NOT mark clipboard as consumed")
	}

	// Simulate slow chat app reading text/plain at 320ms (> old 250ms window) and a follow-up MIME at 380ms.
	start := time.Now()
	go func() {
		time.Sleep(320 * time.Millisecond)
		var fds1 []int
		clip.dispatchEvent(srcID, dcSrcEvtSend, wlStringPayload("text/plain;charset=utf-8"), &fds1)
		time.Sleep(60 * time.Millisecond)
		var fds2 []int
		clip.dispatchEvent(srcID, dcSrcEvtSend, wlStringPayload("text/plain"), &fds2)
	}()

	if !clip.WaitConsumedAndSettled(srcID, 1200*time.Millisecond, 120*time.Millisecond, 900*time.Millisecond) {
		t.Fatalf("expected WaitConsumedAndSettled to succeed after target reads")
	}
	elapsed := time.Since(start)
	if elapsed < 460*time.Millisecond {
		t.Fatalf("WaitConsumedAndSettled returned too early (%v); expected >= 460ms after 380ms read + 120ms quiet", elapsed)
	}
}

func mockWlWriteMsg(conn *net.UnixConn, objID uint32, op uint16, payload []byte, fds ...int) error {
	frame := wlBuildFrame(objID, op, payload)
	var oob []byte
	if len(fds) > 0 {
		oob = syscall.UnixRights(fds...)
	}
	_, _, err := conn.WriteMsgUnix(frame, oob, nil)
	return err
}

func TestMockWaylandSocketTemporaryPasteAndRestore(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", tmpDir)
	t.Setenv("WAYLAND_DISPLAY", "wayland-test-0")

	sockPath := filepath.Join(tmpDir, "wayland-test-0")
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: sockPath, Net: "unix"})
	if err != nil {
		t.Fatalf("ListenUnix: %v", err)
	}
	defer ln.Close()

	const (
		origClipText = "OLD_CLIPBOARD_SECRET_DATA"
		dictatedText = "Hello dictated words from VoxStilus"
	)

	dmsGotCh := make(chan string, 1)
	targetGotCh := make(chan string, 1)
	restoredGotCh := make(chan string, 1)
	serverErrCh := make(chan error, 1)

	readFromSource := func(conn *net.UnixConn, srcID uint32, mime string, outCh chan<- string) {
		rPipe, wPipe, err := os.Pipe()
		if err != nil {
			serverErrCh <- err
			return
		}
		go func() {
			defer rPipe.Close()
			b, _ := io.ReadAll(rPipe)
			outCh <- string(b)
		}()
		err = mockWlWriteMsg(conn, srcID, dcSrcEvtSend, wlStringPayload(mime), int(wPipe.Fd()))
		_ = wPipe.Close()
		if err != nil {
			serverErrCh <- err
		}
	}

	go func() {
		conn, err := ln.AcceptUnix()
		if err != nil {
			return
		}
		defer conn.Close()

		var (
			mgrID      uint32
			devID      uint32
			offerID    uint32 = 0xFF000001
			curSrcID   uint32
			selectStep int
			recvBuf    []byte
			pendingFDs []int
		)
		chunk := make([]byte, 4096)
		oob := make([]byte, 1024)

		for {
			n, oobn, _, _, err := conn.ReadMsgUnix(chunk, oob)
			if oobn > 0 {
				if scms, perr := syscall.ParseSocketControlMessage(oob[:oobn]); perr == nil {
					for _, scm := range scms {
						if fds, ferr := syscall.ParseUnixRights(&scm); ferr == nil {
							pendingFDs = append(pendingFDs, fds...)
						}
					}
				}
			}
			if n > 0 {
				recvBuf = append(recvBuf, chunk[:n]...)
				for len(recvBuf) >= 8 {
					objID := binary.LittleEndian.Uint32(recvBuf[0:4])
					opSize := binary.LittleEndian.Uint32(recvBuf[4:8])
					op := uint16(opSize & 0xFFFF)
					sz := int(opSize >> 16)
					if len(recvBuf) < sz {
						break
					}
					payload := append([]byte(nil), recvBuf[8:sz]...)
					recvBuf = recvBuf[sz:]

					switch {
					case objID == wlDisplayID && op == wlDispGetRegistryOp:
						regID := binary.LittleEndian.Uint32(payload[0:4])
						_ = mockWlWriteMsg(conn, regID, 0, wlRegistryBindPayload(1, "wl_seat", 1, 0)[:len(wlRegistryBindPayload(1, "wl_seat", 1, 0))-4])
						_ = mockWlWriteMsg(conn, regID, 0, wlRegistryBindPayload(2, "ext_data_control_manager_v1", 1, 0)[:len(wlRegistryBindPayload(2, "ext_data_control_manager_v1", 1, 0))-4])
					case objID == wlDisplayID && op == wlDispSyncOp:
						cbID := binary.LittleEndian.Uint32(payload[0:4])
						var donePayload [4]byte
						_ = mockWlWriteMsg(conn, cbID, 0, donePayload[:])
					case objID == wlRegistryID && op == wlRegistryBindOp:
						name := binary.LittleEndian.Uint32(payload[0:4])
						_, adv, ok := wlParseString(payload[4:])
						if ok && 4+adv+8 <= len(payload) {
							newID := binary.LittleEndian.Uint32(payload[4+adv+4 : 8+adv+4])
							if name == 2 {
								mgrID = newID
							}
						}
					case mgrID != 0 && objID == mgrID && op == dcMgrGetDataDeviceOp:
						devID = binary.LittleEndian.Uint32(payload[0:4])
						var p [4]byte
						binary.LittleEndian.PutUint32(p[:], offerID)
						_ = mockWlWriteMsg(conn, devID, dcDevEvtDataOffer, p[:])
						_ = mockWlWriteMsg(conn, offerID, 0, wlStringPayload("text/plain;charset=utf-8"))
						_ = mockWlWriteMsg(conn, devID, dcDevEvtSelection, p[:])
					case objID == offerID && op == dcOfferReceiveOp:
						if len(pendingFDs) > 0 {
							fd := pendingFDs[0]
							pendingFDs = pendingFDs[1:]
							f := os.NewFile(uintptr(fd), "mock-offer-write")
							_, _ = f.WriteString(origClipText)
							_ = f.Close()
						}
					case devID != 0 && objID == devID && op == dcDevSetSelectionOp:
						newSrcID := binary.LittleEndian.Uint32(payload[0:4])
						if curSrcID != 0 && curSrcID != newSrcID {
							_ = mockWlWriteMsg(conn, curSrcID, dcSrcEvtCancelled, nil)
						}
						curSrcID = newSrcID
						selectStep++
						switch selectStep {
						case 1:
							// Simulate dms immediately reading clipboard on SetTemporaryText before Ctrl+V is armed.
							go readFromSource(conn, curSrcID, "text/plain;charset=utf-8", dmsGotCh)
							// Simulate busy target app reading clipboard 280ms later (past old 250ms restore window).
							srcForTarget := curSrcID
							go func() {
								time.Sleep(280 * time.Millisecond)
								readFromSource(conn, srcForTarget, "text/plain;charset=utf-8", targetGotCh)
							}()
						case 2:
							// Restored user clipboard! Verify server can read back original clipboard.
							srcForRestore := curSrcID
							go readFromSource(conn, srcForRestore, "text/plain;charset=utf-8", restoredGotCh)
						}
					}
				}
			}
			if err != nil {
				return
			}
		}
	}()

	clip := newWaylandClipboard()
	defer clip.Close()

	origSnap, err := clip.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(origSnap) != 1 || string(origSnap[0].Data) != origClipText {
		t.Fatalf("unexpected initial snapshot: %#v", origSnap)
	}

	tempSrcID, err := clip.SetTemporaryText(dictatedText)
	if err != nil {
		t.Fatalf("SetTemporaryText failed: %v", err)
	}

	// dms reads immediately, before ArmConsumption — must NOT satisfy WaitConsumed.
	select {
	case got := <-dmsGotCh:
		if got != dictatedText {
			t.Fatalf("dms read %q, want %q", got, dictatedText)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatalf("timed out waiting for dms pre-read")
	}
	if clip.WaitConsumed(tempSrcID, 40*time.Millisecond) {
		t.Fatalf("pre-arm dms read falsely triggered WaitConsumed")
	}

	// Now arm right before Ctrl+V and wait for slow target app (280ms).
	clip.ArmConsumption(tempSrcID)
	if !clip.WaitConsumedAndSettled(tempSrcID, 1200*time.Millisecond, 80*time.Millisecond, 600*time.Millisecond) {
		t.Fatalf("WaitConsumedAndSettled timed out waiting for target app")
	}

	select {
	case got := <-targetGotCh:
		if got != dictatedText {
			t.Fatalf("target app read %q instead of %q", got, dictatedText)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatalf("timed out waiting for target app read")
	}

	restoredID, err := clip.SetEntries(origSnap)
	if err != nil {
		t.Fatalf("SetEntries restore failed: %v", err)
	}
	if restoredID == 0 || !clip.WasCancelled(tempSrcID) {
		t.Fatalf("expected tempSrcID %d cancelled after restore (restoredID=%d)", tempSrcID, restoredID)
	}
	select {
	case got := <-restoredGotCh:
		if got != origClipText {
			t.Fatalf("restored clipboard got %q, want %q", got, origClipText)
		}
	case err := <-serverErrCh:
		t.Fatalf("mock server error: %v", err)
	case <-time.After(500 * time.Millisecond):
		t.Fatalf("timed out waiting for restored clipboard verification")
	}
}

func TestSplitPCMForSTT(t *testing.T) {
	// Short audio (<= 25s) stays a single chunk.
	short := make([]byte, 10*sttPCMBytesPerSec)
	chunks := splitPCMForSTT(short)
	if len(chunks) != 1 || len(chunks[0]) != len(short) {
		t.Fatalf("expected 1 chunk of %d bytes, got %d chunks", len(short), len(chunks))
	}

	// 31s audio with loud signal everywhere except a 200ms silence at 21.0s.
	long := make([]byte, 31*sttPCMBytesPerSec)
	for i := 0; i+1 < len(long); i += 2 {
		long[i] = 0x00
		long[i+1] = 0x20 // non-zero amplitude
	}
	quietStart := 21 * sttPCMBytesPerSec
	quietEnd := quietStart + 6400 // 200ms
	for i := quietStart; i < quietEnd; i++ {
		long[i] = 0
	}

	longChunks := splitPCMForSTT(long)
	if len(longChunks) != 2 {
		t.Fatalf("expected 2 chunks for 31s audio, got %d", len(longChunks))
	}
	if len(longChunks[0]) < quietStart || len(longChunks[0]) > quietEnd {
		t.Fatalf("expected split inside quiet window [%d, %d], got %d", quietStart, quietEnd, len(longChunks[0]))
	}
	if len(longChunks[0])+len(longChunks[1]) != len(long) {
		t.Fatalf("expected total bytes %d, got %d", len(long), len(longChunks[0])+len(longChunks[1]))
	}
}
