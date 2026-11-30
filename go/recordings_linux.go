//go:build linux

package main

import (
	"os"
	"path/filepath"
)

func dataHomeDir() string {
	base := os.Getenv("XDG_DATA_HOME")
	if base == "" {
		home, _ := os.UserHomeDir()
		base = filepath.Join(home, ".local", "share")
	}
	return filepath.Join(base, "voxstilus")
}
