//go:build windows

package wssplash

import (
	"fmt"
	"io"
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	splashClassName   = "WerkschaftStartupSplash"
	splashWindowTitle = "Werkschaft"

	splashWidthDIP  = 360
	splashHeightDIP = 108

	splashTimerID = 1
	splashTimerMS = 50

	dpiAwarenessContextPerMonitorAwareV2 = ^uintptr(3)

	csVRedraw    = 0x0001
	csHRedraw    = 0x0002
	csDropShadow = 0x00020000

	wsPopup        = 0x80000000
	wsExTopmost    = 0x00000008
	wsExToolWindow = 0x00000080
	wsExNoActivate = 0x08000000

	swShowNoActivate = 4
	swpNoZOrder      = 0x0004
	swpNoActivate    = 0x0010

	wmDestroy       = 0x0002
	wmPaint         = 0x000F
	wmQuit          = 0x0012
	wmEraseBkgnd    = 0x0014
	wmMouseActivate = 0x0021
	wmTimer         = 0x0113
	wmApp           = 0x8000
	wmSplashUpdate  = wmApp + 1
	wmSplashClose   = wmApp + 2

	pmRemove   = 0x0001
	qsAllInput = 0x04FF
	waitFailed = 0xFFFFFFFF

	maNoActivate = 3

	spiGetWorkArea = 0x0030

	dwmwaWindowCornerPreference = 33
	dwmwcpRound                 = 2

	idcArrow = 32512

	srccopy           = 0x00CC0020
	transparentBkMode = 1
	psSolid           = 0
	stockNullBrush    = 5
	stockNullPen      = 8

	dtLeft        = 0x00000000
	dtRight       = 0x00000002
	dtVCenter     = 0x00000004
	dtSingleLine  = 0x00000020
	dtNoPrefix    = 0x00000800
	dtEndEllipsis = 0x00008000

	fwNormal         = 400
	fwSemiBold       = 600
	defaultCharset   = 1
	outDefaultPrecis = 0
	clipDefault      = 0
	cleartypeQuality = 5
	defaultPitch     = 0
	ffSwiss          = 0x20
)

func rgb(r, g, b byte) uintptr {
	return uintptr(r) | uintptr(g)<<8 | uintptr(b)<<16
}

// Werkschaft dark tonal palette matching dashboard-style.md tokens.
var (
	colorCard    = rgb(0x1e, 0x20, 0x24) // --wb-card
	colorTrack   = rgb(0x2b, 0x2d, 0x32) // --wb-muted (subtle border & progress track)
	colorFg      = rgb(0xe7, 0xe7, 0xe4) // --wb-fg
	colorMutedFg = rgb(0xa2, 0xa6, 0xad) // --wb-muted-fg
	colorPrimary = rgb(0x7a, 0xa2, 0xff) // --wb-primary
	colorShimmer = rgb(0xa4, 0xc0, 0xff) // subtle highlight over --wb-primary
)

type wndClassExW struct {
	cbSize        uint32
	style         uint32
	lpfnWndProc   uintptr
	cbClsExtra    int32
	cbWndExtra    int32
	hInstance     uintptr
	hIcon         uintptr
	hCursor       uintptr
	hbrBackground uintptr
	lpszMenuName  *uint16
	lpszClassName *uint16
	hIconSm       uintptr
}

type point struct {
	x int32
	y int32
}

type rect struct {
	left   int32
	top    int32
	right  int32
	bottom int32
}

type winMsg struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      point
}

type paintStruct struct {
	hdc         uintptr
	fErase      int32
	rcPaint     rect
	fRestore    int32
	fIncUpdate  int32
	rgbReserved [32]byte
}

