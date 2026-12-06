# TASK CARD 2026-11-25 — "Thanks for watching!" still gets typed (VoxStilus)

Written by Claude from Paul's live repro on 2026-11-25. For whoever builds VoxStilus (Antigravity's project).
Build/test on a copy; Paul restarts his own running VoxStilus himself.

## What happened (from `journalctl --user -u voxstilus`, running build = /home/custodis/.local/bin/voxstilus)
1. **Empty press:** Paul pressed right Alt and said nothing.
   `04:55:25 [TRANSCRIBING] 22474 bytes PCM...` -> `[PASTING] "Thank you for watching!"`
   (~0.7 s of audio). `isWhisperSilenceHallucination()` exists (go/config.go:142) and the regex matches this text,
   so it can only have passed because **rms >= 0.04** (the early return), or it never reached that check.
   Suspect: the start tone (feedback.go) or the key click is picked up by the mic and lifts the RMS of a short clip.
2. **Leak at the start of a real dictation:**
   `04:53:47 [PASTING] "Thanks for watching!\nof soft attack you don't do much damage to them"`
   The filter only drops a WHOLE transcript that is a hallucination, so a hallucinated first line on a real
   dictation gets typed.

## Fix
1. Log the measured rms (and duration) on every `[TRANSCRIBING]` line, so the next report is measured, not guessed.
2. Short clips (< ~1.5 s): if the transcript matches `hallucinationRe` after cleaning, drop it **whatever the rms**.
   A real person doesn't say only "thanks for watching" in a sub-second press.
3. Strip a hallucination phrase that stands alone as the **first or last line/sentence** of a longer transcript
   (exact phrase list only: "thanks for watching", "thank you for watching", "thanks for listening", "subtitles by…",
   "amara.org"). Never touch the same words inside a sentence ("thanks for watching my video, everyone").
4. If the start tone is in the recording: skip the first N ms after the tone (measure N from a real recording), or
   compute the silence rms on the audio after that window.

## Proof
- Unit tests for 2 and 3 (keep / drop cases, including the two real log lines above).
- A real run: 10 empty presses -> 0 typed; then 3 normal dictations still typed correctly. Paste the log lines with rms.
