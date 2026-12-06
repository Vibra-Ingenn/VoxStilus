# Card 2026-12-05 — VoxStilus: get the version Paul uses every day ready as release 1.0.0 (local only, no push)

**Folder:** `~/Dev/VoxStilus` (work here; it's the project's own folder). **Report:** `~/Dev/VoxStilus/cards/REPORT_2026-12-05_release_1.0.0.md`,
status `ready for check` or `partial`, never `done`. `GOWORK=off` for every go command; heavy steps through `heavy`.
**Never** stop, restart or replace Paul's running `~/.local/bin/voxstilus`. Never `git push`, never `gh release`.

## Why
Paul used VoxStilus all day with no problems. GitHub `Vibra-Ingenn/VoxStilus` exists but has NO release, so the
website's Download has no file. The version he uses has ~1,300 lines of UNCOMMITTED work (learner round 2 + mouse,
word hints; cards in `cards/`, report `cards/REPORT_2026-12-04_word_hints.md`).

## Steps
1. Prove the uncommitted work is what Paul runs: build from the working tree to a temp path, compare
   `sha256sum` and `--version`/startup log line with `~/.local/bin/voxstilus` (read only). If they differ, say how
   (e.g. build time strings) and whether the source matches; don't guess.
2. Run `go test ./...` in `go/`. Read `git diff` and list every file changed with one plain line each. Flag anything
   that looks like a leftover (debug prints, hard-coded paths to /home/custodis, test junk, secrets, recordings).
   Check `git status` for untracked files that belong in or out (no recordings, no proof_exports with personal audio/text).
3. **`--help` / `-h` bug:** today `voxstilus --help` starts the whole program (log shows "starting ... LISTENING").
   Make `--help`, `-h` print usage (what it is, the flags/env settings it reads, how to stop it) and exit 0
   without opening the mic, ports or clipboard. Add `--version` (prints `VoxStilus 1.0.0`) if missing. Test both.
4. README: first lines must say plainly it is for **Linux (Wayland)**; Windows not supported yet. Install steps match
   `install.sh`. No "open source"/licence claims that don't match `LICENSE`.
5. Release package (local only): `release/voxstilus-1.0.0-linux-x64.tar.gz` with the binary (`-ldflags "-s -w"`),
   `install.sh`, `systemd/` unit(s), README, LICENSE, NOTICES.md. Unpack it in a temp folder and run
   `./voxstilus --help` and `--version` from there. Add `release/` to `.gitignore`.
6. Commit locally in 2 commits, files by name (never `git add -A`): (a) the existing learner/mouse/word-hints work,
   (b) the help/version/README changes. Messages in plain words.

## Proof (command + real output in the report; missing = `partial`)
sha/version comparison; `go test` output; the file-by-file list + leftovers found; `--help` and `--version` output
from the unpacked package (and proof it did NOT start listening: no LISTENING line, port 18081 untouched);
`tar tzf` of the package; `git log --oneline -3`; `git status -s` after (clean except ignored).
