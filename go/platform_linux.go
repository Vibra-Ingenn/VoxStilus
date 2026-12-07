//go:build linux

package main

import (
	"log"
	"os"
	"os/exec"
	"strings"
)

func ensureSingleInstance() bool {
	return true
}

func initPlatformInput() {
	if err := globalUInput.Init(); err != nil {
		log.Printf("[INPUT] direct /dev/uinput note (%v); ydotool/wtype fallback active", err)
	} else {
		log.Printf("[INPUT] persistent /dev/uinput virtual keyboard ready")
	}
	if err := globalClipboard.EnsureConnected(); err != nil {
		log.Printf("[CLIPBOARD] wayland data-control note (%v); wl-copy fallback active", err)
	} else {
		log.Printf("[CLIPBOARD] pure-Go Wayland data-control service active")
	}
}

func closePlatformInput() {
	globalClipboard.Close()
	globalUInput.Close()
}

func listMicSources() []string {
	var sources []string
	if p, err := exec.LookPath("pactl"); err == nil {
		if out, err := exec.Command(p, "list", "short", "sources").Output(); err == nil {
			for _, line := range strings.Split(string(out), "\n") {
				fields := strings.Fields(line)
				if len(fields) >= 2 && !strings.Contains(fields[1], ".monitor") {
					sources = append(sources, fields[1])
				}
			}
		}
	}
	return sources
}

func startTray(stopCh <-chan struct{}, onQuit func()) {
	_, _ = stopCh, onQuit
}

func syncAutoStartWithConfig(cfg Config) {
	_ = cfg
}

func isAutoStartEnabled() bool {
	return false
}

func setAutoStartEnabled(enabled bool) error {
	_ = enabled
	return nil
}

func restartBackgroundService() {
	if exec.Command("systemctl", "--user", "restart", "voxstilus.service").Run() != nil {
		_ = exec.Command("systemctl", "--user", "restart", "talk-to-type.service").Run()
	}
}

func openBrowserURL(targetURL string, startedLocal bool) error {
	var cmd *exec.Cmd
	for _, browser := range []string{"brave-origin", "brave", "google-chrome-stable", "chromium", "chromium-browser"} {
		if p, err := exec.LookPath(browser); err == nil {
			cmd = exec.Command(p, "--app="+targetURL)
			cmd.Env = append(os.Environ(), "GSETTINGS_BACKEND=memory")
			break
		}
	}
	if cmd == nil {
		if p, err := exec.LookPath("xdg-open"); err == nil {
			cmd = exec.Command(p, targetURL)
		}
	}
	if cmd == nil {
		return os.ErrNotExist
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	if startedLocal {
		_ = cmd.Wait()
	}
	return nil
}
