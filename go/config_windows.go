//go:build windows

package main

import (
	"os"
	"path/filepath"
)

func windowsAppDataDir() string {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		home, _ := os.UserHomeDir()
		base = filepath.Join(home, "AppData", "Local")
	}
	return filepath.Join(base, "VoxStilus")
}

func configFilePath() string {
	return filepath.Join(windowsAppDataDir(), "config.json")
}

func defaultWhisperModelPath() string {
	if exePath, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exePath)
		for _, candidate := range []string{
			filepath.Join(exeDir, "models", "ggml-small.en.bin"),
			filepath.Join(exeDir, "ggml-small.en.bin"),
		} {
			if st, statErr := os.Stat(candidate); statErr == nil && !st.IsDir() {
				return candidate
			}
		}
	}
	return filepath.Join(windowsAppDataDir(), "models", "ggml-small.en.bin")
}

func defaultHoldKey() string {
	return "KEY_RIGHTCTRL"
}

func defaultAutoDuckMedia() bool {
	return false
}

func defaultJanusURL() string {
	return "http://127.0.0.1:8990/v1/chat/completions"
}

func defaultCustomWordsPrompt() string {
	return ""
}

func platformCalibrationPhrases() []string {
	return []string{
		"You're right about your Windows setup.",
		"I'm pushing VoxStilus to GitHub for Windows.",
		"Running local AI on Windows Terminal and PowerShell.",
		"Check Task Manager and PowerShell in the terminal.",
	}
}
