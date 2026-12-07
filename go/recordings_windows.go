//go:build windows

package main

func dataHomeDir() string {
	return windowsAppDataDir()
}
