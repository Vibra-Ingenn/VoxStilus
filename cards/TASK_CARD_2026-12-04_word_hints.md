# Card for Antigravity: VoxStilus word hints are leaking into the text (2026-12-04)
**Bug Paul hit today:** he said a sentence about Antigravity; VoxStilus typed
"Anti-Gravity, Gemini, Neon, Gemini, Hydrogen, Neon, Gemini, Neon..." and dropped what he actually said.

**Likely cause (check it):** `~/.config/voxstilus/config.json` has `custom_words_prompt` = a long comma-separated word
list (Adeptus Camini, ..., Antigravity, Gemini, Claude, ..., Gravity, ...). Whisper uses it as the initial prompt, and
a comma list is a known trigger for "prompt leak": when unsure, Whisper repeats words from the prompt as a comma
list instead of transcribing.

Do:
1. Reproduce: replay saved audio (or record) of a sentence that mentions Antigravity; show the leak with the current prompt.
2. Fix the prompt shape: write it as ONE short natural sentence that uses the words (for example: "Paul talks about
   Antigravity, Claude and Composer building Janus, Terminus and Vibe Engine on CachyOS."), not a list. Keep it short.
   Remove "Gravity" (it competes with Antigravity). Add: Orchestrator, Neon, Hydrogen, Carbon, Triarii, Grok.
   If VoxStilus has a no-speech / repetition guard (compression ratio, no_speech threshold), make sure it's on.
3. Make the sentence editable in the config, as now, and explain in the README how to add words without making a list.
4. Don't break the learner rules or the mouse/arrow-key fixes from the last rounds.

Proof: the same audio before and after (paste both transcripts), 3 more sentences with 6+ of these words, and one
sentence with NONE of them (must not gain any hint words). Report in `~/Dev/VoxStilus/cards/REPORT_2026-12-04_word_hints.md`.
