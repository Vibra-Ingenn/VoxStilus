//go:build windows

package main

import (
	_ "embed"
	"encoding/binary"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"unsafe"
)

//go:embed voxstilus.ico
var embeddedIconICO []byte

var (
	user32TrayDLL    = syscall.NewLazyDLL("user32.dll")
	shell32TrayDLL   = syscall.NewLazyDLL("shell32.dll")
	kernel32TrayDLL  = syscall.NewLazyDLL("kernel32.dll")
	advapi32TrayDLL  = syscall.NewLazyDLL("advapi32.dll")

	procRegisterClassExW     = user32TrayDLL.NewProc("RegisterClassExW")
	procCreateWindowExW      = user32TrayDLL.NewProc("CreateWindowExW")
	procDefWindowProcW       = user32TrayDLL.NewProc("DefWindowProcW")
	procDestroyWindow        = user32TrayDLL.NewProc("DestroyWindow")
	procTranslateMessage     = user32TrayDLL.NewProc("TranslateMessage")
	procDispatchMessageW     = user32TrayDLL.NewProc("DispatchMessageW")
	procPostQuitMessage      = user32TrayDLL.NewProc("PostQuitMessage")
	procCreatePopupMenu      = user32TrayDLL.NewProc("CreatePopupMenu")
	procAppendMenuW          = user32TrayDLL.NewProc("AppendMenuW")
	procTrackPopupMenu       = user32TrayDLL.NewProc("TrackPopupMenu")
	procDestroyMenu          = user32TrayDLL.NewProc("DestroyMenu")
	procGetCursorPos         = user32TrayDLL.NewProc("GetCursorPos")
	procSetForegroundWindow  = user32TrayDLL.NewProc("SetForegroundWindow")
	procPostMessageW         = user32TrayDLL.NewProc("PostMessageW")
	procCreateIconFromResEx  = user32TrayDLL.NewProc("CreateIconFromResourceEx")
	procDestroyIcon          = user32TrayDLL.NewProc("DestroyIcon")
	procShellNotifyIconW     = shell32TrayDLL.NewProc("Shell_NotifyIconW")
	procGetModuleHandleW     = kernel32TrayDLL.NewProc("GetModuleHandleW")
	procCreateMutexW         = kernel32TrayDLL.NewProc("CreateMutexW")
	procRegCreateKeyExW      = advapi32TrayDLL.NewProc("RegCreateKeyExW")
	procRegOpenKeyExW        = advapi32TrayDLL.NewProc("RegOpenKeyExW")
	procRegQueryValueExW     = advapi32TrayDLL.NewProc("RegQueryValueExW")
	procRegSetValueExW       = advapi32TrayDLL.NewProc("RegSetValueExW")
	procRegDeleteValueW      = advapi32TrayDLL.NewProc("RegDeleteValueW")
	procRegCloseKey          = advapi32TrayDLL.NewProc("RegCloseKey")
)

const (
	wmDestroy     = 0x0002
	wmCommand     = 0x0111
	wmUser        = 0x0400
	wmTrayIcon    = wmUser + 1
	wmLButtonDbl  = 0x0203
	wmRButtonUp   = 0x0205
	nimAdd        = 0x00000000
	nimModify     = 0x00000001
	nimDelete     = 0x00000002
	nifMessage    = 0x00000001
	nifIcon       = 0x00000002
	nifTip        = 0x00000004
	nifInfo       = 0x00000010
	niifInfo      = 0x00000001
	mfString      = 0x00000000
	mfSeparator   = 0x00000800
	mfChecked     = 0x00000008
	tpmRightAlign = 0x0008
	tpmBottomAln  = 0x0020

	cmdOpenSettings = 1001
	cmdOpenTrain    = 1002
	cmdToggleStart  = 1003
	cmdQuitApp      = 1004

	hkeyCurrentUser = uintptr(0x80000001)
	regRunSubkey    = `Software\Microsoft\Windows\CurrentVersion\Run`
	regRunValueName = "VoxStilus"
	keyRead         = 0x20019
	keySetValue     = 0x0002
	regSZ           = 1
)

