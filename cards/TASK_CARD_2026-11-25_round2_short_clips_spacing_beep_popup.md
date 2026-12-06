# TASK CARD 2026-11-25 (round 2) — short-clip junk, missing spaces, sentence joins, silent beep, then the pop-up

Written by Claude from Paul's live tests on the NEW build (binary 11-25 04:57, restarted 05:03; rms now logged, good).
Follow-up to `TASK_CARD_2026-11-25_thanks_for_watching_leaks.md`. Paul restarts VoxStilus himself.

## What the logs show (`journalctl --user -u voxstilus`)
| Time | What Paul did | Log | Verdict |
|---|---|---|---|
| 05:03:53 | empty press | `ignored silence hallucination "Thank you for watching!" (rms=0.00952)` | fixed ✅ |
| 05:04:02 | empty press | `silence (rms=0.00147 < 0.00300)` | ✅ |
| 05:04:07 | empty press, ~0.7 s | `21790 bytes PCM (rms=0.0055)` -> PASTED `"Thank you."` | ❌ |
| 05:05:05 | tiny tap, ~0.2 s | `6772 bytes PCM (rms=0.0496)` -> PASTED `"you"` | ❌ |
| 05:05:05-11 | 3 presses in a row | pasted `"I don't know"`, `"you"`, `"Oh, you know what?..."` | ❌ arrived as `I don't knowyouOh, you know what?` (no spaces) |

## Fix list (in this order)
1. **Too-short clips never reach Whisper.** Under ~0.5 s of audio (6772 bytes = ~0.2 s at 16 kHz s16) is not speech:
   drop it before transcribing, whatever the rms (the tap above had rms 0.0496, above the 0.04 cap).
2. **"Thank you." and "you" on short clips.** For clips under ~1.5 s, drop the transcript if, after cleaning, it is only
   one of: "thank you", "thanks", "you", "bye", "thank you for watching/listening", "subtitles by…" (extend
   `hallucinationRe`), regardless of rms. Keep real short words that aren't on the list ("yes", "no", "okay").
3. **Space between consecutive dictations.** When a new paste follows an earlier one into the same place, insert a
   leading space (unless the new text starts with punctuation or the user pressed Enter/new line). Today's output
   glued them: `knowyouOh`.
4. **Sentences across presses (Paul: "it doesn't do punctuation right when I start and stop a new sentence").**
   If the previous paste ended without . ? ! and the new one starts a new sentence (Whisper capitalised it), add a
   period to close the previous one, or the reverse: keep a running "last character typed" and decide: previous
   ended with .?! -> new text starts with a capital; previous ended mid-sentence -> lower-case continuation, no
   extra period. Unit tests with the real examples above.
5. **The start/stop beep doesn't play** (`audio_feedback: true` in config). `playRawChimeAsync` (feedback.go:83) runs
   `pw-cat --playback --raw ... --media-role=Notification -` and throws away the error (`_ = cmd.Run()`), so we
   can't see why. `/usr/bin/pw-cat` exists. Log pw-cat's exit code + stderr once, find the cause (maybe the
   systemd user service lacks `XDG_RUNTIME_DIR`/PipeWire access, or the Notification role is muted in KDE), fix it,
   and prove it with a log line + Paul hearing it.
6. **Then the new feature: the pop-up (Paul wants it).** While the key is held, show a small overlay with the live
   preview text; on release it pastes into the window Paul was in; Esc cancels. It must **never take keyboard
   focus** (KDE/Wayland layer-shell overlay, no keyboard interactivity), or the paste lands in the wrong window.
   And before pressing paste, **check the clipboard really holds the new text** (Paul's old bug: it pasted the
   previous clipboard instead of his words).

## Proof
- Unit tests for 1-4 using the real log lines above.
- Real run, logged: 10 empty presses + 5 quick taps -> nothing typed; 3 dictations in a row -> spaced and punctuated
  correctly; beep heard at start and stop; pop-up shown and pastes into the original window.
- Version: this is a fix release (1.N.x) for items 1-5; the pop-up can ship in the same release only if fully tested.

## Added 05:15 — two more findings from the same logs
7. **"Kvantum," was invented, not said.** 05:03:48-51: a near-silent press (`43636 bytes, rms=0.0107`) previewed
   `"Kvantum, Kvantum, Kvantum, Kvantum,"` and pasted `"Kvantum,"`. "Kvantum" is in Paul's `custom_words_prompt`.
   On silence Whisper echoes words from the prompt you give it. Fix: on short/quiet clips (< ~1.5 s or rms < ~0.02),
   drop the transcript if it is made only of words from `custom_words_prompt` (or the same word repeated). Also seen
   in preview at 05:03:53: `"Subs by www.zeoranger.co.uk"`: add "subs by…" to the hallucination list.
8. **Beep:** Paul says the beep stopped right after that "Kvantum" press (05:03:50), on the new build started 05:03:17.
   No pw-cat processes are stuck (checked 05:15). So it is not a hung player; log pw-cat's error (item 5) to see why.
