# Task card: VoxStilus (Talk-n' Text) — Status, Roadmap & Backlog

Written 2026-11-20. Folder: **`~/Dev/talk-to-type`** (brand: **VoxStilus (Talk-n' Text)** — **INIM** + **DUB-SAR**).
Website page: **`~/Dev/adeptuscamini.com/vox-stilus.html`**.

---

## Done

1. **Fix keyboard lockup (`dev.grab()`):** Removed exclusive `EVIOCGRAB` from `HoldToTalkListener` (`hotkey.py`) so physical keyboards work alongside hold-to-talk.
2. **Bluetooth & USB hotplug resilience:** Added `OSError` / `ENODEV` disconnect handling, mid-hold release safety, and `_sync_devices()` hotplug rescanning in `hotkey.py` and `history_hotkey.py` (tested in `tests/test_hotkey_hotplug.py`).
3. **Fix duplicate/repeating dictation commits:** Cleared `self._last_partial` in `pipeline.py:_finish_sentence()` and stopped buffering leading silence into `_sentence.pcm`.
4. **Fix Chrome `contenteditable` deletion on commit:** Updated `ibus_engine_proc.py:_commit_on_main()` to send `commit_text()` before clearing/hiding pre-edit.
5. **Input & audio features:**
   - Hold-to-Talk vs. Tap-to-Toggle trigger mode (`hotkey.py`, `config.py`, `service_main.py`).
   - Microphone device selector (`audio_capture.py`, `session.py`).
   - Optional MPRIS media auto-ducking via `playerctl` (`media_duck.py`, `session.py`).
6. **Text cleanup, dictionary, snippets, commands & Janus hook (`text_processor.py`):**
   - Filler-word & stutter removal (`um`, `uh`, `er`, `ah`, repeated words).
   - Case-insensitive Custom Dictionary (`spoken = replacement`).
   - Voice Snippets (`trigger = expansion`).
   - Voice Commands (`new line`, `new paragraph`, `scratch that`).
   - Optional `Janus` local LLM post-processing hook (`janus_enabled`, `janus_url`, `janus_model`).
7. **Auto-Learning Corrections (`correction_learner.py`):** Monitors post-commit backspaces + retyped words (tail or mid-sentence fuzzy match) and saves learned pairs into `custom_dictionary`, reloaded on next `on_press()`.
8. **Settings UI (`settings_ui.py`):** 3-tab PyQt6 UI matching Vibra-Ingenn's `#111112` / `#161718` / `#7170ff` / `Inter` palette with the `VoxStilus` / `Talk-n' Text` glitch banner, tray integration (`tray_app.py`), and KDE Launcher entry (`voxstilus-settings.desktop`).
9. **Docs & Website:** Wrote GitHub `README.md` (Python `>=3.13`, `uv`, Arch/Debian deps, `input` group, systemd service) and added `vox-stilus.html` + `img/voxstilus-*.jpg` + nav/card links on `adeptuscamini.com` + `deploy_site.sh`.

---

## Next / Planned Backlog

1. **Trainable Voice Calibration ("Train My Voice" wizard in Settings):**
   - Guided 15–20 phrase + custom-word pronunciation drill.
   - Records what Vosk/Whisper actually heard vs. target text and auto-populates `custom_dictionary` + Whisper `custom_words_prompt`.
   - Export corrected `(audio.wav, corrected_text)` pairs from `~/.local/share/talk-to-type/recordings/` as a clean dataset for optional local Whisper fine-tuning / rescoring.
2. **Code Writing Mode (Specialty Developer Dictation):**
   - Identifier casing commands: `camel case`, `snake case`, `pascal case`, `const case`, `kebab case`.
   - Spoken symbols/operators: `open paren`, `close paren`, `arrow` (`->` / `=>`), `equals`, `double equals`, `colon`, `semicolon`, `open brace`, etc.
   - Mode toggle (hotkey/tray or window-class auto-detect for terminals/IDEs) that disables prose auto-capitalization/period-ending and biases technical/coding terms.
3. **Janus Runner Integration:** Wire `TextProcessor(..., janus_runner=...)` to the local Janus endpoint for optional grammar/formatting/code cleanup.
4. **AUR Packaging & GitHub Release:**
   - System-wide IBus component XML + `systemd --user` unit + `PKGBUILD` for AUR (when GitHub repo is live).
5. **Deploy `adeptuscamini.com`:** Run `deploy_site.sh` when ready to push `site.css`, `vox-stilus.html`, and updated nav/index live.
