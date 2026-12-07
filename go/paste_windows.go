//go:build windows

package main

import (
	"fmt"
	"log"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"
)

var (
	user32PasteDLL              = syscall.NewLazyDLL("user32.dll")
	kernel32PasteDLL            = syscall.NewLazyDLL("kernel32.dll")
	procGetForegroundWindow     = user32PasteDLL.NewProc("GetForegroundWindow")
	procGetWindowThreadProcess  = user32PasteDLL.NewProc("GetWindowThreadProcessId")
	procOpenClipboard           = user32PasteDLL.NewProc("OpenClipboard")
	procCloseClipboard          = user32PasteDLL.NewProc("CloseClipboard")
	procEmptyClipboard          = user32PasteDLL.NewProc("EmptyClipboard")
	procEnumClipboardFormats    = user32PasteDLL.NewProc("EnumClipboardFormats")
	procGetClipboardData        = user32PasteDLL.NewProc("GetClipboardData")
	procSetClipboardData        = user32PasteDLL.NewProc("SetClipboardData")
	procGetClipboardSeqNum      = user32PasteDLL.NewProc("GetClipboardSequenceNumber")
	procSendInput               = user32PasteDLL.NewProc("SendInput")
	procOpenProcess             = kernel32PasteDLL.NewProc("OpenProcess")
	procQueryFullProcessImageW  = kernel32PasteDLL.NewProc("QueryFullProcessImageNameW")
	procCloseHandlePaste        = kernel32PasteDLL.NewProc("CloseHandle")
	procGlobalAlloc             = kernel32PasteDLL.NewProc("GlobalAlloc")
	procGlobalFree              = kernel32PasteDLL.NewProc("GlobalFree")
	procGlobalLock              = kernel32PasteDLL.NewProc("GlobalLock")
	procGlobalUnlock            = kernel32PasteDLL.NewProc("GlobalUnlock")
	procGlobalSize              = kernel32PasteDLL.NewProc("GlobalSize")
)

const (
	cfUnicodeText                    = 13
	cfBitmap                         = 2
	cfMetaFilePict                   = 3
	cfPalette                        = 9
	cfEnhMetaFile                    = 14
	gmemMoveable                     = 0x0002
	processQueryLimitedInformation   = 0x1000
	inputKeyboard                    = 1
	keyeventfKeyUp                   = 0x0002
	vkBack                           = 0x08
	vkControl                        = 0x11
	vkV                              = 0x56
)

// winInputKeyboard matches Win32 INPUT struct on 64-bit Windows (40 bytes).
type winInputKeyboard struct {
	Type uint32
	_    uint32
	Vk   uint16
	Scan uint16
	Flag uint32
	Time uint32
	_    uint32
	Info uintptr
	_    [8]byte
}

type winClipboardFormatSnapshot struct {
	Format uint32
	Data   []byte
}

func focusedAppID() string {
	hwnd, _, _ := procGetForegroundWindow.Call()
	if hwnd == 0 {
		return ""
	}
	var pid uint32
	_, _, _ = procGetWindowThreadProcess.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	if pid == 0 {
		return ""
	}
	hProc, _, _ := procOpenProcess.Call(processQueryLimitedInformation, 0, uintptr(pid))
	if hProc == 0 {
		return ""
	}
	defer procCloseHandlePaste.Call(hProc)

	var buf [512]uint16
	size := uint32(len(buf))
	ret, _, _ := procQueryFullProcessImageW.Call(hProc, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)))
	if ret == 0 || size == 0 {
		return ""
	}
	fullPath := syscall.UTF16ToString(buf[:size])
	return strings.ToLower(filepath.Base(fullPath))
}

func isTerminalFocused() bool {
	return isTerminalAppID(focusedAppID())
}

func openClipboardWithRetry() bool {
	hwnd := getTrayHwnd()
	for i := 0; i < 20; i++ {
		ret, _, _ := procOpenClipboard.Call(hwnd)
		if ret != 0 {
			return true
		}
		time.Sleep(15 * time.Millisecond)
	}
	return false
}

func isGDIHandleClipboardFormat(fmtID uint32) bool {
	switch fmtID {
	case cfBitmap, cfMetaFilePict, cfPalette, cfEnhMetaFile:
		return true
	}
	return false
}

