//go:build windows

package main

import (
	"strings"
	"syscall"
	"time"
	"unsafe"

	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
	"golang.org/x/sys/windows/registry"

	"steno/panel/bar"
)

var (
	user32 = syscall.NewLazyDLL("user32.dll")
	dwmapi = syscall.NewLazyDLL("dwmapi.dll")

	procFindWindowW           = user32.NewProc("FindWindowW")
	procGetWindowLongPtrW     = user32.NewProc("GetWindowLongPtrW")
	procSetWindowLongPtrW     = user32.NewProc("SetWindowLongPtrW")
	procGetWindowRect         = user32.NewProc("GetWindowRect")
	procGetAsyncKeyState      = user32.NewProc("GetAsyncKeyState")
	procShowWindow            = user32.NewProc("ShowWindow")
	procGetForegroundWindow   = user32.NewProc("GetForegroundWindow")
	procMonitorFromWindow     = user32.NewProc("MonitorFromWindow")
	procMonitorFromPoint      = user32.NewProc("MonitorFromPoint")
	procGetMonitorInfoW       = user32.NewProc("GetMonitorInfoW")
	procGetCursorPos          = user32.NewProc("GetCursorPos")
	procDwmSetWindowAttribute = dwmapi.NewProc("DwmSetWindowAttribute")
)

var gwlExStyleArg = func() uintptr {
	v := int32(-20)
	return uintptr(v)
}()

const (
	wsExNoActivate        = 0x08000000
	wsExToolWindow        = 0x00000080
	wsExAppWindow         = 0x00040000
	swShowNoActivate      = 4
	monitorDefaultNearest = 2
	dwmwaCornerPreference = 33
	dwmwcpRound           = 2
)

type winPoint struct{ x, y int32 }

type winRect struct{ left, top, right, bottom int32 }

type monitorInfo struct {
	cbSize    uint32
	rcMonitor winRect
	rcWork    winRect
	dwFlags   uint32
}

func (u *winUI) findWindow() uintptr {
	if u.hwnd != 0 {
		return u.hwnd
	}
	class, err := syscall.UTF16PtrFromString("stenoLiveBar")
	if err != nil {
		return 0
	}
	hwnd, _, _ := procFindWindowW.Call(uintptr(unsafe.Pointer(class)), 0)
	if hwnd != 0 {
		u.mu.Lock()
		u.hwnd = hwnd
		u.mu.Unlock()
	}
	return hwnd
}

func (u *winUI) prepareWindow() {
	u.mu.Lock()
	u.width = barWidth
	u.height = barMinHeight
	u.mu.Unlock()
}

// showNoActivate styles the bar as a tool window and shows it without
// taking focus. WS_EX_NOACTIVATE is deliberately NOT set: WebView2 needs the
// window to be activatable for the close button to receive clicks. It stays
// out of the foreground until the user clicks it because of SW_SHOWNOACTIVATE.
func (u *winUI) showNoActivate() {
	hwnd := u.findWindow()
	if hwnd == 0 {
		return
	}
	style, _, _ := procGetWindowLongPtrW.Call(hwnd, gwlExStyleArg)
	style = (style | wsExToolWindow) &^ (wsExAppWindow | wsExNoActivate)
	_, _, _ = procSetWindowLongPtrW.Call(hwnd, gwlExStyleArg, style)
	pref := int32(dwmwcpRound)
	_, _, _ = procDwmSetWindowAttribute.Call(hwnd, dwmwaCornerPreference, uintptr(unsafe.Pointer(&pref)), unsafe.Sizeof(pref))
	procShowWindow.Call(hwnd, swShowNoActivate)
}

func activeMonitor() winRect {
	hwnd, _, _ := procGetForegroundWindow.Call()
	var mon uintptr
	if hwnd != 0 {
		mon, _, _ = procMonitorFromWindow.Call(hwnd, monitorDefaultNearest)
	}
	if mon == 0 {
		var pt winPoint
		procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
		mon, _, _ = procMonitorFromPoint.Call(
			uintptr(uint32(pt.x))|uintptr(uint32(pt.y))<<32,
			monitorDefaultNearest,
		)
	}
	if mon == 0 {
		return winRect{right: 1920, bottom: 1080}
	}
	var info monitorInfo
	info.cbSize = uint32(unsafe.Sizeof(info))
	ok, _, _ := procGetMonitorInfoW.Call(mon, uintptr(unsafe.Pointer(&info)))
	if ok == 0 {
		return winRect{right: 1920, bottom: 1080}
	}
	return info.rcWork
}

func monitorForPoint(x, y int) winRect {
	mon, _, _ := procMonitorFromPoint.Call(
		uintptr(uint32(int32(x)))|uintptr(uint32(int32(y)))<<32,
		monitorDefaultNearest,
	)
	if mon == 0 {
		return activeMonitor()
	}
	var info monitorInfo
	info.cbSize = uint32(unsafe.Sizeof(info))
	ok, _, _ := procGetMonitorInfoW.Call(mon, uintptr(unsafe.Pointer(&info)))
	if ok == 0 {
		return activeMonitor()
	}
	return info.rcWork
}

func sameWorkArea(a, b winRect) bool { return a == b }

func (u *winUI) currentHeight() int {
	u.mu.Lock()
	h := u.height
	u.mu.Unlock()
	if h < barMinHeight {
		h = barMinHeight
	}
	if h > barMaxHeight {
		h = barMaxHeight
	}
	return h
}

