//go:build linux

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func findWhisperServerBin() (string, string) {
	home, _ := os.UserHomeDir()
	unslothBin := filepath.Join(home, ".unsloth", "whisper.cpp", "build", "bin", "whisper-server")
	if st, err := os.Stat(unslothBin); err == nil && !st.IsDir() {
		cudaLib := filepath.Join(home, ".unsloth", "studio", "unsloth_studio", "lib", "python3.13", "site-packages", "nvidia", "cu13", "lib")
		ldParts := []string{filepath.Dir(unslothBin)}
		if _, err := os.Stat(cudaLib); err == nil {
			ldParts = append(ldParts, cudaLib)
		}
		if cur := os.Getenv("LD_LIBRARY_PATH"); cur != "" {
			ldParts = append(ldParts, cur)
		}
		return unslothBin, strings.Join(ldParts, ":")
	}
	if p, err := exec.LookPath("whisper-server"); err == nil {
		return p, os.Getenv("LD_LIBRARY_PATH")
	}
	return "", ""
}

func configureWhisperCmd(cmd *exec.Cmd, ldPath string) {
	env := os.Environ()
	if ldPath != "" {
		env = append(env, "LD_LIBRARY_PATH="+ldPath)
	}
	cmd.Env = env
}