var (
	splashKernel32DLL = windows.NewLazySystemDLL("kernel32.dll")
	splashUser32DLL   = windows.NewLazySystemDLL("user32.dll")
	splashGdi32DLL    = windows.NewLazySystemDLL("gdi32.dll")
	splashDwmapiDLL   = windows.NewLazySystemDLL("dwmapi.dll")

	procGetModuleHandleW = splashKernel32DLL.NewProc("GetModuleHandleW")

	procSetProcessDpiAwarenessContext = splashUser32DLL.NewProc("SetProcessDpiAwarenessContext")
	procSetProcessDPIAware            = splashUser32DLL.NewProc("SetProcessDPIAware")
	procGetDpiForWindow               = splashUser32DLL.NewProc("GetDpiForWindow")
	procSystemParametersInfoW         = splashUser32DLL.NewProc("SystemParametersInfoW")
	procRegisterClassExW              = splashUser32DLL.NewProc("RegisterClassExW")
	procUnregisterClassW              = splashUser32DLL.NewProc("UnregisterClassW")
	procCreateWindowExW               = splashUser32DLL.NewProc("CreateWindowExW")
	procDestroyWindow                 = splashUser32DLL.NewProc("DestroyWindow")
	procSetWindowPos                  = splashUser32DLL.NewProc("SetWindowPos")
	procShowWindow                    = splashUser32DLL.NewProc("ShowWindow")
	procUpdateWindow                  = splashUser32DLL.NewProc("UpdateWindow")
	procInvalidateRect                = splashUser32DLL.NewProc("InvalidateRect")
	procPostMessageW              = splashUser32DLL.NewProc("PostMessageW")
	procPostQuitMessage           = splashUser32DLL.NewProc("PostQuitMessage")
	procGetMessageW               = splashUser32DLL.NewProc("GetMessageW")
	procPeekMessageW              = splashUser32DLL.NewProc("PeekMessageW")
	procMsgWaitForMultipleObjects = splashUser32DLL.NewProc("MsgWaitForMultipleObjects")
	procTranslateMessage          = splashUser32DLL.NewProc("TranslateMessage")
	procDispatchMessageW              = splashUser32DLL.NewProc("DispatchMessageW")
	procDefWindowProcW                = splashUser32DLL.NewProc("DefWindowProcW")
	procBeginPaint                    = splashUser32DLL.NewProc("BeginPaint")
	procEndPaint                      = splashUser32DLL.NewProc("EndPaint")
	procGetClientRect                 = splashUser32DLL.NewProc("GetClientRect")
	procFillRect                      = splashUser32DLL.NewProc("FillRect")
	procDrawTextW                     = splashUser32DLL.NewProc("DrawTextW")
	procSetTimer                      = splashUser32DLL.NewProc("SetTimer")
	procKillTimer                     = splashUser32DLL.NewProc("KillTimer")
	procLoadCursorW                   = splashUser32DLL.NewProc("LoadCursorW")

	procCreateCompatibleDC     = splashGdi32DLL.NewProc("CreateCompatibleDC")
	procCreateCompatibleBitmap = splashGdi32DLL.NewProc("CreateCompatibleBitmap")
	procSelectObject           = splashGdi32DLL.NewProc("SelectObject")
	procBitBlt                 = splashGdi32DLL.NewProc("BitBlt")
	procDeleteDC               = splashGdi32DLL.NewProc("DeleteDC")
	procDeleteObject           = splashGdi32DLL.NewProc("DeleteObject")
	procCreateSolidBrush       = splashGdi32DLL.NewProc("CreateSolidBrush")
	procCreatePen              = splashGdi32DLL.NewProc("CreatePen")
	procCreateFontW            = splashGdi32DLL.NewProc("CreateFontW")
	procSetBkMode              = splashGdi32DLL.NewProc("SetBkMode")
	procSetTextColor           = splashGdi32DLL.NewProc("SetTextColor")
	procRoundRect              = splashGdi32DLL.NewProc("RoundRect")
	procRectangle              = splashGdi32DLL.NewProc("Rectangle")
	procGetStockObject         = splashGdi32DLL.NewProc("GetStockObject")

	procDwmSetWindowAttribute = splashDwmapiDLL.NewProc("DwmSetWindowAttribute")
)

var (
	splashHandlesMu sync.RWMutex
	splashHandles   = make(map[uintptr]*win32Handle)
	wndProcOnce     sync.Once
	wndProcPtr      uintptr
)

// Main runs the pure-Go Win32 standalone startup splash helper, reading
// newline-delimited stage updates from r until ready or pipe EOF.
func Main(r io.Reader) int {
	if !osInteractiveSession() {
		return 0
	}
	enableDPIAwareness()
	_ = RunController(r, ControllerOptions{
		Grace:   DefaultGraceDelay,
		Session: &win32Session{},
		CanShow: osInteractiveSession,
	})
	return 0
}

