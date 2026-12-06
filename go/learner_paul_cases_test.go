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

func runPaulCase(t *testing.T, e *EditTracker, name, committed string, arrows int, click bool, backspaces int, typed string) bool {
	t.Helper()
	e.OnCommit(committed)
	if click {
		e.OnPointerClick()
	}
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
	t.Logf("%-42s pair=%v (%q->%q) WOULD SAVE=%v", name, ok, o, n, saved)
	return saved
}

func TestClaudeCheck(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	e := NewEditTracker(nil, 30*time.Second)
	paul := "So it can have my model will be right underneath it."

	if runPaulCase(t, e, "A Paul exact, arrow keys", paul, 20, false, 3, "tto") {
		t.Fatalf("Case A must NOT save")
	}
	if runPaulCase(t, e, "B Paul exact, mouse click", paul, 0, true, 3, "tto") {
		t.Fatalf("Case B (mouse click) must NOT save")
	}
	if runPaulCase(t, e, "B2 Paul exact, even without click event", paul, 0, false, 3, "tto") {
		t.Fatalf("Case B2 must NOT save")
	}
	if runPaulCase(t, e, "C mouse, sentence ends 4-letter word", "We tested the new driver with the docs.", 0, false, 5, "rivers") {
		t.Fatalf("Case C must NOT save")
	}
	if runPaulCase(t, e, "E end fix of common word count->ut", "the count", 0, false, 5, "ut") {
		t.Fatalf("Case E must NOT save")
	}

	// Case D: real end-of-text fix kuda->cuda must NOT save on 1st commit, and MUST save on 2nd commit.
	if runPaulCase(t, e, "D1 real fix kuda->cuda (1st commit)", "I installed kuda", 0, false, 4, "cuda") {
		t.Fatalf("Case D must NOT save on 1st commit")
	}
	if !runPaulCase(t, e, "D2 real fix kuda->cuda (2nd commit)", "I installed kuda", 0, false, 4, "cuda") {
		t.Fatalf("Case D MUST save on 2nd identical commit")
	}
}