func snapshotWindowsClipboardLocked() []winClipboardFormatSnapshot {
	var snaps []winClipboardFormatSnapshot
	var fmtID uint32
	for {
		next, _, _ := procEnumClipboardFormats.Call(uintptr(fmtID))
		fmtID = uint32(next)
		if fmtID == 0 {
			break
		}
		if isGDIHandleClipboardFormat(fmtID) {
			// Skip GDI object handles; CF_DIB / CF_DIBV5 / PNG are HGLOBAL memory blocks and Windows synthesizes CF_BITMAP from CF_DIB.
			continue
		}
		hData, _, _ := procGetClipboardData.Call(uintptr(fmtID))
		if hData == 0 {
			continue
		}
		sz, _, _ := procGlobalSize.Call(hData)
		if sz == 0 || sz > 64*1024*1024 {
			continue
		}
		ptr, _, _ := procGlobalLock.Call(hData)
		if ptr == 0 {
			continue
		}
		raw := unsafe.Slice((*byte)(unsafe.Pointer(ptr)), int(sz))
		buf := make([]byte, int(sz))
		copy(buf, raw)
		_, _, _ = procGlobalUnlock.Call(hData)
		snaps = append(snaps, winClipboardFormatSnapshot{Format: fmtID, Data: buf})
	}
	return snaps
}

func restoreWindowsClipboardLocked(snaps []winClipboardFormatSnapshot) {
	if len(snaps) == 0 {
		return
	}
	_, _, _ = procEmptyClipboard.Call()
	for _, s := range snaps {
		if len(s.Data) == 0 {
			continue
		}
		hMem, _, _ := procGlobalAlloc.Call(gmemMoveable, uintptr(len(s.Data)))
		if hMem == 0 {
			continue
		}
		ptr, _, _ := procGlobalLock.Call(hMem)
		if ptr == 0 {
			_, _, _ = procGlobalFree.Call(hMem)
			continue
		}
		dst := unsafe.Slice((*byte)(unsafe.Pointer(ptr)), len(s.Data))
		copy(dst, s.Data)
		_, _, _ = procGlobalUnlock.Call(hMem)
		ret, _, _ := procSetClipboardData.Call(uintptr(s.Format), hMem)
		if ret == 0 {
			_, _, _ = procGlobalFree.Call(hMem)
		}
	}
}

func setWindowsClipboardUnicodeLocked(text string) error {
	// Normalize lone LF to CRLF for classic Windows controls while keeping modern editors happy.
	norm := strings.ReplaceAll(text, "\r\n", "\n")
	norm = strings.ReplaceAll(norm, "\n", "\r\n")
	u16 := utf16.Encode([]rune(norm + "\x00"))
	byteLen := len(u16) * 2

	if emptyRet, _, emptyErr := procEmptyClipboard.Call(); emptyRet == 0 {
		return fmt.Errorf("EmptyClipboard failed: %w", emptyErr)
	}
	hMem, _, err := procGlobalAlloc.Call(gmemMoveable, uintptr(byteLen))
	if hMem == 0 {
		return fmt.Errorf("GlobalAlloc failed: %w", err)
	}
	ptr, _, err := procGlobalLock.Call(hMem)
	if ptr == 0 {
		_, _, _ = procGlobalFree.Call(hMem)
		return fmt.Errorf("GlobalLock failed: %w", err)
	}
	dst := unsafe.Slice((*uint16)(unsafe.Pointer(ptr)), len(u16))
	copy(dst, u16)
	_, _, _ = procGlobalUnlock.Call(hMem)

	ret, _, err := procSetClipboardData.Call(cfUnicodeText, hMem)
	if ret == 0 {
		_, _, _ = procGlobalFree.Call(hMem)
		return fmt.Errorf("SetClipboardData failed: %w", err)
	}
	return nil
}

func emitCtrlVPaste() error {
	inputs := [4]winInputKeyboard{
		{Type: inputKeyboard, Vk: vkControl, Flag: 0},
		{Type: inputKeyboard, Vk: vkV, Flag: 0},
		{Type: inputKeyboard, Vk: vkV, Flag: keyeventfKeyUp},
		{Type: inputKeyboard, Vk: vkControl, Flag: keyeventfKeyUp},
	}
	sent, _, err := procSendInput.Call(
		uintptr(len(inputs)),
		uintptr(unsafe.Pointer(&inputs[0])),
		unsafe.Sizeof(inputs[0]),
	)
	if sent != uintptr(len(inputs)) {
		return fmt.Errorf("SendInput Ctrl+V sent %d/%d events: %w", sent, len(inputs), err)
	}
	return nil
}