func clampToWorkArea(work winRect, x, y, width, height int) (int, int) {
	maxX := int(work.right) - width
	maxY := int(work.bottom) - height
	minX, minY := int(work.left), int(work.top)
	if maxX < minX {
		maxX = minX
	}
	if maxY < minY {
		maxY = minY
	}
	if x < minX {
		x = minX
	}
	if x > maxX {
		x = maxX
	}
	if y < minY {
		y = minY
	}
	if y > maxY {
		y = maxY
	}
	return x, y
}

func windowRect(hwnd uintptr) (int, int, bool) {
	var r winRect
	ok, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r)))
	if ok == 0 {
		return 0, 0, false
	}
	return int(r.left), int(r.top), true
}

func leftButtonDown() bool {
	state, _, _ := procGetAsyncKeyState.Call(0x01)
	return state&0x8000 != 0
}

// startPositionPoll watches the native window rectangle. Windows owns the
// move loop during a titlebar drag and swallows the frontend mouseup, so
// position is read from Win32 directly until the button is released and the
// window settles, then clamped and saved once.
func (u *winUI) startPositionPoll() {
	if u.app == nil || u.app.ctx == nil {
		return
	}
	u.mu.Lock()
	if u.pollStop != nil {
		u.mu.Unlock()
		return
	}
	stop := make(chan struct{})
	u.pollStop = stop
	u.mu.Unlock()
	go u.pollPosition(stop)
}

func (u *winUI) stopPositionPoll() {
	u.mu.Lock()
	stop := u.pollStop
	u.pollStop = nil
	u.mu.Unlock()
	if stop != nil {
		close(stop)
	}
}

func (u *winUI) pollPosition(stop <-chan struct{}) {
	ticker := time.NewTicker(150 * time.Millisecond)
	defer ticker.Stop()
	lastX, lastY := -1<<30, -1<<30
	stable := 0
	saved := false
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
		}
		hwnd := u.findWindow()
		if hwnd == 0 {
			continue
		}
		x, y, ok := windowRect(hwnd)
		if !ok {
			continue
		}
		if leftButtonDown() {
			lastX, lastY = x, y
			stable = 0
			saved = false
			continue
		}
		if x != lastX || y != lastY {
			lastX, lastY = x, y
			stable = 0
			saved = false
			continue
		}
		stable++
		if stable < 2 || saved {
			continue
		}
		if cx, cy := u.clampPosition(x, y); cx != x || cy != y {
			wailsruntime.WindowSetPosition(u.app.ctx, cx, cy)
			x, y = cx, cy
			lastX, lastY = cx, cy
			stable = 0
		}
		if err := bar.SavePosition(bar.Position{X: x, Y: y}); err != nil {
			bar.Logf("bar position save failed: %v", err)
			continue
		}
		saved = true
	}
}

func systemLightTheme() bool {
	key, err := registry.OpenKey(registry.CURRENT_USER,
		`Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer func() { _ = key.Close() }()
	value, _, err := key.GetIntegerValue("AppsUseLightTheme")
	return err == nil && value == 1
}

func resolveTheme(theme string) string {
	switch strings.ToLower(strings.TrimSpace(theme)) {
	case "light":
		return "light"
	case "dark":
		return "dark"
	}
	if systemLightTheme() {
		return "light"
	}
	return "dark"
}

// SetTheme updates the native window background and tells the frontend to
// switch its palette. theme may be system, dark or light.
func (u *winUI) SetTheme(theme string) {
	if u.app == nil || u.app.ctx == nil {
		return
	}
	resolved := resolveTheme(theme)
	if resolved == "light" {
		wailsruntime.WindowSetBackgroundColour(u.app.ctx, 250, 249, 245, 255)
	} else {
		wailsruntime.WindowSetBackgroundColour(u.app.ctx, 13, 15, 19, 255)
	}
	wailsruntime.EventsEmit(u.app.ctx, "theme", resolved)
}

func (u *winUI) clampPosition(x, y int) (int, int) {
	work := monitorForPoint(x+barWidth/2, y+u.currentHeight()/2)
	return clampToWorkArea(work, x, y, barWidth, u.currentHeight())
}

func defaultBarPosition() (int, int) {
	work := activeMonitor()
	w := int(work.right - work.left)
	x := int(work.left) + (w-barWidth)/2
	if x < int(work.left) {
		x = int(work.left)
	}
	y := int(work.top) + barTopMargin
	return x, y
}

// ensurePosition restores a saved position only when it is on the active
// monitor. Otherwise the bar opens top-center on the active monitor.
func (u *winUI) ensurePosition() {
	u.mu.Lock()
	if u.posSet {
		u.mu.Unlock()
		return
	}
	u.mu.Unlock()
	work := activeMonitor()
	height := u.currentHeight()
	if pos, ok := bar.LoadPosition(); ok {
		savedWork := monitorForPoint(pos.X+barWidth/2, pos.Y+height/2)
		if sameWorkArea(savedWork, work) {
			x, y := clampToWorkArea(savedWork, pos.X, pos.Y, barWidth, height)
			u.mu.Lock()
			u.posSet = true
			u.mu.Unlock()
			wailsruntime.WindowSetPosition(u.app.ctx, x, y)
			return
		}
	}
	x, y := defaultBarPosition()
	u.mu.Lock()
	u.posSet = true
	u.mu.Unlock()
	wailsruntime.WindowSetPosition(u.app.ctx, x, y)
}