func enableDPIAwareness() {
	if procSetProcessDpiAwarenessContext.Find() == nil {
		if r, _, _ := procSetProcessDpiAwarenessContext.Call(dpiAwarenessContextPerMonitorAwareV2); r != 0 {
			return
		}
	}
	if procSetProcessDPIAware.Find() == nil {
		_, _, _ = procSetProcessDPIAware.Call()
	}
}

type win32Session struct{}

func (s *win32Session) Start(initial Event) (SessionHandle, error) {
	h := &win32Handle{
		event: initial,
		done:  make(chan struct{}),
	}
	ready := make(chan error, 1)
	go h.runUI(ready)
	if err := <-ready; err != nil {
		<-h.done
		return nil, err
	}
	return h, nil
}

type win32Handle struct {
	mu         sync.Mutex
	hwnd       uintptr
	closeEvent windows.Handle
	event      Event
	closed     bool

	// UI-thread-only fields (accessed exclusively inside runUI / splashWndProc).
	dpi       uint32
	tick      int
	destroyed bool
	titleFont uintptr
	bodyFont  uintptr
	metaFont  uintptr

	done chan struct{}
}

func (h *win32Handle) isClosed() bool {
	h.mu.Lock()
	closed := h.closed
	h.mu.Unlock()
	return closed
}

func (h *win32Handle) Update(ev Event) {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	h.event = ev
	hwnd := h.hwnd
	h.mu.Unlock()
	if hwnd != 0 {
		_, _, _ = procPostMessageW.Call(hwnd, wmSplashUpdate, 0, 0)
	}
}

func (h *win32Handle) Close() {
	var hwnd uintptr
	closeWithFallback(closeFallbackOps{
		markClosed: func() (already bool, active bool) {
			h.mu.Lock()
			already = h.closed
			h.closed = true
			hwnd = h.hwnd
			// Signal the manual-reset kernel event while holding h.mu so runUI
			// cannot concurrently CloseHandle it; SetEvent never fails due to
			// Win32 message-queue saturation.
			if !already && h.closeEvent != 0 {
				_ = windows.SetEvent(h.closeEvent)
			}
			active = hwnd != 0
			h.mu.Unlock()
			return already, active
		},
		postClose: func() bool {
			if hwnd == 0 {
				return false
			}
			r, _, _ := procPostMessageW.Call(hwnd, wmSplashClose, 0, 0)
			return r != 0
		},
		done:        h.done,
		waitTimeout: defaultCloseWaitTimeout,
	})
}