type wndClassExW struct {
	CbSize        uint32
	Style         uint32
	LpfnWndProc   uintptr
	CbClsExtra    int32
	CbWndExtra    int32
	HInstance     uintptr
	HIcon         uintptr
	HCursor       uintptr
	HbrBackground uintptr
	LpszMenuName  *uint16
	LpszClassName *uint16
	HIconSm       uintptr
}

type notifyIconDataW struct {
	CbSize           uint32
	Hwnd             uintptr
	UID              uint32
	UFlags           uint32
	UCallbackMessage uint32
	HIcon            uintptr
	SzTip            [128]uint16
	DwState          uint32
	DwStateMask      uint32
	SzInfo           [256]uint16
	UVersionOrTime   uint32
	SzInfoTitle      [64]uint16
	DwInfoFlags      uint32
}

var (
	trayMu          sync.Mutex
	trayHwnd        uintptr
	trayQuitFunc    func()
	singleInstMutex uintptr
)

func ensureSingleInstance() bool {
	name, _ := syscall.UTF16PtrFromString(`Local\VoxStilusSingleInstanceMutex`)
	h, _, err := procCreateMutexW.Call(0, 1, uintptr(unsafe.Pointer(name)))
	const errAlreadyExists = 183
	if errno, ok := err.(syscall.Errno); ok && errno == errAlreadyExists {
		if h != 0 {
			_, _, _ = procCloseHandleAudio.Call(h)
		}
		_ = openBrowserURL("http://127.0.0.1:18081/", false)
		return false
	}
	singleInstMutex = h
	return true
}

func getTrayHwnd() uintptr {
	trayMu.Lock()
	defer trayMu.Unlock()
	return trayHwnd
}

