# VoxStilus Word Hints Prompt Leak Report (2026-12-04)

## Root Cause Confirmed

`/home/custodis/.config/voxstilus/config.json` had `custom_words_prompt` formatted as a 31-item comma-separated list including `"Gravity"` alongside `"Antigravity"`:

```text
Adeptus Camini, adeptuscamini.com, Vibe Engine, Vibra-Ingenn, Janus, Terminus, Vox Vena, Vibecut, Composer, Cursor, Antigravity, Gemini, Claude, Grokbot, Kvantum, KDE Plasma, CachyOS, Gravity, Capricorn, WordPress, recipe., VoxStilus, CUDA, Niri, systemd, Wayland, Talk-n', camel case, snake case, live streaming, Vibra Ingenn
```

Because `whisper-server` receives `custom_words_prompt` as `--prompt` (the decoder prefix), a comma-separated list primes Whisper's decoder to continue emitting comma-separated vocabulary items whenever fast or compressed speech aligns with several terms in the list — completely dropping the spoken sentences.

---

## Changes Made

1. **`custom_words_prompt` rewritten as one short natural sentence** (removed `"Gravity"`, kept `Antigravity`, added `Orchestrator`, `Neon`, `Hydrogen`, `Carbon`, `Triarii`, `Grok`, 148 chars):
   - `~/.config/voxstilus/config.json`
   - `go/config.go` (`defaultConfig().CustomWordsPrompt`)
   - `README.md` (updated JSON example + added **Custom Word Hints (`custom_words_prompt`)** guide explaining why comma lists leak and how to add words inside the sentence cleanly)
   ```text
   Paul talks about Antigravity, Orchestrator, Claude, Composer, Grok, Neon, Hydrogen, Carbon, Janus, Terminus, Triarii and Vibe Engine on CachyOS.
   ```
2. **Whisper decoding/threshold guards enabled explicitly (`go/stt.go`)**:
   - Explicitly pass `-et 2.40 -lpt -1.00 -nth 0.60` alongside `-nt -sns` to `whisper-server` and `whisper-cli` (entropy/repetition threshold, logprob threshold, no-speech threshold).
3. **Degenerate comma-list prompt-leak guard (`go/config.go`)**:
   - Added `isDegenerateCommaLoop(cleaned string) bool` invoked inside `isShortOrSilentJunk` (active at all volumes, not just quiet/short clips) to catch repeating comma-list hallucinations (`>= 5` short `<= 3`-word comma chunks where unique chunks or unique words are at most half the total) without dropping normal prose sentences containing commas.
4. **Preserve sentence format in Settings/Trainer UI (`go/webui.go`)**:
   - Updated the Settings label to `Custom Words Prompt (one short natural sentence — avoid comma lists)`.
   - Fixed `/api/train/apply` so saving trained terms no longer splits `cfg.CustomWordsPrompt` on commas and rejoins it as a comma list; instead it keeps the existing sentence intact and appends missing terms only if short (`< 220` chars).
5. **Unit tests (`go/main_test.go`)**:
   - Added assertions in `TestShortClipAndPromptEchoFiltering` for repeated comma-list leaks (`Anti-Gravity, Gemini, Neon...` and `Gemini, Neon, Gemini Hydrogen...`) and verified normal multi-hint prose sentences are kept.
   - All learner rules (`TestClaudeCheck`) and mouse/arrow-key checks remain intact and passing.

> **Service note:** Live `voxstilus` (PID `2595`) and its running `whisper-server` were **not** stopped or restarted. When you are ready to run the updated `go/` binary, rebuild and restart via `./install.sh` or `systemctl --user restart voxstilus.service`. Note that `/home/custodis/.config/voxstilus/config.json` is already updated on disk.

---

## Proof 1: Same Leaked Audio BEFORE vs AFTER (Verbatim)

Replayed through the installed CUDA `whisper-server` (`/home/custodis/.unsloth/whisper.cpp/build/bin/whisper-server`, model `ggml-small.en.bin`) on a separate loopback test port using the exact recording WAV files from `/home/custodis/.local/share/voxstilus/recordings/`.

### Recording 1: `20261204-220004.wav` (436 KB — Paul's Antigravity / Gemini Neon / Hydrogen clip)
- **BEFORE (old comma-list prompt, `-t 8 -nt -sns`):**
  ```text
  {"text":" Anti-Gravity, Gemini, Neon, Gemini, Hydrogen, Neon, Gemini, Neon, Gemini, Hydrogen,\n"}
  ```
