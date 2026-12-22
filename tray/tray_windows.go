//go:build windows

package tray

import (
	"fmt"
	"runtime"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	wmDestroy       = 0x0002
	wmClose         = 0x0010
	wmCommand       = 0x0111
	wmNull          = 0x0000
	wmApp           = 0x8000
	wmLButtonUp     = 0x0202
	wmLButtonDblClk = 0x0203
	wmRButtonUp     = 0x0205
	wmContextMenu   = 0x007B
	trayCallbackMsg = wmApp + 1
	menuOpen        = 1
	menuQuit        = 2
	nimAdd          = 0
	nimModify       = 1
	nimDelete       = 2
	nifMessage      = 0x00000001
	nifIcon         = 0x00000002
	nifTip          = 0x00000004
	nifInfo         = 0x00000010
	niifInfo        = 0x00000001
	ninBalloonClick = 0x0405
	idiApplication  = 32512
	mfString        = 0x00000000
	tpmRightButton  = 0x0002
	tpmBottomAlign  = 0x0020
	imageIcon       = 0x00000001
	lrDefaultColor  = 0x00000000
	smCxSmIcon      = 49
	smCySmIcon      = 50
)

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")
	shell32  = windows.NewLazySystemDLL("shell32.dll")

	procRegisterClassExW       = user32.NewProc("RegisterClassExW")
	procUnregisterClassW       = user32.NewProc("UnregisterClassW")
	procCreateWindowExW        = user32.NewProc("CreateWindowExW")
	procDefWindowProcW         = user32.NewProc("DefWindowProcW")
	procDestroyWindow          = user32.NewProc("DestroyWindow")
	procGetMessageW            = user32.NewProc("GetMessageW")
	procTranslateMessage       = user32.NewProc("TranslateMessage")
	procDispatchMessageW       = user32.NewProc("DispatchMessageW")
	procPostQuitMessage        = user32.NewProc("PostQuitMessage")
	procPostMessageW           = user32.NewProc("PostMessageW")
	procGetModuleHandleW       = kernel32.NewProc("GetModuleHandleW")
	procLoadIconW              = user32.NewProc("LoadIconW")
	procLoadImageW             = user32.NewProc("LoadImageW")
	procGetSystemMetrics       = user32.NewProc("GetSystemMetrics")
	procGetCursorPos           = user32.NewProc("GetCursorPos")
	procSetForegroundWindow    = user32.NewProc("SetForegroundWindow")
	procCreatePopupMenu        = user32.NewProc("CreatePopupMenu")
	procAppendMenuW            = user32.NewProc("AppendMenuW")
	procTrackPopupMenu         = user32.NewProc("TrackPopupMenu")
	procDestroyMenu            = user32.NewProc("DestroyMenu")
	procRegisterWindowMessageW = user32.NewProc("RegisterWindowMessageW")
	procShellNotifyIconW       = shell32.NewProc("Shell_NotifyIconW")

	trayCallback = windows.NewCallback(trayWndProc)

	activeMu sync.Mutex
	active   *windowsTray

	taskbarCreatedMessage uint32
)

type wndClassExW struct {
	cbSize        uint32
	style         uint32
	lpfnWndProc   uintptr
	cbClsExtra    int32
	cbWndExtra    int32
	hInstance     windows.Handle
	hIcon         windows.Handle
	hCursor       windows.Handle
	hbrBackground windows.Handle
	lpszMenuName  *uint16
	lpszClassName *uint16
	hIconSm       windows.Handle
}

type winMsg struct {
	hwnd     windows.Handle
	message  uint32
	wParam   uintptr
	lParam   uintptr
	time     uint32
	pt       winPoint
	lPrivate uint32
}

type winPoint struct {
	x int32
	y int32
}

type guid struct {
	data1 uint32
	data2 uint16
	data3 uint16
	data4 [8]byte
}

type notifyIconDataW struct {
	cbSize           uint32
	hWnd             windows.Handle
	uID              uint32
	uFlags           uint32
	uCallbackMessage uint32
	hIcon            windows.Handle
	szTip            [128]uint16
	dwState          uint32
	dwStateMask      uint32
	szInfo           [256]uint16
	uVersion         uint32
	szInfoTitle      [64]uint16
	dwInfoFlags      uint32
	guidItem         guid
	hBalloonIcon     windows.Handle
}

type windowsTray struct {
	opts Options
	hwnd windows.Handle
	done chan struct{}
	once sync.Once
	icon windows.Handle
}