func initPlatformInput() {
	appDir := windowsAppDataDir()
	if err := os.MkdirAll(appDir, 0o755); err == nil {
		if f, err := os.OpenFile(filepath.Join(appDir, "voxstilus.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644); err == nil {
			log.SetOutput(f)
		}
	}
	log.Printf("[INPUT] Windows Win32 SendInput + clipboard ready")
}

func closePlatformInput() {}

func listMicSources() []string {
	return listWindowsMicSources()
}

func openBrowserURL(targetURL string, _ bool) error {
	cmd := exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", targetURL)
	return cmd.Start()
}

func restartBackgroundService() {}

func isAutoStartEnabled() bool {
	subkey, _ := syscall.UTF16PtrFromString(regRunSubkey)
	valName, _ := syscall.UTF16PtrFromString(regRunValueName)
	var hKey uintptr
	ret, _, _ := procRegOpenKeyExW.Call(hkeyCurrentUser, uintptr(unsafe.Pointer(subkey)), 0, keyRead, uintptr(unsafe.Pointer(&hKey)))
	if ret != 0 {
		return false
	}
	defer procRegCloseKey.Call(hKey)
	var typ uint32
	var sz uint32
	ret, _, _ = procRegQueryValueExW.Call(hKey, uintptr(unsafe.Pointer(valName)), 0, uintptr(unsafe.Pointer(&typ)), 0, uintptr(unsafe.Pointer(&sz)))
	return ret == 0 && sz > 0
}

func setAutoStartEnabled(enabled bool) error {
	subkey, _ := syscall.UTF16PtrFromString(regRunSubkey)
	valName, _ := syscall.UTF16PtrFromString(regRunValueName)
	var hKey uintptr
	ret, _, _ := procRegCreateKeyExW.Call(hkeyCurrentUser, uintptr(unsafe.Pointer(subkey)), 0, 0, 0, keySetValue|keyRead, 0, uintptr(unsafe.Pointer(&hKey)), 0)
	if ret != 0 {
		return fmt.Errorf("RegCreateKeyExW failed: %d", ret)
	}
	defer procRegCloseKey.Call(hKey)

	if !enabled {
		ret, _, _ = procRegDeleteValueW.Call(hKey, uintptr(unsafe.Pointer(valName)))
		if ret != 0 && ret != 2 { // 2 = ERROR_FILE_NOT_FOUND
			return fmt.Errorf("RegDeleteValueW failed: %d", ret)
		}
		return nil
	}
	exePath, err := os.Executable()
	if err != nil {
		return err
	}
	quoted := `"` + exePath + `"`
	u16, err := syscall.UTF16FromString(quoted)
	if err != nil {
		return err
	}
	ret, _, _ = procRegSetValueExW.Call(
		hKey,
		uintptr(unsafe.Pointer(valName)),
		0,
		regSZ,
		uintptr(unsafe.Pointer(&u16[0])),
		uintptr(len(u16)*2),
	)
	if ret != 0 {
		return fmt.Errorf("RegSetValueExW failed: %d", ret)
	}
	return nil
}

func syncAutoStartWithConfig(cfg Config) {
	if _, err := os.Stat(configFilePath()); os.IsNotExist(err) {
		// First launch on Windows: enable Start at Sign-in by default.
		if err := setAutoStartEnabled(true); err != nil {
			log.Printf("[AUTOSTART] note: %v", err)
		} else {
			log.Printf("[AUTOSTART] enabled at Windows sign-in (HKCU Run)")
		}
		return
	}
	_ = cfg
}

func loadEmbeddedTrayIcon() uintptr {
	if len(embeddedIconICO) < 22 {
		return 0
	}
	count := int(binary.LittleEndian.Uint16(embeddedIconICO[4:6]))
	if count == 0 || len(embeddedIconICO) < 6+count*16 {
		return 0
	}
	bestOff, bestLen := 0, 0
	bestScore := -1
	for i := 0; i < count; i++ {
		entry := embeddedIconICO[6+i*16 : 6+(i+1)*16]
		w := int(entry[0])
		if w == 0 {
			w = 256
		}
		sz := int(binary.LittleEndian.Uint32(entry[8:12]))
		off := int(binary.LittleEndian.Uint32(entry[12:16]))
		if off+sz > len(embeddedIconICO) {
			continue
		}
		score := w
		if w == 32 {
			score = 1000
		} else if w == 48 {
			score = 900
		} else if w == 16 {
			score = 800
		}
		if score > bestScore {
			bestScore = score
			bestOff = off
			bestLen = sz
		}
	}
	if bestLen == 0 {
		return 0
	}
	hIcon, _, _ := procCreateIconFromResEx.Call(
		uintptr(unsafe.Pointer(&embeddedIconICO[bestOff])),
		uintptr(bestLen),
		1,
		0x00030000,
		32,
		32,
		0,
	)
	return hIcon
}

func copyUTF16Fixed(dst []uint16, s string) {
	u16, err := syscall.UTF16FromString(s)
	if err != nil {
		return
	}
	n := len(u16)
	if n > len(dst) {
		n = len(dst)
	}
	copy(dst[:n], u16[:n])
	if len(dst) > 0 {
		dst[len(dst)-1] = 0
	}
}

func showTrayBalloon(title, body string) {
	trayMu.Lock()
	hwnd := trayHwnd
	trayMu.Unlock()
	if hwnd == 0 {
		return
	}
	var nid notifyIconDataW
	nid.CbSize = uint32(unsafe.Sizeof(nid))
	nid.Hwnd = hwnd
	nid.UID = 1
	nid.UFlags = nifInfo
	nid.DwInfoFlags = niifInfo
	copyUTF16Fixed(nid.SzInfoTitle[:], title)
	copyUTF16Fixed(nid.SzInfo[:], body)
	_, _, _ = procShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&nid)))
}

func showTrayContextMenu(hwnd uintptr) {
	hMenu, _, _ := procCreatePopupMenu.Call()
	if hMenu == 0 {
		return
	}
	defer procDestroyMenu.Call(hMenu)

	openLbl, _ := syscall.UTF16PtrFromString("Open Settings (127.0.0.1:18081)")
	trainLbl, _ := syscall.UTF16PtrFromString("Train My Voice")
	autoLbl, _ := syscall.UTF16PtrFromString("Start at Sign-in")
	quitLbl, _ := syscall.UTF16PtrFromString("Quit VoxStilus")

	autoFlags := uintptr(mfString)
	if isAutoStartEnabled() {
		autoFlags |= mfChecked
	}

	_, _, _ = procAppendMenuW.Call(hMenu, mfString, cmdOpenSettings, uintptr(unsafe.Pointer(openLbl)))
	_, _, _ = procAppendMenuW.Call(hMenu, mfString, cmdOpenTrain, uintptr(unsafe.Pointer(trainLbl)))
	_, _, _ = procAppendMenuW.Call(hMenu, autoFlags, cmdToggleStart, uintptr(unsafe.Pointer(autoLbl)))
	_, _, _ = procAppendMenuW.Call(hMenu, mfSeparator, 0, 0)
	_, _, _ = procAppendMenuW.Call(hMenu, mfString, cmdQuitApp, uintptr(unsafe.Pointer(quitLbl)))

	var pt winPoint
	_, _, _ = procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	_, _, _ = procSetForegroundWindow.Call(hwnd)
	_, _, _ = procTrackPopupMenu.Call(hMenu, tpmRightAlign|tpmBottomAln, uintptr(pt.X), uintptr(pt.Y), 0, hwnd, 0)
	_, _, _ = procPostMessageW.Call(hwnd, 0, 0, 0)
}