func (h *win32Handle) runUI(ready chan<- error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(h.done)

	// Re-check desktop input status on the locked UI thread right before
	// creating/showing the window so a secure desktop switch during grace
	// never creates or displays a window on an inactive desktop.
	if !osInteractiveSession() {
		ready <- fmt.Errorf("non-interactive desktop")
		return
	}

	ev, evErr := windows.CreateEvent(nil, 1, 0, nil)
	if evErr == nil && ev != 0 {
		h.mu.Lock()
		h.closeEvent = ev
		alreadyClosed := h.closed
		h.mu.Unlock()
		defer func() {
			h.mu.Lock()
			toClose := h.closeEvent
			h.closeEvent = 0
			h.mu.Unlock()
			if toClose != 0 {
				_ = windows.CloseHandle(toClose)
			}
		}()
		if alreadyClosed {
			ready <- fmt.Errorf("splash closed before window creation")
			return
		}
	}

	hInstance, _, _ := procGetModuleHandleW.Call(0)
	className, err := windows.UTF16PtrFromString(splashClassName)
	if err != nil {
		ready <- err
		return
	}
	windowTitle, err := windows.UTF16PtrFromString(splashWindowTitle)
	if err != nil {
		ready <- err
		return
	}

	cursor, _, _ := procLoadCursorW.Call(0, idcArrow)
	wc := wndClassExW{
		cbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
		style:         csHRedraw | csVRedraw | csDropShadow,
		lpfnWndProc:   getSplashWndProc(),
		hInstance:     hInstance,
		hCursor:       cursor,
		lpszClassName: className,
	}
	atom, _, regErr := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	if atom == 0 {
		ready <- fmt.Errorf("RegisterClassExW: %w", regErr)
		return
	}
	defer procUnregisterClassW.Call(uintptr(unsafe.Pointer(className)), hInstance)

	hwnd, _, createErr := procCreateWindowExW.Call(
		wsExNoActivate|wsExToolWindow|wsExTopmost,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(windowTitle)),
		wsPopup,
		0, 0, splashWidthDIP, splashHeightDIP,
		0, 0, hInstance, 0,
	)
	runtime.KeepAlive(className)
	runtime.KeepAlive(windowTitle)
	if hwnd == 0 {
		ready <- fmt.Errorf("CreateWindowExW: %w", createErr)
		return
	}

	h.dpi = windowDPI(hwnd)
	h.titleFont = createUIFont(scaleDPI(15, h.dpi), fwSemiBold)
	h.bodyFont = createUIFont(scaleDPI(13, h.dpi), fwNormal)
	h.metaFont = createUIFont(scaleDPI(12, h.dpi), fwNormal)
	defer func() {
		if h.titleFont != 0 {
			_, _, _ = procDeleteObject.Call(h.titleFont)
		}
		if h.bodyFont != 0 {
			_, _, _ = procDeleteObject.Call(h.bodyFont)
		}
		if h.metaFont != 0 {
			_, _, _ = procDeleteObject.Call(h.metaFont)
		}
	}()

	width := scaleDPI(splashWidthDIP, h.dpi)
	height := scaleDPI(splashHeightDIP, h.dpi)
	x, y := centeredWorkAreaOrigin(width, height)
	_, _, _ = procSetWindowPos.Call(
		hwnd,
		0,
		uintptr(x),
		uintptr(y),
		uintptr(width),
		uintptr(height),
		swpNoZOrder|swpNoActivate,
	)

	applyRoundedCorners(hwnd)

	registerSplashHandle(hwnd, h)
	defer unregisterSplashHandle(hwnd)

	h.mu.Lock()
	h.hwnd = hwnd
	closedBeforeShow := h.closed
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		h.hwnd = 0
		h.mu.Unlock()
	}()

	if closedBeforeShow || !osInteractiveSession() {
		_, _, _ = procDestroyWindow.Call(hwnd)
		ready <- fmt.Errorf("splash suppressed before show")
		return
	}

	_, _, _ = procSetTimer.Call(hwnd, splashTimerID, splashTimerMS, 0)
	_, _, _ = procShowWindow.Call(hwnd, swShowNoActivate)
	_, _, _ = procUpdateWindow.Call(hwnd)

	ready <- nil

	useMsgWait := ev != 0 && procPeekMessageW.Find() == nil && procMsgWaitForMultipleObjects.Find() == nil
	var msg winMsg
	if useMsgWait {
		quit := false
		for !quit {
			for {
				ret, _, _ := procPeekMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0, pmRemove)
				if ret == 0 {
					break
				}
				if msg.message == wmQuit {
					quit = true
					break
				}
				_, _, _ = procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
				_, _, _ = procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
				if h.isClosed() && !h.destroyed {
					_, _, _ = procDestroyWindow.Call(hwnd)
				}
			}
			if quit {
				break
			}
			if h.isClosed() {
				if !h.destroyed {
					if r, _, _ := procDestroyWindow.Call(hwnd); r == 0 {
						h.destroyed = true
						break
					}
					continue
				}
				break
			}
			evHandle := ev
			waitRes, _, _ := procMsgWaitForMultipleObjects.Call(
				1,
				uintptr(unsafe.Pointer(&evHandle)),
				0,
				uintptr(windows.INFINITE),
				qsAllInput,
			)
			runtime.KeepAlive(&evHandle)
			if waitRes == waitFailed {
				break
			}
		}
	} else {
		for {
			if h.isClosed() && !h.destroyed {
				_, _, _ = procDestroyWindow.Call(hwnd)
				break
			}
			ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
			if ret == 0 || int32(ret) == -1 {
				break
			}
			_, _, _ = procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
			_, _, _ = procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
			if h.isClosed() && !h.destroyed {
				_, _, _ = procDestroyWindow.Call(hwnd)
			}
		}
	}
	if !h.destroyed {
		_, _, _ = procDestroyWindow.Call(hwnd)
	}
}

