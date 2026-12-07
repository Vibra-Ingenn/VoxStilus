//go:build windows

package main

import (
	"log"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"
)

var (
	user32HookDLL           = syscall.NewLazyDLL("user32.dll")
	kernel32HookDLL         = syscall.NewLazyDLL("kernel32.dll")
	procSetWindowsHookExW   = user32HookDLL.NewProc("SetWindowsHookExW")
	procCallNextHookEx      = user32HookDLL.NewProc("CallNextHookEx")
	procUnhookWindowsHookEx = user32HookDLL.NewProc("UnhookWindowsHookEx")
	procGetMessageW         = user32HookDLL.NewProc("GetMessageW")
	procPostThreadMessageW  = user32HookDLL.NewProc("PostThreadMessageW")
	procGetCurrentThreadId  = kernel32HookDLL.NewProc("GetCurrentThreadId")
)

const (
	whKeyboardLL  = 13
	wmKeyDown     = 0x0100
	wmKeyUp       = 0x0101
	wmSysKeyDown  = 0x0104
	wmSysKeyUp    = 0x0105
	wmQuit        = 0x0012
	llkhfInjected = 0x00000010
)

type kbdLLHookStruct struct {
	VkCode      uint32
	ScanCode    uint32
	Flags       uint32
	Time        uint32
	DwExtraInfo uintptr
}

type winPoint struct {
	X int32
	Y int32
}

type winMsg struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      winPoint
}

var userBrokePasteContext atomic.Bool

func consumeUserBrokeContext() bool {
	return userBrokePasteContext.Swap(false)
}

var winKeyNameMap = map[string]uint32{
	"KEY_RIGHTCTRL":  0xA3, // VK_RCONTROL (default on Windows)
	"KEY_LEFTCTRL":   0xA2, // VK_LCONTROL
	"KEY_RIGHTALT":   0xA5, // VK_RMENU
	"KEY_LEFTALT":    0xA4, // VK_LMENU
	"KEY_LEFTSHIFT":  0xA0, // VK_LSHIFT
	"KEY_RIGHTSHIFT": 0xA1, // VK_RSHIFT
	"KEY_CAPSLOCK":   0x14, // VK_CAPITAL
	"KEY_SCROLLLOCK": 0x91, // VK_SCROLL
	"KEY_PAUSE":      0x13, // VK_PAUSE
	"KEY_RIGHTMETA":  0x5C, // VK_RWIN
	"KEY_COMPOSE":    0x5D, // VK_APPS
	"KEY_F13":        0x7C,
	"KEY_F14":        0x7D,
	"KEY_F15":        0x7E,
}

func resolveWinVKCode(name string) uint32 {
	norm := strings.ToUpper(strings.TrimSpace(name))
	if !strings.HasPrefix(norm, "KEY_") {
		norm = "KEY_" + norm
	}
	if vk, ok := winKeyNameMap[norm]; ok {
		return vk
	}
	return 0xA3 // VK_RCONTROL
}

// vkToEvdevCode maps Windows Virtual-Key codes to Linux evdev keycodes so EditTracker.OnEvdevKey works identically.
var vkToEvdevCode = map[uint32]uint16{
	0x1B: 1,  // VK_ESCAPE
	0x08: 14, // VK_BACK
	0x09: 15, // VK_TAB
	0x0D: 28, // VK_RETURN
	0x10: 42, // VK_SHIFT
	0xA0: 42, // VK_LSHIFT
	0xA1: 54, // VK_RSHIFT
	0x20: 57, // VK_SPACE
	'1': 2, '2': 3, '3': 4, '4': 5, '5': 6, '6': 7, '7': 8, '8': 9, '9': 10, '0': 11,
	0xBD: 12, // '-'
	0xBB: 13, // '='
	'Q': 16, 'W': 17, 'E': 18, 'R': 19, 'T': 20, 'Y': 21, 'U': 22, 'I': 23, 'O': 24, 'P': 25,
	'A': 30, 'S': 31, 'D': 32, 'F': 33, 'G': 34, 'H': 35, 'J': 36, 'K': 37, 'L': 38,
	0xBA: 39, // ';'
	0xDE: 40, // '\''
	'Z': 44, 'X': 45, 'C': 46, 'V': 47, 'B': 48, 'N': 49, 'M': 50,
	0xBC: 51, // ','
	0xBE: 52, // '.'
	0xBF: 53, // '/'
}