- **AFTER (short sentence prompt + `-et 2.40 -lpt -1.00 -nth 0.60`):**
  ```text
  {"text":" Antigravity has, they still call them Gemini models, but they're called Gemini Neon, for example, or Gemini Hydrogen, right? But they don't need to be doing that, you could just call them Neon or Hydrogen.\n"}
  ```

### Recording 2: `20261204-215937.wav` (422 KB)
- **BEFORE:**
  ```text
  {"text":" Gemini, Neon, Gemini Hydrogen, Gemini Carbon, Neon Carbon, Gemini,\n"}
  ```
- **AFTER:**
  ```text
  {"text":" You know, they call them, you know, like Gemini, Neon, Gemini, Hydrogen, Gemini, Carbon, but it should just be called, you know, Neon, Carbon and Gemini, you know, Hydrogen, not with Gemini name in there.\n"}
  ```

### Recording 3: `20261204-215915.wav` (360 KB)
- **BEFORE:**
  ```text
  {"text":" Gemini, Neon, Gemini, Hydrogen, Gemini, Carbon, Neon,\n"}
  ```
- **AFTER:**
  ```text
  {"text":" I mean they call them Gemini still, but they call it like Gemini Neon, Gemini Hydrogen, Gemini Carbon, you know, like if that makes any sense, I don't know, it doesn't really make sense to me. They should just call them Neon, Hydrogen and Carbon, but whatever.\n"}
  ```

---

## Proof 2: 3 Test Sentences With 6+ Hint Words Each (Verbatim)

Synthesized at 16 kHz mono WAV via local Kokoro (`kokoro-v1.0.onnx`) + `ffmpeg` and transcribed against the new prompt + flags:

1. **Sentence 1 (8 hint words — spoken: *"In Antigravity I switch Orchestrator between Gemini, Claude, Grok, Composer, Neon, Hydrogen, and Carbon."*):**
   ```text
   {"text":" In Antigravity, I switch orchestrator between Gemini, Claude, Grok, Composer, Neon, Hydrogen and Carbon.\n"}
   ```
2. **Sentence 2 (7 hint words — spoken: *"Paul runs VoxStilus on CachyOS to dictate notes for Triarii, Janus, Terminus, and Vibe Engine."*):**
   ```text
   {"text":" Paul runs Vox Stilis on CachyOS to dictate notes for Triarii, Janus, Terminus and Vibe Engine.\n"}
   ```
   *(Note: `"vox stilis"` -> `"VoxStilus"` is then normalized automatically by `custom_dictionary` in `processText`.)*
3. **Sentence 3 (7 hint words — spoken: *"With Orchestrator driving Neon, Hydrogen, and Carbon, Composer finished Triarii alongside Janus and Claude."*):**
   ```text
   {"text":" With Orchestrator driving Neon, Hydrogen and Carbon, Composer finished Triarii alongside Janus and Claude.\n"}
   ```

Plus two real multi-hint recordings from Paul's archive replayed AFTER:
- `20261204-204658.wav`:
  ```text
  {"text":" I really try to utilize Groobies Anti-Gravity, the Orchestrator model where it uses Neon and Hydrogen. Basically what I want them to do is some benchmarks, basically running some of my tools, getting some data so we can put that on my website. Is that something that this model would be good for or is it something that I shouldn't be doing that with and I should just use Hydrogen or something?\n"}
  ```
- `20261204-200214.wav`:
  ```text
  {"text":" Right now we should be able to have Composer working on getting Terminus up to date, Vibe Engine up to date, Janus up to date, and then we've got to get my website and GitHubs up to date with their Weebmays and all the new things that they do. And my website needs to have all my stuff on it and needs to start bragging about the AI engineering that I do. Do you have notes about AI engineering?\n"}
  ```

---

## Proof 3: Sentence With NONE of the Hint Words (Must Gain Zero Hint Words)

- **Real recording `20261204-215422.wav`:**
  ```text
  {"text":" But you know what? That's gonna chew through its usage like crazy.\n"}
  ```
  -> Zero hint words injected.

- **Synthetic zero-hint sentence (spoken: *"The coffee shop down the street opens at seven every morning except Sunday."*):**
  ```text
  {"text":" The coffee shop down the street opens at 7 every morning except Sunday.\n"}
  ```
  -> Zero hint words injected.

---

## Proof 4: Go Test Suite (`cd go && CGO_ENABLED=0 go test -count=1 -v ./...`)