func getSplashWndProc() uintptr {
	wndProcOnce.Do(func() {
		wndProcPtr = syscall.NewCallback(splashWndProc)
	})
	return wndProcPtr
}

func registerSplashHandle(hwnd uintptr, h *win32Handle) {
	splashHandlesMu.Lock()
	splashHandles[hwnd] = h
	splashHandlesMu.Unlock()
}

func unregisterSplashHandle(hwnd uintptr) {
	splashHandlesMu.Lock()
	delete(splashHandles, hwnd)
	splashHandlesMu.Unlock()
}

func lookupSplashHandle(hwnd uintptr) *win32Handle {
	splashHandlesMu.RLock()
	h := splashHandles[hwnd]
	splashHandlesMu.RUnlock()
	return h
}

func splashWndProc(hwnd, msg, wParam, lParam uintptr) uintptr {
	switch msg {
	case wmMouseActivate:
		return maNoActivate
	case wmEraseBkgnd:
		return 1
	case wmTimer:
		if wParam == splashTimerID {
			if h := lookupSplashHandle(hwnd); h != nil {
				if h.isClosed() {
					_, _, _ = procDestroyWindow.Call(hwnd)
					return 0
				}
				h.tick++
			}
			_, _, _ = procInvalidateRect.Call(hwnd, 0, 0)
		}
		return 0
	case wmSplashUpdate:
		if h := lookupSplashHandle(hwnd); h != nil && h.isClosed() {
			_, _, _ = procDestroyWindow.Call(hwnd)
			return 0
		}
		_, _, _ = procInvalidateRect.Call(hwnd, 0, 0)
		return 0
	case wmSplashClose:
		_, _, _ = procDestroyWindow.Call(hwnd)
		return 0
	case wmPaint:
		if h := lookupSplashHandle(hwnd); h != nil {
			h.paint(hwnd)
			return 0
		}
	case wmDestroy:
		if h := lookupSplashHandle(hwnd); h != nil {
			h.destroyed = true
		}
		_, _, _ = procKillTimer.Call(hwnd, splashTimerID)
		_, _, _ = procPostQuitMessage.Call(0)
		return 0
	}
	ret, _, _ := procDefWindowProcW.Call(hwnd, msg, wParam, lParam)
	return ret
}

func (h *win32Handle) paint(hwnd uintptr) {
	var ps paintStruct
	hdc, _, _ := procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
	if hdc == 0 {
		return
	}
	defer procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))

	var rc rect
	if r, _, _ := procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc))); r == 0 {
		return
	}
	width := rc.right - rc.left
	height := rc.bottom - rc.top
	if width <= 0 || height <= 0 {
		return
	}

	memDC, _, _ := procCreateCompatibleDC.Call(hdc)
	if memDC == 0 {
		return
	}
	defer procDeleteDC.Call(memDC)

	memBmp, _, _ := procCreateCompatibleBitmap.Call(hdc, uintptr(width), uintptr(height))
	if memBmp == 0 {
		return
	}
	defer procDeleteObject.Call(memBmp)

	oldBmp, _, _ := procSelectObject.Call(memDC, memBmp)
	defer procSelectObject.Call(memDC, oldBmp)

	h.mu.Lock()
	ev := h.event
	h.mu.Unlock()

	h.drawCard(memDC, width, height, ev)

	_, _, _ = procBitBlt.Call(
		hdc, 0, 0, uintptr(width), uintptr(height),
		memDC, 0, 0, srccopy,
	)
}

