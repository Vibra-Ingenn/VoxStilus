//go:build windows

package main

import (
	"bytes"
	"testing"
	"unicode/utf16"
	"unsafe"
)

func TestWindowsKeyMappingAndDefaults(t *testing.T) {
	if resolveWinVKCode("KEY_RIGHTCTRL") != 0xA3 {
		t.Fatalf("expected VK_RCONTROL (0xA3) for KEY_RIGHTCTRL")
	}
	if resolveWinVKCode("RIGHTALT") != 0xA5 {
		t.Fatalf("expected VK_RMENU (0xA5) for RIGHTALT")
	}
	if defaultHoldKey() != "KEY_RIGHTCTRL" {
		t.Fatalf("expected default Windows hold key KEY_RIGHTCTRL, got %q", defaultHoldKey())
	}
	if defaultJanusURL() != "http://127.0.0.1:8990/v1/chat/completions" {
		t.Fatalf("unexpected default Windows Janus URL: %q", defaultJanusURL())
	}
	if sz := unsafe.Sizeof(winInputKeyboard{}); sz != 40 {
		t.Fatalf("expected 64-bit Win32 INPUT size 40 bytes, got %d", sz)
	}
	if !isTerminalAppID("windowsterminal.exe") || !isTerminalAppID("pwsh.exe") || !isTerminalAppID("cmd.exe") {
		t.Fatalf("expected Windows terminals to be recognized")
	}
}

func TestWindowsClipboardSnapshotSetAndRestore(t *testing.T) {
	if !openClipboardWithRetry() {
		t.Skip("OpenClipboard unavailable in current session")
	}
	orig := snapshotWindowsClipboardLocked()
	defer func() {
		if openClipboardWithRetry() {
			restoreWindowsClipboardLocked(orig)
			_, _, _ = procCloseClipboard.Call()
		}
	}()

	// 1. Seed clipboard with both Unicode text and a custom binary format (simulating DIB/PNG image bytes).
	const cfDIB = 8
	fakeDIB := []byte{40, 0, 0, 0, 2, 0, 0, 0, 2, 0, 0, 0, 1, 0, 24, 0, 0, 0, 0, 0, 16, 0, 0, 0}
	seedSnaps := []winClipboardFormatSnapshot{
		{Format: cfDIB, Data: fakeDIB},
	}
	restoreWindowsClipboardLocked(seedSnaps)
	// Also add CF_UNICODETEXT without emptying by snapshotting both together:
	u16 := utf16.Encode([]rune("OriginalClipboardText\x00"))
	u16Bytes := make([]byte, len(u16)*2)
	for i, v := range u16 {
		u16Bytes[i*2] = byte(v)
		u16Bytes[i*2+1] = byte(v >> 8)
	}
	seedSnaps = append(seedSnaps, winClipboardFormatSnapshot{Format: cfUnicodeText, Data: u16Bytes})
	restoreWindowsClipboardLocked(seedSnaps)

	// 2. Snapshot both text and DIB image format
	saved := snapshotWindowsClipboardLocked()
	if len(saved) < 2 {
		_, _, _ = procCloseClipboard.Call()
		t.Fatalf("expected at least 2 clipboard formats snapshotted, got %d", len(saved))
	}

	// 3. Overwrite with dictated text
	if err := setWindowsClipboardUnicodeLocked("Dictated sentence from VoxStilus"); err != nil {
		_, _, _ = procCloseClipboard.Call()
		t.Fatalf("setWindowsClipboardUnicodeLocked failed: %v", err)
	}

	// 4. Restore original multi-format clipboard (both text and DIB) and verify
	restoreWindowsClipboardLocked(saved)
	restored := snapshotWindowsClipboardLocked()
	_, _, _ = procCloseClipboard.Call()

	var foundText, foundDIB bool
	for _, s := range restored {
		if s.Format == cfUnicodeText && bytes.HasPrefix(s.Data, u16Bytes) {
			foundText = true
		}
		if s.Format == cfDIB && bytes.HasPrefix(s.Data, fakeDIB) {
			foundDIB = true
		}
	}
	if !foundText || !foundDIB {
		t.Fatalf("expected both text (%v) and DIB (%v) restored after paste", foundText, foundDIB)
	}
}
