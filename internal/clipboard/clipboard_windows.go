//go:build windows

// Package clipboard: Windows clipboard read/write, clipboard-history
// exclusion and SendInput paste delivery.
package clipboard

import (
	"encoding/binary"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	cfUnicodeText = 13
	gmemMoveable  = 0x0002
	inputKeyboard = 1

	wmKeyDown = 0x0000
	wmKeyUp   = 0x0002
	vkControl = 0x11
	vkShift   = 0x10
	vkV       = 0x56
	swRestore = 9
)

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")

	procOpenClipboard              = user32.NewProc("OpenClipboard")
	procCloseClipboard             = user32.NewProc("CloseClipboard")
	procEmptyClipboard             = user32.NewProc("EmptyClipboard")
	procSetClipboardData           = user32.NewProc("SetClipboardData")
	procGetClipboardData           = user32.NewProc("GetClipboardData")
	procIsClipboardFormatAvailable = user32.NewProc("IsClipboardFormatAvailable")
	procRegisterClipboardFormatW   = user32.NewProc("RegisterClipboardFormatW")
	procSendInput                  = user32.NewProc("SendInput")
	procSetForegroundWindow        = user32.NewProc("SetForegroundWindow")
	procShowWindow                 = user32.NewProc("ShowWindow")
	procGlobalAlloc                = kernel32.NewProc("GlobalAlloc")
	procGlobalLock                 = kernel32.NewProc("GlobalLock")
	procGlobalUnlock               = kernel32.NewProc("GlobalUnlock")
	procGlobalSize                 = kernel32.NewProc("GlobalSize")
	procGlobalFree                 = kernel32.NewProc("GlobalFree")
)

var windowsTerminalClasses = map[string]bool{
	"cascadia_hosting_window_class": true,
	"consolewindowclass":            true,
	"mintty":                        true,
	"windowsterminal":               true,
	"conemu":                        true,
	"conemu64":                      true,
	"gitbash":                       true,
}

// IsTerminalClass reports whether a Windows window class wants
// Ctrl+Shift+V instead of Ctrl+V.
func IsTerminalClass(class string) bool {
	return windowsTerminalClasses[strings.ToLower(strings.TrimSpace(class))]
}

// DeleteCliphistEntry is a no-op on Windows. Clipboard history exclusion
// happens when the transcript is written to the clipboard.
func DeleteCliphistEntry(string) {}

// Close releases long-lived input resources. There are none on Windows.
func Close() {}

type keyboardInput struct {
	wVk         uint16
	wScan       uint16
	dwFlags     uint32
	time        uint32
	dwExtraInfo uintptr
}

type input struct {
	typ uint32
	_   uint32
	ki  keyboardInput
	_   [8]byte
}

func keyEvent(vk uint16, up bool) input {
	flags := uint32(wmKeyDown)
	if up {
		flags = wmKeyUp
	}
	return input{
		typ: inputKeyboard,
		ki:  keyboardInput{wVk: vk, dwFlags: flags},
	}
}

// SendPasteChord injects one Ctrl+V or Ctrl+Shift+V chord with SendInput.
func SendPasteChord(terminal bool) error {
	events := make([]input, 0, 6)
	events = append(events, keyEvent(vkControl, false))
	if terminal {
		events = append(events, keyEvent(vkShift, false))
	}
	events = append(events, keyEvent(vkV, false), keyEvent(vkV, true))
	if terminal {
		events = append(events, keyEvent(vkShift, true))
	}
	events = append(events, keyEvent(vkControl, true))
	n := uintptr(len(events))
	r1, _, callErr := procSendInput.Call(
		n,
		uintptr(unsafe.Pointer(&events[0])),
		unsafe.Sizeof(input{}),
	)
	if r1 != n {
		return fmt.Errorf("clipboard: SendInput sent %d of %d events: %w", r1, n, callErr)
	}
	return nil
}

func openClipboard() error {
	var lastErr error
	for i := 0; i < 10; i++ {
		r1, _, callErr := procOpenClipboard.Call(0)
		if r1 != 0 {
			return nil
		}
		lastErr = callErr
		time.Sleep(25 * time.Millisecond)
	}
	return fmt.Errorf("clipboard: OpenClipboard: %w", lastErr)
}