```text
=== RUN   TestClaudeCheck
    learner_paul_cases_test.go:51: A Paul exact, arrow keys                   pair=false (""->"") WOULD SAVE=false
    learner_paul_cases_test.go:54: B Paul exact, mouse click                  pair=false (""->"") WOULD SAVE=false
    learner_paul_cases_test.go:57: B2 Paul exact, even without click event    pair=false (""->"") WOULD SAVE=false
    learner_paul_cases_test.go:60: C mouse, sentence ends 4-letter word       pair=false (""->"") WOULD SAVE=false
    learner_paul_cases_test.go:63: E end fix of common word count->ut         pair=false (""->"") WOULD SAVE=false
    learner_paul_cases_test.go:68: D1 real fix kuda->cuda (1st commit)        pair=false (""->"") WOULD SAVE=false
2026/12/04 14:07:21 [LEARNER] Learned: "kuda" -> "cuda"
    learner_paul_cases_test.go:71: D2 real fix kuda->cuda (2nd commit)        pair=true ("kuda"->"cuda") WOULD SAVE=true
--- PASS: TestClaudeCheck (0.00s)
=== RUN   TestEncodeWAVHeader
--- PASS: TestEncodeWAVHeader (0.00s)
=== RUN   TestProcessTextDictionaryAndFillers
--- PASS: TestProcessTextDictionaryAndFillers (0.00s)
=== RUN   TestProcessTextStripsSoundTagsAndScratchThat
--- PASS: TestProcessTextStripsSoundTagsAndScratchThat (0.00s)
=== RUN   TestStutterRemovalAndCodeMode
--- PASS: TestStutterRemovalAndCodeMode (0.00s)
=== RUN   TestScratchCommandDetection
--- PASS: TestScratchCommandDetection (0.00s)
=== RUN   TestWhisperSilenceHallucinationGuard
--- PASS: TestWhisperSilenceHallucinationGuard (0.00s)
=== RUN   TestShortClipAndPromptEchoFiltering
--- PASS: TestShortClipAndPromptEchoFiltering (0.00s)
=== RUN   TestConsecutiveDictationSpacingAndPunctuation
--- PASS: TestConsecutiveDictationSpacingAndPunctuation (0.00s)
=== RUN   TestParseActivePlaybackStreams
--- PASS: TestParseActivePlaybackStreams (0.00s)
=== RUN   TestResolveKeyCode
--- PASS: TestResolveKeyCode (0.00s)
=== RUN   TestIsTerminalAppID
--- PASS: TestIsTerminalAppID (0.00s)
=== RUN   TestParseCosmicActiveAppID
--- PASS: TestParseCosmicActiveAppID (0.00s)
=== RUN   TestEditTrackerTailAndFuzzyLearn
--- PASS: TestEditTrackerTailAndFuzzyLearn (0.00s)
=== RUN   TestEditTrackerIgnoresPartialWordAndShortFuzzy
--- PASS: TestEditTrackerIgnoresPartialWordAndShortFuzzy (0.00s)
=== RUN   TestDiffHeardVsExpected
--- PASS: TestDiffHeardVsExpected (0.00s)
=== RUN   TestPCMRMS
--- PASS: TestPCMRMS (0.00s)
=== RUN   TestPCMRingBuffer
--- PASS: TestPCMRingBuffer (0.00s)
=== RUN   TestCustomPhraseDictionaryAndLiterals
--- PASS: TestCustomPhraseDictionaryAndLiterals (0.00s)
=== RUN   TestCustomHeardToPairs
--- PASS: TestCustomHeardToPairs (0.00s)
=== RUN   TestUInputSequenceAndLayout
--- PASS: TestUInputSequenceAndLayout (0.00s)
=== RUN   TestWaylandWireFramingAndMimeFilter
--- PASS: TestWaylandWireFramingAndMimeFilter (0.00s)
=== RUN   TestFeedbackAndPreviewSinkHook
--- PASS: TestFeedbackAndPreviewSinkHook (0.00s)
=== RUN   TestLiveWaylandClipboardRoundtrip
    main_test.go:477: set VOXSTILUS_LIVE_WAYLAND_TEST=1 to run live compositor clipboard test
--- SKIP: TestLiveWaylandClipboardRoundtrip (0.00s)
=== RUN   TestClipboardManagerPrefetchDoesNotPrematurelyConsume
--- PASS: TestClipboardManagerPrefetchDoesNotPrematurelyConsume (0.58s)
=== RUN   TestMockWaylandSocketTemporaryPasteAndRestore
--- PASS: TestMockWaylandSocketTemporaryPasteAndRestore (0.36s)
=== RUN   TestSplitPCMForSTT
--- PASS: TestSplitPCMForSTT (0.00s)
PASS
ok  	github.com/adeptuscamini/voxstilus	0.946s
```