func (h *win32Handle) drawCard(dc uintptr, width, height int32, ev Event) {
	dpi := h.dpi
	if dpi == 0 {
		dpi = 96
	}

	// Fill card background (#1e2024).
	cardBrush, _, _ := procCreateSolidBrush.Call(colorCard)
	if cardBrush != 0 {
		fullRect := rect{left: 0, top: 0, right: width, bottom: height}
		_, _, _ = procFillRect.Call(dc, uintptr(unsafe.Pointer(&fullRect)), cardBrush)
		_, _, _ = procDeleteObject.Call(cardBrush)
	}

	// Subtle 1px tonal rim (#2b2d32) around outer edge.
	borderPen, _, _ := procCreatePen.Call(psSolid, 1, colorTrack)
	if borderPen != 0 {
		nullBrush, _, _ := procGetStockObject.Call(stockNullBrush)
		oldPen, _, _ := procSelectObject.Call(dc, borderPen)
		oldBrush, _, _ := procSelectObject.Call(dc, nullBrush)
		_, _, _ = procRectangle.Call(dc, 0, 0, uintptr(width), uintptr(height))
		_, _, _ = procSelectObject.Call(dc, oldBrush)
		_, _, _ = procSelectObject.Call(dc, oldPen)
		_, _, _ = procDeleteObject.Call(borderPen)
	}

	_, _, _ = procSetBkMode.Call(dc, transparentBkMode)

	padX := scaleDPI(20, dpi)
	innerRight := width - padX

	// Title row: "Werkschaft" on left, optional "Step N of M" on right.
	topY := scaleDPI(18, dpi)
	topBottom := scaleDPI(40, dpi)
	titleRight := innerRight
	if ev.Seq > 0 && ev.Total > 0 {
		stepText := fmt.Sprintf("Step %d of %d", ev.Seq, ev.Total)
		stepLeft := innerRight - scaleDPI(110, dpi)
		if stepLeft < padX {
			stepLeft = padX
		}
		titleRight = stepLeft - scaleDPI(8, dpi)
		drawTextLine(dc, h.metaFont, colorMutedFg, stepText, rect{
			left:   stepLeft,
			top:    topY,
			right:  innerRight,
			bottom: topBottom,
		}, dtRight|dtVCenter|dtSingleLine|dtNoPrefix)
	}
	if titleRight > padX {
		drawTextLine(dc, h.titleFont, colorFg, splashWindowTitle, rect{
			left:   padX,
			top:    topY,
			right:  titleRight,
			bottom: topBottom,
		}, dtLeft|dtVCenter|dtSingleLine|dtNoPrefix|dtEndEllipsis)
	}

	// Live stage label row.
	drawTextLine(dc, h.bodyFont, colorMutedFg, LabelForStage(ev.Stage), rect{
		left:   padX,
		top:    scaleDPI(44, dpi),
		right:  innerRight,
		bottom: scaleDPI(66, dpi),
	}, dtLeft|dtVCenter|dtSingleLine|dtNoPrefix|dtEndEllipsis)

	// Rounded progress bar track + determinate fill + subtle shimmer.
	barLeft := padX
	barRight := innerRight
	barW := barRight - barLeft
	if barW <= 0 {
		return
	}
	barH := scaleDPI(6, dpi)
	if barH < 4 {
		barH = 4
	}
	barTop := scaleDPI(78, dpi)
	barBottom := barTop + barH
	drawRoundedPill(dc, barLeft, barTop, barRight, barBottom, barH, colorTrack)

	if ev.Seq > 0 && ev.Total > 0 {
		seq := ev.Seq
		if seq > ev.Total {
			seq = ev.Total
		}
		fillW := int32(int64(barW) * int64(seq) / int64(ev.Total))
		if fillW < barH {
			fillW = barH
		}
		if fillW > barW {
			fillW = barW
		}
		drawRoundedPill(dc, barLeft, barTop, barLeft+fillW, barBottom, barH, colorPrimary)

		if fillW >= barH*4 {
			shimmerW := fillW / 3
			minShimmer := barH * 2
			maxShimmer := scaleDPI(56, dpi)
			if shimmerW < minShimmer {
				shimmerW = minShimmer
			}
			if shimmerW > maxShimmer {
				shimmerW = maxShimmer
			}
			if shimmerW > fillW {
				shimmerW = fillW
			}
			if span := fillW - shimmerW; span > 0 {
				phase := h.tick % 40
				offset := int32(int64(span) * int64(phase) / 39)
				drawRoundedPill(dc, barLeft+offset, barTop, barLeft+offset+shimmerW, barBottom, barH, colorShimmer)
			}
		}
		return
	}

	// Indeterminate sliding shimmer before the first numbered stage arrives.
	segW := barW / 3
	if segW < barH*2 {
		segW = barH * 2
	}
	if segW > barW {
		segW = barW
	}
	span := barW - segW
	phase := h.tick % 40
	if phase > 20 {
		phase = 40 - phase
	}
	offset := int32(0)
	if span > 0 {
		offset = int32(int64(span) * int64(phase) / 20)
	}
	drawRoundedPill(dc, barLeft+offset, barTop, barLeft+offset+segW, barBottom, barH, colorPrimary)
}

