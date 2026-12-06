package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"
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
			// ZCOSMIC_TOPLEVEL_HANDLE_V1_STATE_ACTIVATED = 2 (little-endian uint32: 2, 0, 0, 0)
			if b0 == "2" && b1 == "0" && b2 == "0" && b3 == "0" {
				if extID, ok := cosToExt[cosID]; ok {
					return extToApp[extID]
				}
			}
		}
	}
	return ""
}

func niriFocusedAppID() (string, bool) {
	if os.Getenv("NIRI_SOCKET") == "" && !strings.Contains(strings.ToLower(os.Getenv("XDG_CURRENT_DESKTOP")), "niri") {
		return "", false
	}
	niriPath, err := exec.LookPath("niri")
	if err != nil {
		return "", false
	}
	tryQuery := func(sock string) (string, bool) {
		cmd := exec.Command(niriPath, "msg", "-j", "focused-window")
		if sock != "" {
			cmd.Env = append(os.Environ(), "NIRI_SOCKET="+sock)
		}
		out, err := cmd.Output()
		if err != nil {
			return "", false
		}
		var win struct {
			AppID string `json:"app_id"`
		}
		_ = json.Unmarshal(out, &win)
		return win.AppID, true
	}
	if appID, ok := tryQuery(os.Getenv("NIRI_SOCKET")); ok {
		return appID, true
	}
	// NIRI_SOCKET may be stale after compositor restart; discover newest live socket.
	rt := os.Getenv("XDG_RUNTIME_DIR")
	if rt == "" {
		rt = fmt.Sprintf("/run/user/%d", os.Getuid())
	}
	matches, _ := filepath.Glob(filepath.Join(rt, "niri.*.sock"))
	var newest string
	var newestMod time.Time
	for _, m := range matches {
		if info, err := os.Stat(m); err == nil {
			if newest == "" || info.ModTime().After(newestMod) {
				newest = m
				newestMod = info.ModTime()
			}
		}
	}
	if newest != "" {
		if appID, ok := tryQuery(newest); ok {
			_ = os.Setenv("NIRI_SOCKET", newest)
			return appID, true
		}
	}
	return "", false
}

func focusedAppID() string {
	// 1. Niri compositor (when NIRI_SOCKET is active or niri msg succeeds)
	if appID, handled := niriFocusedAppID(); handled {
		return appID
	}

	// 2. Hyprland compositor
	if os.Getenv("HYPRLAND_INSTANCE_SIGNATURE") != "" || strings.Contains(strings.ToLower(os.Getenv("XDG_CURRENT_DESKTOP")), "hyprland") {
		if hyprPath, err := exec.LookPath("hyprctl"); err == nil {
			if out, err := exec.Command(hyprPath, "activewindow", "-j").Output(); err == nil {
				var win struct {
					Class        string `json:"class"`
					InitialClass string `json:"initialClass"`
				}
				if json.Unmarshal(out, &win) == nil {
					if win.Class != "" {
						return win.Class
					}
					if win.InitialClass != "" {
						return win.InitialClass
					}
				}
			}
		}
	}

	// 3. COSMIC compositor (via cosmic-toplevel + WAYLAND_DEBUG zcosmic_toplevel_info_v1 inspection)
	if strings.Contains(strings.ToLower(os.Getenv("XDG_CURRENT_DESKTOP")), "cosmic") {
		const cosmicToplevelBin = "/usr/lib/pop-launcher/plugins/cosmic_toplevel/cosmic-toplevel"
		if _, err := os.Stat(cosmicToplevelBin); err == nil {
			cmd := exec.Command(cosmicToplevelBin)
			cmd.Env = append(os.Environ(), "WAYLAND_DEBUG=1")
			var out bytes.Buffer
			cmd.Stdout = &out
			cmd.Stderr = &out
			if stdin, err := cmd.StdinPipe(); err == nil {
				if err := cmd.Start(); err == nil {
					time.Sleep(35 * time.Millisecond)
					_, _ = io.WriteString(stdin, "{\"Search\":\"\"}\n")
					time.Sleep(35 * time.Millisecond)
					_, _ = io.WriteString(stdin, "\"Exit\"\n")
					_ = stdin.Close()
					done := make(chan error, 1)
					go func() { done <- cmd.Wait() }()
					select {
					case <-done:
					case <-time.After(150 * time.Millisecond):
						if cmd.Process != nil {
							_ = cmd.Process.Kill()
						}
					}
					if appID := parseCosmicActiveAppID(out.String()); appID != "" {
						return appID
					}
				}
			}
		}
	}

	// 4. KDE KWin fallback (kdotool)
	if path, err := exec.LookPath("kdotool"); err == nil {
		if idOut, err := exec.Command(path, "getactivewindow").Output(); err == nil {
			winID := strings.TrimSpace(string(idOut))
			if winID != "" {
				if clsOut, err := exec.Command(path, "getwindowclassname", winID).Output(); err == nil {
					return strings.TrimSpace(string(clsOut))
				}
			}
		}
	}
	return ""
}