type hookKeyEvent struct {
	vk   uint32
	down bool
}

type KeyListener struct {
	targetVK    uint32
	triggerMode string
	onPress     func()
	onRelease   func()

	mu        sync.Mutex
	held      bool
	toggledOn bool
	events    chan hookKeyEvent
}

var activeKeyListener atomic.Pointer[KeyListener]

func NewKeyListener(keyName, triggerMode string, onPress, onRelease func()) *KeyListener {
	mode := "hold"
	if triggerMode == "toggle" {
		mode = "toggle"
	}
	return &KeyListener{
		targetVK:    resolveWinVKCode(keyName),
		triggerMode: mode,
		onPress:     onPress,
		onRelease:   onRelease,
		events:      make(chan hookKeyEvent, 256),
	}
}

func (k *KeyListener) isRecording() bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.held || k.toggledOn
}

var llKeyboardHookCallback = syscall.NewCallback(func(nCode int, wParam uintptr, lParam uintptr) uintptr {
	if nCode >= 0 && lParam != 0 {
		info := (*kbdLLHookStruct)(unsafe.Pointer(lParam))
		if info.Flags&llkhfInjected == 0 {
			isDown := wParam == wmKeyDown || wParam == wmSysKeyDown
			isUp := wParam == wmKeyUp || wParam == wmSysKeyUp
			if isDown || isUp {
				if kl := activeKeyListener.Load(); kl != nil {
					select {
					case kl.events <- hookKeyEvent{vk: info.VkCode, down: isDown}:
					default:
					}
				}
			}
		}
	}
	ret, _, _ := procCallNextHookEx.Call(0, uintptr(nCode), wParam, lParam)
	return ret
})

func (k *KeyListener) Run(stopCh <-chan struct{}) {
	activeKeyListener.Store(k)
	defer activeKeyListener.Store(nil)

	go k.processEvents(stopCh)

	hookDone := make(chan struct{})
	var hookThreadID atomic.Uint32

	go func() {
		defer close(hookDone)
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		tid, _, _ := procGetCurrentThreadId.Call()
		hookThreadID.Store(uint32(tid))

		hHook, _, err := procSetWindowsHookExW.Call(whKeyboardLL, llKeyboardHookCallback, 0, 0)
		if hHook == 0 {
			log.Printf("[INPUT] SetWindowsHookExW(WH_KEYBOARD_LL) failed: %v", err)
			return
		}
		log.Printf("[INPUT] low-level keyboard hook active (target VK=0x%02X mode=%s)", k.targetVK, k.triggerMode)
		defer procUnhookWindowsHookEx.Call(hHook)

		var msg winMsg
		for {
			ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
			if int32(ret) <= 0 {
				break
			}
		}
	}()

	<-stopCh
	if tid := hookThreadID.Load(); tid != 0 {
		_, _, _ = procPostThreadMessageW.Call(uintptr(tid), wmQuit, 0, 0)
	}
	<-hookDone
}

func (k *KeyListener) processEvents(stopCh <-chan struct{}) {
	for {
		select {
		case <-stopCh:
			return
		case ev := <-k.events:
			if ev.vk == k.targetVK {
				val := int32(0)
				if ev.down {
					val = 1
				}
				k.handleKey(val)
				continue
			}
			if !k.isRecording() {
				if evCode, ok := vkToEvdevCode[ev.vk]; ok {
					val := int32(0)
					if ev.down {
						val = 1
						switch evCode {
						case 1, 14, 15, 28, 57, 96:
							userBrokePasteContext.Store(true)
						}
					}
					globalEditTracker.OnEvdevKey(evCode, val)
				}
			}
		}
	}
}

func (k *KeyListener) handleKey(val int32) {
	k.mu.Lock()
	if k.triggerMode == "toggle" {
		if val != 1 {
			k.mu.Unlock()
			return
		}
		k.toggledOn = !k.toggledOn
		start := k.toggledOn
		k.mu.Unlock()
		if start {
			k.onPress()
		} else {
			k.onRelease()
		}
		return
	}

	if val == 1 && !k.held {
		k.held = true
		k.mu.Unlock()
		k.onPress()
	} else if val == 0 && k.held {
		k.held = false
		k.mu.Unlock()
		k.onRelease()
	} else {
		k.mu.Unlock()
	}
}