func globalAllocCopy(data []byte) (uintptr, error) {
	if len(data) == 0 {
		data = []byte{0}
	}
	h, _, callErr := procGlobalAlloc.Call(gmemMoveable, uintptr(len(data)))
	if h == 0 {
		return 0, fmt.Errorf("clipboard: GlobalAlloc: %w", callErr)
	}
	ptr, _, lockErr := procGlobalLock.Call(h)
	if ptr == 0 {
		_, _, _ = procGlobalFree.Call(h)
		return 0, fmt.Errorf("clipboard: GlobalLock: %w", lockErr)
	}
	dst := unsafe.Slice((*byte)(unsafe.Pointer(ptr)), len(data))
	copy(dst, data)
	_, _, _ = procGlobalUnlock.Call(h)
	return h, nil
}

func setClipboardBytes(format uint32, data []byte) error {
	h, err := globalAllocCopy(data)
	if err != nil {
		return err
	}
	r1, _, callErr := procSetClipboardData.Call(uintptr(format), h)
	if r1 == 0 {
		_, _, _ = procGlobalFree.Call(h)
		return fmt.Errorf("clipboard: SetClipboardData: %w", callErr)
	}
	return nil
}

func registerClipboardFormat(name string) uint32 {
	p, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return 0
	}
	r1, _, _ := procRegisterClipboardFormatW.Call(uintptr(unsafe.Pointer(p)))
	return uint32(r1)
}

func markerDWORDZero() []byte {
	var b [4]byte
	binary.LittleEndian.PutUint32(b[:], 0)
	return b[:]
}

// SetClipboardText replaces the clipboard with text and marks the content
// as excluded from Windows clipboard history and monitor processing.
func SetClipboardText(text string) error {
	u, err := windows.UTF16FromString(text)
	if err != nil {
		return fmt.Errorf("clipboard: text: %w", err)
	}
	textBytes := unsafe.Slice((*byte)(unsafe.Pointer(&u[0])), len(u)*2)
	if err := openClipboard(); err != nil {
		return err
	}
	defer procCloseClipboard.Call()
	if r1, _, callErr := procEmptyClipboard.Call(); r1 == 0 {
		return fmt.Errorf("clipboard: EmptyClipboard: %w", callErr)
	}
	if err := setClipboardBytes(cfUnicodeText, textBytes); err != nil {
		return err
	}
	for _, name := range []string{"CanIncludeInClipboardHistory", "ExcludeClipboardContentFromMonitorProcessing"} {
		if format := registerClipboardFormat(name); format != 0 {
			_ = setClipboardBytes(format, markerDWORDZero())
		}
	}
	return nil
}

// GetClipboardText returns the current clipboard Unicode text.
func GetClipboardText() (string, error) {
	if err := openClipboard(); err != nil {
		return "", err
	}
	defer procCloseClipboard.Call()
	available, _, _ := procIsClipboardFormatAvailable.Call(cfUnicodeText)
	if available == 0 {
		return "", nil
	}
	h, _, callErr := procGetClipboardData.Call(cfUnicodeText)
	if h == 0 {
		return "", fmt.Errorf("clipboard: GetClipboardData: %w", callErr)
	}
	ptr, _, lockErr := procGlobalLock.Call(h)
	if ptr == 0 {
		return "", fmt.Errorf("clipboard: GlobalLock: %w", lockErr)
	}
	defer procGlobalUnlock.Call(h)
	size, _, _ := procGlobalSize.Call(h)
	if size == 0 {
		return "", nil
	}
	u := unsafe.Slice((*uint16)(unsafe.Pointer(ptr)), size/2)
	return windows.UTF16ToString(u), nil
}

// FocusedWindow returns the class and decimal HWND of the foreground window.
func FocusedWindow() (string, string, error) {
	hwnd := windows.GetForegroundWindow()
	if hwnd == 0 {
		return "", "", errors.New("clipboard: no foreground window")
	}
	var class [256]uint16
	n, err := windows.GetClassName(hwnd, &class[0], int32(len(class)))
	if err != nil {
		return "", "", fmt.Errorf("clipboard: GetClassName: %w", err)
	}
	if n == 0 {
		return "", "", errors.New("clipboard: empty window class")
	}
	return windows.UTF16ToString(class[:n]), strconv.FormatUint(uint64(hwnd), 10), nil
}

// FocusWindow restores focus to a window returned by FocusedWindow.
func FocusWindow(addr string) error {
	v, err := strconv.ParseUint(strings.TrimSpace(addr), 10, 64)
	if err != nil || v == 0 {
		return fmt.Errorf("clipboard: invalid window handle %q", addr)
	}
	hwnd := uintptr(v)
	procShowWindow.Call(hwnd, swRestore)
	r1, _, callErr := procSetForegroundWindow.Call(hwnd)
	if r1 == 0 {
		return fmt.Errorf("clipboard: SetForegroundWindow: %w", callErr)
	}
	return nil
}