// isTerminalFocused checks env override or Wayland window class (COSMIC, Niri, KDE) when available.
func isTerminalFocused() bool {
	if os.Getenv("VOXSTILUS_TERMINAL") == "1" {
		return true
	}
	return isTerminalAppID(focusedAppID())
}

func ensureWaylandEnv() {
	if os.Getenv("WAYLAND_DISPLAY") != "" {
		return
	}
	runtimeDir := os.Getenv("XDG_RUNTIME_DIR")
	if runtimeDir == "" {
		runtimeDir = fmt.Sprintf("/run/user/%d", os.Getuid())
		_ = os.Setenv("XDG_RUNTIME_DIR", runtimeDir)
	}
	matches, _ := filepath.Glob(filepath.Join(runtimeDir, "wayland-*"))
	for _, m := range matches {
		if !strings.HasSuffix(m, ".lock") {
			_ = os.Setenv("WAYLAND_DISPLAY", filepath.Base(m))
			return
		}
	}
}

func ydotoolCmd(ydoPath string, args ...string) *exec.Cmd {
	cmd := exec.Command(ydoPath, args...)
	if os.Getenv("YDOTOOL_SOCKET") == "" {
		sock := fmt.Sprintf("/run/user/%d/.ydotool_socket", os.Getuid())
		if _, err := os.Stat(sock); err == nil {
			cmd.Env = append(os.Environ(), "YDOTOOL_SOCKET="+sock)
		}
	}
	return cmd
}

var (
	pasteMu        sync.Mutex
	clipGen        atomic.Uint64
	stashMu        sync.Mutex
	stashedClip    []ClipboardEntry
	hasStashedClip bool
)

func cloneClipEntries(in []ClipboardEntry) []ClipboardEntry {
	if len(in) == 0 {
		return nil
	}
	out := make([]ClipboardEntry, len(in))
	for i, e := range in {
		out[i] = ClipboardEntry{Mime: e.Mime, Data: append([]byte(nil), e.Data...)}
	}
	return out
}

func pickPlainTextEntry(entries []ClipboardEntry) ([]byte, bool) {
	for _, want := range []string{"text/plain;charset=utf-8", "text/plain", "UTF8_STRING", "TEXT", "STRING"} {
		for _, e := range entries {
			if e.Mime == want {
				return e.Data, true
			}
		}
	}
	return nil, false
}

func cancelPendingClipboardRestore() {
	clipGen.Add(1)
}

func emitPasteKeystroke(terminal bool) error {
	if err := globalUInput.SendPaste(terminal); err == nil {
		return nil
	} else {
		log.Printf("[PASTE] direct /dev/uinput failed (%v), trying fallbacks", err)
	}

	var ydoErr error
	if ydoPath, err := exec.LookPath("ydotool"); err == nil {
		// Linux input keycodes: 29=LEFTCTRL, 42=LEFTSHIFT, 47=V. Always release modifiers (:0).
		var args []string
		if terminal {
			args = []string{"key", "--key-delay=12", "29:1", "42:1", "47:1", "47:0", "42:0", "29:0"}
		} else {
			args = []string{"key", "--key-delay=12", "29:1", "47:1", "47:0", "29:0"}
		}
		if err := ydotoolCmd(ydoPath, args...).Run(); err == nil {
			return nil
		} else {
			ydoErr = err
			log.Printf("ydotool paste failed (%v), falling back to wtype", err)
		}
	}

	if wtypePath, err := exec.LookPath("wtype"); err == nil {
		var args []string
		if terminal {
			args = []string{"-M", "ctrl", "-M", "shift", "-k", "v", "-m", "shift", "-m", "ctrl"}
		} else {
			args = []string{"-M", "ctrl", "-k", "v", "-m", "ctrl"}
		}
		if err := exec.Command(wtypePath, args...).Run(); err != nil {
			return fmt.Errorf("wtype paste failed: %w (ydotool err: %v)", err, ydoErr)
		}
		return nil
	}

	if ydoErr != nil {
		return fmt.Errorf("ydotool paste failed: %w", ydoErr)
	}
	return fmt.Errorf("no uinput, ydotool, or wtype paste mechanism available")
}

// sendBackspaces is strictly used after stop when the user speaks a complete "scratch that" command.
func sendBackspaces(n int) error {
	if n <= 0 {
		return nil
	}
	ensureWaylandEnv()
	if err := globalUInput.SendBackspaces(n); err == nil {
		return nil
	}
	if ydoPath, err := exec.LookPath("ydotool"); err == nil {
		args := make([]string, 0, 2+n*2)
		args = append(args, "key", "--key-delay=2")
		for i := 0; i < n; i++ {
			args = append(args, "14:1", "14:0")
		}
		if err := ydotoolCmd(ydoPath, args...).Run(); err == nil {
			return nil
		}
	}
	if wtypePath, err := exec.LookPath("wtype"); err == nil {
		args := make([]string, 0, n*2)
		for i := 0; i < n; i++ {
			args = append(args, "-k", "BackSpace")
		}
		return exec.Command(wtypePath, args...).Run()
	}
	return fmt.Errorf("no uinput, ydotool, or wtype found")
}

