package main

import (
	"os"
	"strings"
	"testing"
)

func TestWebUIServeForProof(t *testing.T) {
	addr := os.Getenv("VOXSTILUS_PROOF_ADDR")
	if addr == "" {
		t.Skip("set VOXSTILUS_PROOF_ADDR to run")
	}
	if err := startWebUI(addr); err != nil {
		t.Fatal(err)
	}
}

func TestWebUIHouseStyle(t *testing.T) {
	required := []string{
		"--bg:#111112",
		"--bg-2:#161718",
		"--bg-hover:#232425",
		"--line:#272727",
		"--line-2:#2c2c2c",
		"--line-focus:#3a3a3a",
		"--text:#f7f8f8",
		"--text-2:#8a8f98",
		"--text-3:#62666d",
		"--ok:#27a644",
		"--warn:#f0bf00",
		"--bad:#eb5757",
		"button.primary { font-weight:600; }",
	}
	for _, want := range required {
		if !strings.Contains(webUIHTML, want) {
			t.Errorf("webUIHTML missing House Style token/rule %q", want)
		}
	}

	forbidden := []string{
		"#00f3ff",
		"%2300f3ff",
		"#ff0055",
		"#7170ff",
		"%237170ff",
		"--accent",
		"#e02020",
		"#e0a020",
		"border-bottom:2px solid",
		"background:var(--accent)",
	}
	for _, bad := range forbidden {
		if strings.Contains(webUIHTML, bad) {
			t.Errorf("webUIHTML still contains forbidden accent/neon/bar %q", bad)
		}
	}
}