var trayWndProc = syscall.NewCallback(func(hwnd uintptr, msg uint32, wParam uintptr, lParam uintptr) uintptr {
	switch msg {
	case wmTrayIcon:
		switch lParam {
		case wmLButtonDbl:
			_ = openBrowserURL("http://127.0.0.1:18081/", false)
		case wmRButtonUp:
			showTrayContextMenu(hwnd)
		}
		return 0
	case wmCommand:
		cmdID := uint32(wParam & 0xFFFF)
		switch cmdID {
		case cmdOpenSettings:
			_ = openBrowserURL("http://127.0.0.1:18081/", false)
		case cmdOpenTrain:
			_ = openBrowserURL("http://127.0.0.1:18081/?tab=train", false)
		case cmdToggleStart:
			next := !isAutoStartEnabled()
			if err := setAutoStartEnabled(next); err != nil {
				log.Printf("[AUTOSTART] toggle failed: %v", err)
			}
		case cmdQuitApp:
			trayMu.Lock()
			q := trayQuitFunc
			trayMu.Unlock()
			if q != nil {
				q()
			}
		}
		return 0
	case wmDestroy:
		_, _, _ = procPostQuitMessage.Call(0)
		return 0
	}
	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
	return ret
})

func startTray(stopCh <-chan struct{}, onQuit func()) {
	trayMu.Lock()
	trayQuitFunc = onQuit
	trayMu.Unlock()

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	hInst, _, _ := procGetModuleHandleW.Call(0)
	clsName, _ := syscall.UTF16PtrFromString("VoxStilusTrayWindow")
	wndName, _ := syscall.UTF16PtrFromString("VoxStilus")

	wc := wndClassExW{
		CbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
		LpfnWndProc:   trayWndProc,
		HInstance:     hInst,
		LpszClassName: clsName,
	}
	_, _, _ = procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

	hwnd, _, err := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(clsName)),
		uintptr(unsafe.Pointer(wndName)),
		0, 0, 0, 0, 0,
		0, 0, hInst, 0,
	)
	if hwnd == 0 {
		log.Printf("[TRAY] CreateWindowExW failed: %v", err)
		return
	}

	trayMu.Lock()
	trayHwnd = hwnd
	trayMu.Unlock()

	hIcon := loadEmbeddedTrayIcon()
	var nid notifyIconDataW
	nid.CbSize = uint32(unsafe.Sizeof(nid))
	nid.Hwnd = hwnd
	nid.UID = 1
	nid.UFlags = nifMessage | nifTip
	if hIcon != 0 {
		nid.UFlags |= nifIcon
		nid.HIcon = hIcon
	}
	nid.UCallbackMessage = wmTrayIcon
	copyUTF16Fixed(nid.SzTip[:], "VoxStilus — Talk-n' Type (127.0.0.1:18081)")
	_, _, _ = procShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&nid)))
	log.Printf("[TRAY] system tray icon active")

	go func() {
		<-stopCh
		_, _, _ = procPostMessageW.Call(hwnd, wmDestroy, 0, 0)
	}()

	startLiveOverlay(stopCh)

	var msg winMsg
	for {
		ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(ret) <= 0 {
			break
		}
		_, _, _ = procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		_, _, _ = procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}

	_, _, _ = procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&nid)))
	if hIcon != 0 {
		_, _, _ = procDestroyIcon.Call(hIcon)
	}
	_, _, _ = procDestroyWindow.Call(hwnd)
	trayMu.Lock()
	trayHwnd = 0
	trayMu.Unlock()
}
