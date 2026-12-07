//go:build windows

package main

import (
	"runtime"
	"sync"
	"syscall"
	"unsafe"
)

var (
	user32OverlayDLL       = syscall.NewLazyDLL("user32.dll")
	gdi32OverlayDLL        = syscall.NewLazyDLL("gdi32.dll")
	procShowWindow         = user32OverlayDLL.NewProc("ShowWindow")
	procInvalidateRect     = user32OverlayDLL.NewProc("InvalidateRect")
	procBeginPaint         = user32OverlayDLL.NewProc("BeginPaint")
	procEndPaint           = user32OverlayDLL.NewProc("EndPaint")
	procTranslateMsgOvl    = user32OverlayDLL.NewProc("TranslateMessage")
	procDispatchMsgOvl     = user32OverlayDLL.NewProc("DispatchMessageW")
	procGetSystemMetrics   = user32OverlayDLL.NewProc("GetSystemMetrics")
	procSetWindowRgn       = user32OverlayDLL.NewProc("SetWindowRgn")
	procDrawTextW          = user32OverlayDLL.NewProc("DrawTextW")
	procFillRect           = user32OverlayDLL.NewProc("FillRect")
	procCreateSolidBrush   = gdi32OverlayDLL.NewProc("CreateSolidBrush")
	procCreatePen          = gdi32OverlayDLL.NewProc("CreatePen")
	procSelectObject       = gdi32OverlayDLL.NewProc("SelectObject")
	procDeleteObject       = gdi32OverlayDLL.NewProc("DeleteObject")
	procSetTextColor       = gdi32OverlayDLL.NewProc("SetTextColor")
	procSetBkMode          = gdi32OverlayDLL.NewProc("SetBkMode")
	procRoundRect          = gdi32OverlayDLL.NewProc("RoundRect")
	procEllipse            = gdi32OverlayDLL.NewProc("Ellipse")
	procCreateRoundRectRgn = gdi32OverlayDLL.NewProc("CreateRoundRectRgn")
	procCreateFontW        = gdi32OverlayDLL.NewProc("CreateFontW")
)

const (
	wsPopup           = 0x80000000
	wsExTopmost       = 0x00000008
	wsExToolWindow    = 0x00000080
	wsExTransparent   = 0x00000020
	wsExNoActivate    = 0x08000000
	swHide            = 0
	swShowNA          = 8
	wmPaint           = 0x000F
	wmEraseBkgnd      = 0x0014
	wmOverlayUpdate   = 0x0400 + 77
	smCxScreen        = 0
	smCyScreen        = 1
	psSolid           = 0
	transparentBk     = 1
	dtLeft            = 0x00000000
	dtWordBreak       = 0x00000010
	dtVCenter         = 0x00000004
	dtEndEllipsis     = 0x00008000
	dtNoPrefix        = 0x00000800
	overlayWidth      = 660
	overlayHeight     = 64
	overlayCorner     = 12
)

type winRect struct {
	Left   int32
	Top    int32
	Right  int32
	Bottom int32
}

type paintStruct struct {
	Hdc        uintptr
	FErase     int32
	RcPaint    winRect
	FRestore   int32
	FIncUpdate int32
	Rgb        [32]byte
}

type liveOverlay struct {
	mu    sync.Mutex
	hwnd  uintptr
	state string
	text  string
	hFont uintptr
}

var globalLiveOverlay = &liveOverlay{state: "idle"}

func (o *liveOverlay) OnPreview(state, text string) {
	o.mu.Lock()
	o.state = state
	o.text = text
	hwnd := o.hwnd
	o.mu.Unlock()

	if hwnd != 0 {
		_, _, _ = procPostMessageW.Call(hwnd, wmOverlayUpdate, 0, 0)
	}
}

func rgbColorRef(r, g, b byte) uintptr {
	return uintptr(uint32(r) | uint32(g)<<8 | uint32(b)<<16)
}

var overlayWndProc = syscall.NewCallback(func(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	switch msg {
	case wmOverlayUpdate:
		globalLiveOverlay.mu.Lock()
		st := globalLiveOverlay.state
		globalLiveOverlay.mu.Unlock()
		if st == "recording" || st == "transcribing" || st == "notice" {
			_, _, _ = procShowWindow.Call(hwnd, swShowNA)
			_, _, _ = procInvalidateRect.Call(hwnd, 0, 1)
		} else {
			_, _, _ = procShowWindow.Call(hwnd, swHide)
		}
		return 0
	case wmEraseBkgnd:
		return 1
	case wmPaint:
		var ps paintStruct
		hdc, _, _ := procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		if hdc != 0 {
			globalLiveOverlay.paint(hdc)
			_, _, _ = procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		}
		return 0
	case wmDestroy:
		_, _, _ = procPostQuitMessage.Call(0)
		return 0
	}
	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
	return ret
})

