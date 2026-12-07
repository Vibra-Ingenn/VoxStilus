//go:build windows

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

func findWhisperServerBin() (string, string) {
	candidates := []string{
		filepath.Join(windowsAppDataDir(), "bin", "whisper-server.exe"),
		filepath.Join(windowsAppDataDir(), "bin", "server.exe"),
	}
	if exePath, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exePath)
		candidates = append(candidates,
			filepath.Join(exeDir, "whisper-server.exe"),
			filepath.Join(exeDir, "bin", "whisper-server.exe"),
		)
	}
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c, filepath.Dir(c)
		}
	}
	if p, err := exec.LookPath("whisper-server.exe"); err == nil {
		return p, filepath.Dir(p)
	}
	if p, err := exec.LookPath("whisper-server"); err == nil {
		return p, filepath.Dir(p)
	}
	return "", ""
}

func configureWhisperCmd(cmd *exec.Cmd, binDir string) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if binDir != "" {
		env := os.Environ()
		env = append(env, "PATH="+binDir+";"+os.Getenv("PATH"))
		cmd.Env = env
	}
}
