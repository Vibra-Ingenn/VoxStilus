package main

import (
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
)

var terminalKeywords = []string{
	"cosmicterm",
	"cosmic-term",
	"ghostty",
	"konsole",
	"kitty",
	"alacritty",
	"wezterm",
	"foot",
	"xterm",
	"terminator",
	"tilix",
	"ptyxis",
	"rio",
	"kgx",
	"gnome-console",
	"gnome-terminal",
	"xfce4-terminal",
	"mate-terminal",
	"blackbox",
	"warp",
	"contour",
	"windowsterminal",
	"conhost",
	"mintty",
	"powershell",
	"pwsh",
	"cmd.exe",
}

func isTerminalAppID(appID string) bool {
	cls := strings.ToLower(strings.TrimSpace(appID))
	if cls == "" {
		return false
	}
	for _, term := range terminalKeywords {
		if strings.Contains(cls, term) {
			return true
		}
	}
	return false
}

var (
	cosmicExtAppIDRe = regexp.MustCompile(`ext_foreign_toplevel_handle_v1@(\d+)\.app_id,\s*\(Some\("([^"]+)"\)\)`)
	cosmicMapRe      = regexp.MustCompile(`get_cosmic_toplevel\(zcosmic_toplevel_handle_v1@(\d+),\s*ext_foreign_toplevel_handle_v1@(\d+)\)`)
	cosmicStateRe    = regexp.MustCompile(`zcosmic_toplevel_handle_v1@(\d+)\.state,\s*\(\[([^\]]*)\]\)`)
)

func parseCosmicActiveAppID(debugLog string) string {
	extToApp := map[string]string{}
	for _, m := range cosmicExtAppIDRe.FindAllStringSubmatch(debugLog, -1) {
		extToApp[m[1]] = m[2]
	}
	cosToExt := map[string]string{}
	for _, m := range cosmicMapRe.FindAllStringSubmatch(debugLog, -1) {
		cosToExt[m[1]] = m[2]
	}
	for _, m := range cosmicStateRe.FindAllStringSubmatch(debugLog, -1) {
		cosID := m[1]
		rawBytes := strings.Split(m[2], ",")
		for i := 0; i+3 < len(rawBytes); i += 4 {
			b0 := strings.TrimSpace(rawBytes[i])
			b1 := strings.TrimSpace(rawBytes[i+1])
			b2 := strings.TrimSpace(rawBytes[i+2])
			b3 := strings.TrimSpace(rawBytes[i+3])
			if b0 == "2" && b1 == "0" && b2 == "0" && b3 == "0" {
				if extID, ok := cosToExt[cosID]; ok {
					return extToApp[extID]
				}
			}
		}
	}
	return ""
}

var (
	pasteMu sync.Mutex
	clipGen atomic.Uint64
)

func cancelPendingClipboardRestore() {
	clipGen.Add(1)
}

func atomicPaste(text string) error {
	return atomicPasteWithPreserve(text, false)
}