func sendBackspaces(n int) error {
	if n <= 0 {
		return nil
	}
	inputs := make([]winInputKeyboard, 0, n*2)
	for i := 0; i < n; i++ {
		inputs = append(inputs,
			winInputKeyboard{Type: inputKeyboard, Vk: vkBack, Flag: 0},
			winInputKeyboard{Type: inputKeyboard, Vk: vkBack, Flag: keyeventfKeyUp},
		)
	}
	sent, _, err := procSendInput.Call(
		uintptr(len(inputs)),
		uintptr(unsafe.Pointer(&inputs[0])),
		unsafe.Sizeof(inputs[0]),
	)
	if sent != uintptr(len(inputs)) {
		return fmt.Errorf("SendInput backspace sent %d/%d events: %w", sent, len(inputs), err)
	}
	return nil
}

var (
	winStashMu        sync.Mutex
	winStashedClip    []winClipboardFormatSnapshot
	winHasStashedClip bool
	winTempClipSeq    uint32
)

func getClipboardSeq() uint32 {
	r, _, _ := procGetClipboardSeqNum.Call()
	return uint32(r)
}

func cloneWinSnapshots(in []winClipboardFormatSnapshot) []winClipboardFormatSnapshot {
	if len(in) == 0 {
		return nil
	}
	out := make([]winClipboardFormatSnapshot, len(in))
	for i, s := range in {
		out[i] = winClipboardFormatSnapshot{Format: s.Format, Data: append([]byte(nil), s.Data...)}
	}
	return out
}

func atomicPasteWithPreserve(text string, preserve bool) error {
	if text == "" {
		return nil
	}
	pasteMu.Lock()
	defer pasteMu.Unlock()

	myGen := clipGen.Add(1)

	runtime.LockOSThread()
	if !openClipboardWithRetry() {
		runtime.UnlockOSThread()
		return fmt.Errorf("OpenClipboard failed")
	}
	var saved []winClipboardFormatSnapshot
	if preserve {
		curSeq := getClipboardSeq()
		winStashMu.Lock()
		reusable := winHasStashedClip && winTempClipSeq != 0 && curSeq == winTempClipSeq
		if reusable {
			saved = cloneWinSnapshots(winStashedClip)
			winStashMu.Unlock()
		} else {
			winStashMu.Unlock()
			saved = snapshotWindowsClipboardLocked()
			winStashMu.Lock()
			if len(saved) > 0 {
				winStashedClip = cloneWinSnapshots(saved)
				winHasStashedClip = true
			} else {
				winStashedClip = nil
				winHasStashedClip = false
			}
			winStashMu.Unlock()
		}
	}
	setErr := setWindowsClipboardUnicodeLocked(text)
	_, _, _ = procCloseClipboard.Call()
	ourSeq := getClipboardSeq()
	runtime.UnlockOSThread()
	if setErr != nil {
		return setErr
	}

	if preserve {
		winStashMu.Lock()
		winTempClipSeq = ourSeq
		winStashMu.Unlock()
	}

	time.Sleep(25 * time.Millisecond)
	if err := emitCtrlVPaste(); err != nil {
		return err
	}

	if preserve && len(saved) > 0 {
		go func(gen uint64, seq uint32, snaps []winClipboardFormatSnapshot) {
			time.Sleep(280 * time.Millisecond)
			if clipGen.Load() != gen {
				return
			}
			pasteMu.Lock()
			defer pasteMu.Unlock()
			if clipGen.Load() != gen {
				return
			}
			// If the user copied something new in the meantime, do not overwrite it.
			if seq != 0 && getClipboardSeq() != seq {
				winStashMu.Lock()
				if clipGen.Load() == gen {
					winStashedClip = nil
					winHasStashedClip = false
					winTempClipSeq = 0
				}
				winStashMu.Unlock()
				return
			}
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			if !openClipboardWithRetry() {
				log.Printf("[CLIPBOARD] restore OpenClipboard failed")
				return
			}
			restoreWindowsClipboardLocked(snaps)
			_, _, _ = procCloseClipboard.Call()
			winStashMu.Lock()
			if clipGen.Load() == gen {
				winStashedClip = nil
				winHasStashedClip = false
				winTempClipSeq = 0
			}
			winStashMu.Unlock()
		}(myGen, ourSeq, saved)
	}
	return nil
}