// Start creates a Windows notification-area icon on a dedicated message
// loop thread. The returned stop function removes the icon and exits the
// loop. Callbacks run on their own goroutines so they never block the
// window procedure.
func Start(opts Options) (func(), error) {
	ready := make(chan error, 1)
	done := make(chan struct{})
	inst := &windowsTray{opts: opts, done: done}
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		if err := inst.run(ready); err != nil {
			select {
			case ready <- err:
			default:
			}
		}
		close(done)
	}()
	if err := <-ready; err != nil {
		return nil, err
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			inst.stop()
			<-done
		})
	}, nil
}

func loadTrayIcon(hInst uintptr) windows.Handle {
	// Prefer the executable's embedded steno icon (resource ID 1). Use the
	// DPI-scaled small-icon metric so the tray bitmap stays crisp.
	cx, _, _ := procGetSystemMetrics.Call(smCxSmIcon)
	cy, _, _ := procGetSystemMetrics.Call(smCySmIcon)
	if cx == 0 || cy == 0 {
		cx, cy = 16, 16
	}
	if h, _, _ := procLoadImageW.Call(hInst, 1, imageIcon, cx, cy, lrDefaultColor); h != 0 {
		return windows.Handle(h)
	}
	if h, _, _ := procLoadIconW.Call(hInst, 1); h != 0 {
		return windows.Handle(h)
	}
	h, _, _ := procLoadIconW.Call(0, uintptr(idiApplication))
	return windows.Handle(h)
}

func (t *windowsTray) run(ready chan<- error) error {
	className, err := windows.UTF16PtrFromString("steno_tray_class")
	if err != nil {
		return err
	}
	title, err := windows.UTF16PtrFromString(t.opts.Title)
	if err != nil {
		return err
	}
	hInst, _, _ := procGetModuleHandleW.Call(0)
	wc := wndClassExW{
		cbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
		lpfnWndProc:   trayCallback,
		hInstance:     windows.Handle(hInst),
		lpszClassName: className,
	}
	if atom, _, callErr := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); atom == 0 {
		return fmt.Errorf("tray: RegisterClassExW: %w", callErr)
	}
	msgID, _, _ := procRegisterWindowMessageW.Call(uintptr(unsafe.Pointer(mustUTF16("TaskbarCreated"))))
	taskbarCreatedMessage = uint32(msgID)

	hwnd, _, callErr := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(title)),
		0,
		0, 0, 0, 0,
		0, 0, hInst, 0,
	)
	if hwnd == 0 {
		return fmt.Errorf("tray: CreateWindowExW: %w", callErr)
	}
	t.hwnd = windows.Handle(hwnd)
	t.icon = loadTrayIcon(hInst)
	setActive(t)
	if err := t.addIcon(); err != nil {
		procDestroyWindow.Call(hwnd)
		setActive(nil)
		return err
	}
	ready <- nil

	var msg winMsg
	for {
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}
	_ = t.removeIcon()
	procUnregisterClassW.Call(uintptr(unsafe.Pointer(className)), hInst)
	setActive(nil)
	return nil
}

func (t *windowsTray) stop() {
	t.once.Do(func() {
		if t.hwnd != 0 {
			procPostMessageW.Call(uintptr(t.hwnd), wmClose, 0, 0)
		}
	})
}

func (t *windowsTray) addIcon() error {
	var nid notifyIconDataW
	nid.cbSize = uint32(unsafe.Sizeof(nid))
	nid.hWnd = t.hwnd
	nid.uID = 1
	nid.uFlags = nifMessage | nifIcon | nifTip
	nid.uCallbackMessage = trayCallbackMsg
	nid.hIcon = t.icon
	copyUTF16(nid.szTip[:], t.opts.Title)
	ok, _, callErr := procShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&nid)))
	if ok == 0 {
		return fmt.Errorf("tray: Shell_NotifyIconW add: %w", callErr)
	}
	return nil
}

func (t *windowsTray) showBalloon(title, body string) error {
	if t == nil || t.hwnd == 0 {
		return fmt.Errorf("tray: not running")
	}
	if strings.TrimSpace(title) == "" {
		title = t.opts.Title
	}
	if title == "" {
		title = "steno"
	}
	var nid notifyIconDataW
	nid.cbSize = uint32(unsafe.Sizeof(nid))
	nid.hWnd = t.hwnd
	nid.uID = 1
	nid.uFlags = nifInfo
	copyUTF16(nid.szInfoTitle[:], title)
	copyUTF16(nid.szInfo[:], body)
	nid.dwInfoFlags = niifInfo
	ok, _, callErr := procShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&nid)))
	if ok == 0 {
		return fmt.Errorf("tray: show balloon: %w", callErr)
	}
	return nil
}

