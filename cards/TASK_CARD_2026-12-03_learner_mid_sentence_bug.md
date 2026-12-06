# Card: the auto-learner made "it" -> "tto" from a normal mid-sentence fix (2026-12-03)

Work ONLY in `~/Dev/tmp/work/voxstilus-learner/` (git worktree, branch `learner-fix-2026-12-03`; the folder already holds
the uncommitted work from ~/Dev/VoxStilus as plain changes: leave those alone, don't commit them, commit only YOUR files).
Builders have no GPU and no models (lesson 26): this job needs neither. `go test ./...` -> `heavy "voxstilus tests" ...`.
Build with `GOPROXY=off` (go vet hangs in this folder; skip vet).

## What happened (traced by Claude, exact)
1. VoxStilus typed: `... So it can have my model will be right underneath it.`
2. Paul moved the cursor back to `model` (arrow keys or mouse), pressed Backspace 3 times (`del`), typed `tto` -> `motto`.
3. `go/learner.go`: `EditTracker.OnEvdevKey` ignores cursor movement, so `finalizeLocked` -> `extractWordPairFromTail`
   counted the 3 backspaces from the END of the committed text (`it.`) and saved the rule `"it" -> "tto"` into
   `~/.config/voxstilus/config.json` `custom_dictionary` (log: `[LEARNER] Auto-learned dictionary rule: "it" -> "tto"`).
   Every "it" Paul said afterwards came out as "tto". An earlier day the same way made `"count" -> "ut"`.

## Fix (all four)
1. **Cursor movement cancels learning:** Left/Right/Up/Down, Home/End, PageUp/PageDown, Delete, and any mouse button
   (BTN_LEFT/RIGHT/MIDDLE if the evdev reader sees them; if mouse events aren't visible to the tracker, say so in the
   report and handle what is visible) reset the tracker for that commit. Only edits made by typing/backspacing straight
   from the end of the committed text may teach a rule.
2. **No rules for common words:** never learn when the OLD word is a common English word or shorter than 3 letters
   (a built-in list of the ~300 most common English words is fine; must include it, the, count, and, to, is, of, a, in, that).
3. **Twice before saving:** a pair must be seen in 2 separate commits before it is saved (keep pending pairs in memory
   or a small file next to the config). One-off fixes like `model -> motto` stay one-offs.
4. **Tell Paul:** when a rule is saved, show the existing popup/notice path with plain words: `Learned: "<old>" -> "<new>"`
   (and log it as now). If an undo is easy with the existing UI, add it; if not, write how it could be done in the report.

## Proof (paste REAL output)
- Go tests reproducing EXACTLY step 1-2 above (committed text, Left-arrow presses, 3 backspaces, `tto`, then space)
  -> NO rule learned. Plus: a true end-of-text fix seen twice (`kuda`->`CUDA` style) -> learned on the 2nd time;
  a common-word fix (`it`->`its` at the end) -> not learned.
- `GOPROXY=off go build ./...`, `heavy "voxstilus tests" bash -c 'GOPROXY=off go test ./...'`.
- Do NOT restart or replace Paul's running VoxStilus, and do NOT edit ~/.config/voxstilus. Claude swaps the binary after
  checking; Paul restarts it himself.
- Commit only your files on your branch, by name. No push. REPORT.md in your folder. "ready for check".
