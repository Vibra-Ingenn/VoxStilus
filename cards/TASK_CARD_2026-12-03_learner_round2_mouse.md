# VoxStilus learner, round 2 (Claude checked round 1 on 2026-12-03)

Round 1 is good and live: arrow keys / Home / End / Delete / Ctrl / Alt now reset the learner, words under 3 letters
can't become rules, and Paul's exact KEYBOARD edit learns nothing.

## Still broken (proven with the test below, on the round-1 code)
| Case | Result now | Must be |
|---|---|---|
| B. Paul's exact edit but he CLICKED with the mouse into "model" (no arrow keys) | pair "it"->"tto" found (only saved because "it" < 3 letters) | no pair at all |
| C. mouse click, sentence ends in a 4-letter word: "We tested the new driver with the docs." + 5 backspaces + "rivers" | **saves "docs"->"rivers"** | not saved |
| E. "the count" + 5 backspaces + "ut" | **saves "count"->"ut"** (the old bad rule comes back) | not saved |
| D. "I installed kuda" + 4 backspaces + "cuda" (a real end fix) | saves "kuda"->"cuda" | still saves (on the 2nd time, see 2) |

Note on the cause: in Paul's case the rule did NOT come from the fuzzy matcher. `extractWordPairFromTail` counted the 3
backspaces from the END of the text ("it.") and returned "it"->"tto" directly. The tracker only sees keyboard keys, so
a mouse click that moves the cursor is invisible.

## Fix
1. **Mouse clicks must reset the tracker too.** Watch the mouse/touchpad evdev device(s) for BTN_LEFT / BTN_RIGHT /
   BTN_MIDDLE / BTN_TOUCH presses (or another reliable "cursor moved" signal) and call the same reset. If it truly can't
   be seen, say so and do 2 + 3 instead.
2. **Twice before saving:** a pair must be seen in 2 separate commits before it's saved (pending pairs in memory).
   One mis-guess can never become a rule.
3. **New word must look like a fix of the old word:** reject when the new word shares almost nothing with the old one
   ("docs"->"rivers", "count"->"ut"), e.g. require sequenceRatio(old,new) >= 0.5 OR same first letter. Keep kuda->cuda.
4. Show the existing notice when a rule IS saved: `Learned: "kuda" -> "cuda"`.

## Proof
Put Claude's check test into the repo as `go/learner_paul_cases_test.go` (below) and make it ASSERT: A, B, C, E = no pair
saved; D = saved only on the second identical commit. `GOPROXY=off go test ./...` green. Rebuild go/voxstilus. Paul restarts.
Also: `"cto": "ctl"` in Paul's config is a GOOD rule (systemctl fix). Leave it.

```go
package main

import (
	"testing"
	"time"
)

var letterCode = map[rune]uint16{}

func init() {
	for code, pair := range evdevCharTable {
		letterCode[pair[0]] = code
	}
}

func typeWord(e *EditTracker, s string) (string, string, bool) {
	for _, r := range s {
		e.OnEvdevKey(letterCode[r], 1)
	}
	return e.OnEvdevKey(evKeySpace, 1)
}

func run(t *testing.T, name, committed string, arrows, backspaces int, typed string) {
	var learned []string
	e := NewEditTracker(func(o, n string) { learned = append(learned, o+"->"+n) }, 30*time.Second)
	e.OnCommit(committed)
	for i := 0; i < arrows; i++ {
		e.OnEvdevKey(105, 1) // Left arrow
	}
	for i := 0; i < backspaces; i++ {
		e.OnEvdevKey(evKeyBackspace, 1)
	}
	o, n, ok := typeWord(e, typed)
	saved := false
	if ok {
		saved = saveLearnedReplacement(o, n)
	}
	t.Logf("%-38s pair=%v (%q->%q) WOULD SAVE=%v", name, ok, o, n, saved)
}

func TestClaudeCheck(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	paul := "So it can have my model will be right underneath it."
	run(t, "A Paul exact, arrow keys", paul, 20, 3, "tto")
	run(t, "B Paul exact, mouse click (no arrows)", paul, 0, 3, "tto")
	run(t, "C mouse, sentence ends 4-letter word", "We tested the new driver with the docs.", 0, 5, "rivers")
	run(t, "D real end-of-text fix kuda->cuda", "I installed kuda", 0, 4, "cuda")
	run(t, "E end fix of common word count->ut", "the count", 0, 5, "ut")
}
```
