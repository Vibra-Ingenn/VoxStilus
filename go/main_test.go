package main

import (
	"bytes"
	"encoding/binary"
	"math"
	"strings"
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
		{"index": 10, "corked": true, "mute": false, "volume": {"front-left": {"value_percent": "100%"}}, "properties": {"application.name": "Firefox", "application.process.binary": "firefox"}},
		{"index": 11, "corked": false, "mute": false, "volume": {"front-left": {"value_percent": "100%"}}, "properties": {"application.name": "pw-cat", "application.process.binary": "pw-cat"}},
		{"index": 12, "corked": false, "mute": false, "volume": {"front-left": {"value_percent": "85%"}}, "properties": {"application.name": "Google Chrome", "application.process.binary": "chrome"}}
	]`)
	got := parseActivePlaybackStreams(raw)
	if len(got) != 1 || got[0].index != 12 || got[0].prevPct != "85%" {
		t.Fatalf("expected only active stream 12 at 85%%, got %#v", got)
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
	oldW, newW, ok := et.OnEvdevKey(evKeySpace, 1)
	if !ok || oldW != "kuda" || newW != "CUDA" {
		t.Fatalf("expected tail learn (kuda, CUDA), got (%q, %q, %v)", oldW, newW, ok)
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
	oldW, newW, ok = et.OnEvdevKey(evKeyEnter, 1)
	if !ok || oldW != "kuda" || newW != "CUDA" {
		t.Fatalf("expected fuzzy learn (kuda, CUDA), got (%q, %q, %v)", oldW, newW, ok)
	}
	if len(learned) != 2 {
		t.Fatalf("expected 2 learned pairs, got %d", len(learned))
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

