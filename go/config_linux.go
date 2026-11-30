//go:build linux

package main

import (
	"os"
	"path/filepath"
)

func configFilePath() string {
	base := os.Getenv("XDG_CONFIG_HOME")
	if base == "" {
		home, _ := os.UserHomeDir()
		base = filepath.Join(home, ".config")
	}
	newPath := filepath.Join(base, "voxstilus", "config.json")
	if _, err := os.Stat(newPath); os.IsNotExist(err) {
		legacyPath := filepath.Join(base, "talk-to-type", "config.json")
		if data, readErr := os.ReadFile(legacyPath); readErr == nil {
			if mkErr := os.MkdirAll(filepath.Dir(newPath), 0o755); mkErr == nil {
				_ = os.WriteFile(newPath, data, 0o644)
			}
		}
	}
	return newPath
}

func defaultWhisperModelPath() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local/share/vocalinux/models/whispercpp/ggml-small.en.bin")
}

func defaultHoldKey() string {
	return "KEY_RIGHTALT"
}

func defaultAutoDuckMedia() bool {
	return true
}

func defaultJanusURL() string {
	return "http://127.0.0.1:8080/v1/chat/completions"
}

func defaultCustomWordsPrompt() string {
	return "Adeptus Camini, adeptuscamini.com, Vibe Engine, Vibra-Ingenn, Janus, Terminus, Vox Vena, Vibecut, Composer, Cursor, Antigravity, Gemini, Claude, Grokbot, Kvantum, KDE Plasma, CachyOS, Gravity, Capricorn, WordPress, recipe."
}

func platformCalibrationPhrases() []string {
	return []string{
		"You're right about your Linux setup.",
		"I'm pushing VoxStilus to GitHub and the AUR.",
		"Running CUDA on Wayland with COSMIC and Niri.",
		"Check systemd and Wayland in the terminal.",
	}
}
