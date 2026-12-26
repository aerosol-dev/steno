//go:build windows

package hotkey

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	modAlt         = 0x0001
	modControl     = 0x0002
	modShift       = 0x0004
	modWin         = 0x0008
	wmHotKey       = 0x0312
	wmQuit         = 0x0012
	hotkeyID       = 1
	escapeHotkeyID = 2

	vkReturn = 0x0D
	vkEscape = 0x1B
	vkSpace  = 0x20
	vkBack   = 0x08
	vkTab    = 0x09
	vkDelete = 0x2E
	vkLeft   = 0x25
	vkUp     = 0x26
	vkRight  = 0x27
	vkDown   = 0x28
	vkHome   = 0x24
	vkEnd    = 0x23
	vkPrior  = 0x21
	vkNext   = 0x22
	vkF1     = 0x70
)

type winMsg struct {
	hwnd     uintptr
	message  uint32
	wParam   uintptr
	lParam   uintptr
	time     uint32
	pt       struct{ x, y int32 }
	lPrivate uint32
}

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")

	procRegisterHotKey     = user32.NewProc("RegisterHotKey")
	procUnregisterHotKey   = user32.NewProc("UnregisterHotKey")
	procGetMessageW        = user32.NewProc("GetMessageW")
	procTranslateMessage   = user32.NewProc("TranslateMessage")
	procDispatchMessageW   = user32.NewProc("DispatchMessageW")
	procPostThreadMessageW = user32.NewProc("PostThreadMessageW")
	procGetCurrentThreadID = kernel32.NewProc("GetCurrentThreadId")
)

// registerWinHotKey registers one shortcut on a dedicated locked thread with
// its own message loop. The id keeps the configured dictation hotkey and the
// temporary Escape cancel binding independent.
func registerWinHotKey(id uintptr, mods, vk uint32, onTrigger func()) (Binding, error) {
	ready := make(chan error, 1)
	done := make(chan struct{})
	binding := &winBinding{done: done}
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		tid, _, _ := procGetCurrentThreadID.Call()
		binding.threadID = tid
		r1, _, callErr := procRegisterHotKey.Call(0, id, uintptr(mods), uintptr(vk))
		if r1 == 0 {
			ready <- fmt.Errorf("hotkey: RegisterHotKey: %w", callErr)
			close(done)
			return
		}
		ready <- nil
		var msg winMsg
		for {
			r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
			if int32(r) <= 0 {
				break
			}
			if msg.message == wmHotKey && msg.wParam == id && onTrigger != nil {
				go onTrigger()
			}
			procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
			procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
		}
		procUnregisterHotKey.Call(0, id)
		close(done)
	}()
	if err := <-ready; err != nil {
		return nil, err
	}
	return binding, nil
}

// BindRuntime registers the configured shortcut with RegisterHotKey on a
// dedicated locked thread with its own message loop. The dashboard owns the
// binding while it is open and releases it with Close.
func BindRuntime(_ context.Context, p Parsed, _, _ string, onTrigger func()) (BindingInfo, Binding, error) {
	if len(p) < 2 {
		return BindingInfo{}, nil, fmt.Errorf("hotkey: incomplete combo %q", p.String())
	}
	mods, vk, err := windowsShortcut(p)
	if err != nil {
		return BindingInfo{}, nil, err
	}
	binding, err := registerWinHotKey(hotkeyID, mods, vk, onTrigger)
	if err != nil {
		return BindingInfo{}, nil, err
	}
	return BindingInfo{Backend: BackendWindows, Detail: "RegisterHotKey"}, binding, nil
}

func windowsShortcut(p Parsed) (mods uint32, vk uint32, err error) {
	for _, tok := range p[:len(p)-1] {
		switch tok {
		case "SUPER", "WIN", "CMD":
			mods |= modWin
		case "ALT":
			mods |= modAlt
		case "CTRL":
			mods |= modControl
		case "SHIFT":
			mods |= modShift
		default:
			return 0, 0, fmt.Errorf("hotkey: unknown Windows modifier %q", tok)
		}
	}
	vk, err = virtualKey(p[len(p)-1])
	return mods, vk, err
}

func virtualKey(key string) (uint32, error) {
	key = strings.ToUpper(strings.TrimSpace(key))
	if len(key) == 1 {
		c := key[0]
		if c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' {
			return uint32(c), nil
		}
	}
	switch key {
	case "RETURN", "ENTER":
		return vkReturn, nil
	case "ESC", "ESCAPE":
		return vkEscape, nil
	case "SPACE":
		return vkSpace, nil
	case "TAB":
		return vkTab, nil
	case "BACKSPACE":
		return vkBack, nil
	case "DELETE":
		return vkDelete, nil
	case "LEFT":
		return vkLeft, nil
	case "RIGHT":
		return vkRight, nil
	case "UP":
		return vkUp, nil
	case "DOWN":
		return vkDown, nil
	case "HOME":
		return vkHome, nil
	case "END":
		return vkEnd, nil
	case "PAGEUP":
		return vkPrior, nil
	case "PAGEDOWN":
		return vkNext, nil
	}
	if strings.HasPrefix(key, "F") {
		var n int
		if _, err := fmt.Sscanf(key[1:], "%d", &n); err == nil && n >= 1 && n <= 24 {
			return uint32(vkF1 + n - 1), nil
		}
	}
	return 0, fmt.Errorf("hotkey: unsupported Windows key %q", key)
}

type winBinding struct {
	once     sync.Once
	threadID uintptr
	done     chan struct{}
}

func (b *winBinding) Close() error {
	if b == nil {
		return nil
	}
	b.once.Do(func() {
		if b.threadID != 0 {
			procPostThreadMessageW.Call(b.threadID, wmQuit, 0, 0)
		}
		select {
		case <-b.done:
		case <-time.After(2 * time.Second):
		}
	})
	return nil
}