func drawTextLine(dc, font, color uintptr, text string, bounds rect, flags uint32) {
	u16, err := windows.UTF16FromString(text)
	if err != nil || len(u16) <= 1 {
		return
	}
	var oldFont uintptr
	if font != 0 {
		oldFont, _, _ = procSelectObject.Call(dc, font)
	}
	_, _, _ = procSetTextColor.Call(dc, color)
	_, _, _ = procDrawTextW.Call(
		dc,
		uintptr(unsafe.Pointer(&u16[0])),
		uintptr(len(u16)-1),
		uintptr(unsafe.Pointer(&bounds)),
		uintptr(flags),
	)
	if font != 0 {
		_, _, _ = procSelectObject.Call(dc, oldFont)
	}
}

func drawRoundedPill(dc uintptr, left, top, right, bottom, diameter int32, fillColor uintptr) {
	if right <= left || bottom <= top {
		return
	}
	brush, _, _ := procCreateSolidBrush.Call(fillColor)
	if brush == 0 {
		return
	}
	defer procDeleteObject.Call(brush)

	nullPen, _, _ := procGetStockObject.Call(stockNullPen)
	oldBrush, _, _ := procSelectObject.Call(dc, brush)
	oldPen, _, _ := procSelectObject.Call(dc, nullPen)
	_, _, _ = procRoundRect.Call(
		dc,
		uintptr(left),
		uintptr(top),
		uintptr(right),
		uintptr(bottom),
		uintptr(diameter),
		uintptr(diameter),
	)
	_, _, _ = procSelectObject.Call(dc, oldPen)
	_, _, _ = procSelectObject.Call(dc, oldBrush)
}

func createUIFont(heightPx int32, weight int32) uintptr {
	face, err := windows.UTF16PtrFromString("Segoe UI")
	if err != nil {
		return 0
	}
	font, _, _ := procCreateFontW.Call(
		uintptr(-heightPx),
		0,
		0,
		0,
		uintptr(weight),
		0,
		0,
		0,
		defaultCharset,
		outDefaultPrecis,
		clipDefault,
		cleartypeQuality,
		defaultPitch|ffSwiss,
		uintptr(unsafe.Pointer(face)),
	)
	runtime.KeepAlive(face)
	return font
}

func windowDPI(hwnd uintptr) uint32 {
	if procGetDpiForWindow.Find() == nil {
		if dpi, _, _ := procGetDpiForWindow.Call(hwnd); dpi > 0 {
			return uint32(dpi)
		}
	}
	return 96
}

func scaleDPI(dip int32, dpi uint32) int32 {
	if dpi == 0 {
		dpi = 96
	}
	return int32((int64(dip)*int64(dpi) + 48) / 96)
}

func centeredWorkAreaOrigin(width, height int32) (int32, int32) {
	var wa rect
	if r, _, _ := procSystemParametersInfoW.Call(
		spiGetWorkArea,
		0,
		uintptr(unsafe.Pointer(&wa)),
		0,
	); r != 0 {
		x := wa.left + (wa.right-wa.left-width)/2
		y := wa.top + (wa.bottom-wa.top-height)/2
		return x, y
	}
	return 120, 120
}

func applyRoundedCorners(hwnd uintptr) {
	if procDwmSetWindowAttribute.Find() != nil {
		return
	}
	pref := uint32(dwmwcpRound)
	_, _, _ = procDwmSetWindowAttribute.Call(
		hwnd,
		dwmwaWindowCornerPreference,
		uintptr(unsafe.Pointer(&pref)),
		uintptr(uint32(unsafe.Sizeof(pref))),
	)
}