func (t *windowsTray) clearBalloon() {
	if t == nil || t.hwnd == 0 {
		return
	}
	var nid notifyIconDataW
	nid.cbSize = uint32(unsafe.Sizeof(nid))
	nid.hWnd = t.hwnd
	nid.uID = 1
	nid.uFlags = nifInfo
	_, _, _ = procShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&nid)))
}

// Notify shows a balloon notification. It uses the active tray icon when
// one is running in this process, otherwise it starts a temporary tray icon
// and removes it when the returned close function is called.
func Notify(title, body string) (func(), error) {
	t := currentTray()
	var tempStop func()
	if t == nil {
		stop, err := Start(Options{Title: "steno"})
		if err != nil {
			return nil, err
		}
		tempStop = stop
		t = currentTray()
		if t == nil {
			stop()
			return nil, fmt.Errorf("tray: notification icon unavailable")
		}
	}
	if err := t.showBalloon(title, body); err != nil {
		if tempStop != nil {
			tempStop()
		}
		return nil, err
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			t.clearBalloon()
			if tempStop != nil {
				tempStop()
			}
		})
	}, nil
}

func (t *windowsTray) removeIcon() error {
	var nid notifyIconDataW
	nid.cbSize = uint32(unsafe.Sizeof(nid))
	nid.hWnd = t.hwnd
	nid.uID = 1
	ok, _, callErr := procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&nid)))
	if ok == 0 {
		return fmt.Errorf("tray: Shell_NotifyIconW delete: %w", callErr)
	}
	return nil
}

func setActive(t *windowsTray) {
	activeMu.Lock()
	active = t
	activeMu.Unlock()
}

func currentTray() *windowsTray {
	activeMu.Lock()
	defer activeMu.Unlock()
	return active
}

func mustUTF16(s string) *uint16 {
	p, _ := windows.UTF16PtrFromString(s)
	return p
}

func copyUTF16(dst []uint16, s string) {
	u, err := windows.UTF16FromString(s)
	if err != nil {
		return
	}
	if len(u) > len(dst) {
		u = u[:len(dst)]
		u[len(u)-1] = 0
	}
	copy(dst, u)
}

func loword(v uintptr) uint32 { return uint32(v) & 0xffff }

func trayWndProc(hwnd, msg, wParam, lParam uintptr) uintptr {
	t := currentTray()
	switch uint32(msg) {
	case wmDestroy:
		procPostQuitMessage.Call(0)
		return 0
	case wmClose:
		procDestroyWindow.Call(hwnd)
		return 0
	case wmCommand:
		if t == nil {
			break
		}
		switch loword(wParam) {
		case menuOpen:
			if t.opts.OnActivate != nil {
				go t.opts.OnActivate()
			}
		case menuQuit:
			if t.opts.OnQuit != nil {
				go t.opts.OnQuit()
			}
		}
		return 0
	case wmContextMenu:
		if t != nil {
			t.showMenu(hwnd)
		}
		return 0
	case trayCallbackMsg:
		if t == nil {
			return 0
		}
		switch uint32(lParam) & 0xffff {
		case wmLButtonUp, wmLButtonDblClk, ninBalloonClick:
			if t.opts.OnActivate != nil {
				go t.opts.OnActivate()
			}
		case wmRButtonUp:
			t.showMenu(hwnd)
		}
		return 0
	default:
		if taskbarCreatedMessage != 0 && uint32(msg) == taskbarCreatedMessage && t != nil {
			_ = t.addIcon()
			return 0
		}
	}
	ret, _, _ := procDefWindowProcW.Call(hwnd, msg, wParam, lParam)
	return ret
}

func (t *windowsTray) showMenu(hwnd uintptr) {
	var pt winPoint
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	menu, _, _ := procCreatePopupMenu.Call()
	if menu == 0 {
		return
	}
	defer procDestroyMenu.Call(menu)
	procAppendMenuW.Call(menu, mfString, menuOpen, uintptr(unsafe.Pointer(mustUTF16("Open steno"))))
	procAppendMenuW.Call(menu, mfString, menuQuit, uintptr(unsafe.Pointer(mustUTF16("Quit steno"))))
	procSetForegroundWindow.Call(hwnd)
	procTrackPopupMenu.Call(menu, tpmRightButton|tpmBottomAlign, uintptr(pt.x), uintptr(pt.y), 0, hwnd, 0)
	procPostMessageW.Call(hwnd, wmNull, 0, 0)
}