func atomicPaste(text string) error {
	return atomicPasteWithPreserve(text, false)
}

// atomicPasteWithPreserve snapshots the user's current Wayland CLIPBOARD selection,
// sets & flushes the transcribed text cleanly over Wayland data-control (or wl-copy fallback),
// emits a single /dev/uinput paste keystroke, and restores the saved clipboard once the target reads it.
func atomicPasteWithPreserve(text string, preserve bool) error {
	if text == "" {
		return nil
	}
	ensureWaylandEnv()

	pasteMu.Lock()
	defer pasteMu.Unlock()

	myGen := clipGen.Add(1)

	// Allow Wayland compositor focus to settle on the target input box,
	// and detect terminal focus BEFORE writing clipboard so there is minimal delay before Ctrl+V.
	time.Sleep(25 * time.Millisecond)
	terminal := isTerminalFocused()

	var saved []ClipboardEntry
	var tempSrcID uint32
	usedWaylandProto := false

	if preserve {
		stashMu.Lock()
		reusable := hasStashedClip && globalClipboard.IsOwnTemporarySelection()
		if reusable {
			saved = cloneClipEntries(stashedClip)
			stashMu.Unlock()
		} else {
			stashMu.Unlock()
			if snap, err := globalClipboard.Snapshot(); err != nil {
				log.Printf("[CLIPBOARD] snapshot note: %v", err)
			} else {
				saved = snap
				stashMu.Lock()
				if len(snap) > 0 {
					stashedClip = cloneClipEntries(snap)
					hasStashedClip = true
				} else {
					stashedClip = nil
					hasStashedClip = false
				}
				stashMu.Unlock()
			}
		}
	}

	srcID, err := globalClipboard.SetTemporaryText(text)
	if err != nil {
		// Retry once in case the compositor socket closed and needed reconnect.
		srcID, err = globalClipboard.SetTemporaryText(text)
	}
	if err == nil {
		tempSrcID = srcID
		usedWaylandProto = true
	} else {
		log.Printf("[CLIPBOARD] wayland data-control unavailable (%v), falling back to wl-copy", err)
		copyCmd := exec.Command("wl-copy")
		copyCmd.Stdin = strings.NewReader(text)
		if copyErr := copyCmd.Run(); copyErr != nil {
			return fmt.Errorf("wl-copy failed: %w (data-control err: %v)", copyErr, err)
		}
		time.Sleep(50 * time.Millisecond)
	}

	if usedWaylandProto {
		// Give compositor, clipboard managers, and xwayland-satellite time to process the selection
		// before arming consumption and firing /dev/uinput Ctrl+V.
		time.Sleep(25 * time.Millisecond)
		if globalClipboard.WasCancelled(tempSrcID) {
			if retryID, retryErr := globalClipboard.SetTemporaryText(text); retryErr == nil {
				tempSrcID = retryID
				time.Sleep(15 * time.Millisecond)
			}
		}
		globalClipboard.ArmConsumption(tempSrcID)
	}

	if err := emitPasteKeystroke(terminal); err != nil {
		return err
	}

	if preserve && len(saved) > 0 {
		if usedWaylandProto {
			go func(gen uint64, src uint32, prev []ClipboardEntry) {
				consumed := globalClipboard.WaitConsumedAndSettled(src, 2500*time.Millisecond, 350*time.Millisecond, 1500*time.Millisecond)
				if !consumed {
					log.Printf("[CLIPBOARD] target did not read src=%d within 2.5s; restoring previous clipboard", src)
				}
				if clipGen.Load() != gen {
					return
				}
				if globalClipboard.WasCancelled(src) {
					// User or another app replaced clipboard during the paste window; do not overwrite it.
					stashMu.Lock()
					if clipGen.Load() == gen {
						stashedClip = nil
						hasStashedClip = false
					}
					stashMu.Unlock()
					return
				}
				if _, err := globalClipboard.SetEntries(prev); err != nil {
					log.Printf("[CLIPBOARD] restore failed: %v", err)
				} else {
					stashMu.Lock()
					if clipGen.Load() == gen {
						stashedClip = nil
						hasStashedClip = false
					}
					stashMu.Unlock()
				}
			}(myGen, tempSrcID, saved)
		} else {
			go func(gen uint64, prev []ClipboardEntry) {
				time.Sleep(1500 * time.Millisecond)
				if clipGen.Load() != gen {
					return
				}
				if plain, ok := pickPlainTextEntry(prev); ok {
					restoreCmd := exec.Command("wl-copy")
					restoreCmd.Stdin = bytes.NewReader(plain)
					if err := restoreCmd.Run(); err != nil {
						log.Printf("[CLIPBOARD] wl-copy restore failed: %v", err)
						return
					}
				}
				stashMu.Lock()
				if clipGen.Load() == gen {
					stashedClip = nil
					hasStashedClip = false
				}
				stashMu.Unlock()
			}(myGen, saved)
		}
	}
	return nil
}