func (o *liveOverlay) paint(hdc uintptr) {
	o.mu.Lock()
	st := o.state
	txt := o.text
	hFont := o.hFont
	o.mu.Unlock()

	// House style: #0f1011 surface, #23252a border, #f7f8f8 text, #8a8f98 hint
	bgBrush, _, _ := procCreateSolidBrush.Call(rgbColorRef(0x0f, 0x10, 0x11))
	borderPen, _, _ := procCreatePen.Call(psSolid, 1, rgbColorRef(0x23, 0x25, 0x2a))
	oldBrush, _, _ := procSelectObject.Call(hdc, bgBrush)
	oldPen, _, _ := procSelectObject.Call(hdc, borderPen)
	_, _, _ = procRoundRect.Call(hdc, 0, 0, overlayWidth, overlayHeight, overlayCorner, overlayCorner)
	_, _, _ = procSelectObject.Call(hdc, oldBrush)
	_, _, _ = procSelectObject.Call(hdc, oldPen)
	_, _, _ = procDeleteObject.Call(bgBrush)
	_, _, _ = procDeleteObject.Call(borderPen)

	// Status dot on left
	dotColor := rgbColorRef(0xeb, 0x57, 0x57) // --bad red when recording
	if st == "transcribing" || st == "notice" {
		dotColor = rgbColorRef(0xf0, 0xbf, 0x00) // --warn yellow when transcribing or showing notice
	}
	dotBrush, _, _ := procCreateSolidBrush.Call(dotColor)
	dotPen, _, _ := procCreatePen.Call(psSolid, 1, dotColor)
	oldBrush, _, _ = procSelectObject.Call(hdc, dotBrush)
	oldPen, _, _ = procSelectObject.Call(hdc, dotPen)
	_, _, _ = procEllipse.Call(hdc, 18, 27, 28, 37)
	_, _, _ = procSelectObject.Call(hdc, oldBrush)
	_, _, _ = procSelectObject.Call(hdc, oldPen)
	_, _, _ = procDeleteObject.Call(dotBrush)
	_, _, _ = procDeleteObject.Call(dotPen)

	_, _, _ = procSetBkMode.Call(hdc, transparentBk)
	var oldFont uintptr
	if hFont != 0 {
		oldFont, _, _ = procSelectObject.Call(hdc, hFont)
	}

	display := txt
	if st == "transcribing" {
		display = "Transcribing..."
		_, _, _ = procSetTextColor.Call(hdc, rgbColorRef(0x8a, 0x8f, 0x98))
	} else if display == "" {
		display = "Listening — speak now..."
		_, _, _ = procSetTextColor.Call(hdc, rgbColorRef(0x8a, 0x8f, 0x98))
	} else {
		_, _, _ = procSetTextColor.Call(hdc, rgbColorRef(0xf7, 0xf8, 0xf8))
	}

	rc := winRect{Left: 40, Top: 10, Right: overlayWidth - 18, Bottom: overlayHeight - 10}
	u16, _ := syscall.UTF16FromString(display)
	if len(u16) > 1 {
		_, _, _ = procDrawTextW.Call(
			hdc,
			uintptr(unsafe.Pointer(&u16[0])),
			uintptr(len(u16)-1),
			uintptr(unsafe.Pointer(&rc)),
			dtLeft|dtWordBreak|dtEndEllipsis|dtNoPrefix,
		)
	}
	if oldFont != 0 {
		_, _, _ = procSelectObject.Call(hdc, oldFont)
	}
}

func startLiveOverlay(stopCh <-chan struct{}) {
	registerPreviewSink(globalLiveOverlay)

	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		hInst, _, _ := procGetModuleHandleW.Call(0)
		clsName, _ := syscall.UTF16PtrFromString("VoxStilusLiveOverlay")
		wndName, _ := syscall.UTF16PtrFromString("VoxStilus Live Preview")

		wc := wndClassExW{
			CbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
			LpfnWndProc:   overlayWndProc,
			HInstance:     hInst,
			LpszClassName: clsName,
		}
		_, _, _ = procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

		sw, _, _ := procGetSystemMetrics.Call(smCxScreen)
		sh, _, _ := procGetSystemMetrics.Call(smCyScreen)
		x := (int(sw) - overlayWidth) / 2
		if x < 0 {
			x = 20
		}
		y := int(sh) - overlayHeight - 86
		if y < 20 {
			y = 20
		}

		exStyle := uintptr(wsExTopmost | wsExToolWindow | wsExTransparent | wsExNoActivate)
		hwnd, _, _ := procCreateWindowExW.Call(
			exStyle,
			uintptr(unsafe.Pointer(clsName)),
			uintptr(unsafe.Pointer(wndName)),
			wsPopup,
			uintptr(x), uintptr(y),
			overlayWidth, overlayHeight,
			0, 0, hInst, 0,
		)
		if hwnd == 0 {
			return
		}

		rgn, _, _ := procCreateRoundRectRgn.Call(0, 0, overlayWidth+1, overlayHeight+1, overlayCorner, overlayCorner)
		if rgn != 0 {
			_, _, _ = procSetWindowRgn.Call(hwnd, rgn, 1)
		}

		fontFace, _ := syscall.UTF16PtrFromString("Segoe UI")
		hFont, _, _ := procCreateFontW.Call(
			^uintptr(17), // -18 px height
			0, 0, 0,
			500, // FW_MEDIUM
			0, 0, 0,
			1, // DEFAULT_CHARSET
			0, 0,
			5, // CLEARTYPE_QUALITY
			0,
			uintptr(unsafe.Pointer(fontFace)),
		)

		globalLiveOverlay.mu.Lock()
		globalLiveOverlay.hwnd = hwnd
		globalLiveOverlay.hFont = hFont
		globalLiveOverlay.mu.Unlock()

		go func() {
			<-stopCh
			_, _, _ = procPostMessageW.Call(hwnd, wmDestroy, 0, 0)
		}()

		var msg winMsg
		for {
			ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
			if int32(ret) <= 0 {
				break
			}
			_, _, _ = procTranslateMsgOvl.Call(uintptr(unsafe.Pointer(&msg)))
			_, _, _ = procDispatchMsgOvl.Call(uintptr(unsafe.Pointer(&msg)))
		}

		globalLiveOverlay.mu.Lock()
		globalLiveOverlay.hwnd = 0
		if globalLiveOverlay.hFont != 0 {
			_, _, _ = procDeleteObject.Call(globalLiveOverlay.hFont)
			globalLiveOverlay.hFont = 0
		}
		globalLiveOverlay.mu.Unlock()
		_, _, _ = procDestroyWindow.Call(hwnd)
	}()
}
