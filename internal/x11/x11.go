//go:build linux

// Minimal X11 protocol helper for non-Hyprland Linux desktops.
//
// Hotkeys use XGrabKey on the root window, paste chords use the XTEST
// extension, and window focus/class lookups use _NET_ACTIVE_WINDOW and
// WM_CLASS. Pure Go via xgb: no cgo, no /dev/uinput and no external tools,
// which keeps it usable inside the Flatpak sandbox.
package x11

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
	"github.com/jezek/xgb/xtest"
)

const (
	keysymControlL = 0xffe3
	keysymControlR = 0xffe4
	keysymShiftL   = 0xffe1
	keysymShiftR   = 0xffe2
)

// ErrUnavailable means no usable X11 display connection or extension.
var ErrUnavailable = errors.New("x11: unavailable")

func open() (*xgb.Conn, xproto.Window, error) {
	c, err := xgb.NewConn()
	if err != nil {
		return nil, 0, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	setup := xproto.Setup(c)
	screen := setup.DefaultScreen(c)
	if screen == nil {
		c.Close()
		return nil, 0, fmt.Errorf("%w: no default screen", ErrUnavailable)
	}
	return c, screen.Root, nil
}

func keyboardMap(c *xgb.Conn) (map[xproto.Keysym]xproto.Keycode, error) {
	setup := xproto.Setup(c)
	count := int(setup.MaxKeycode-setup.MinKeycode) + 1
	if count <= 0 || count > 255 {
		return nil, fmt.Errorf("x11: invalid keycode range %d..%d", setup.MinKeycode, setup.MaxKeycode)
	}
	reply, err := xproto.GetKeyboardMapping(c, setup.MinKeycode, byte(count)).Reply()
	if err != nil {
		return nil, err
	}
	if reply.KeysymsPerKeycode == 0 {
		return nil, errors.New("x11: empty keyboard mapping")
	}
	per := int(reply.KeysymsPerKeycode)
	out := make(map[xproto.Keysym]xproto.Keycode, len(reply.Keysyms))
	for i, ks := range reply.Keysyms {
		if ks == 0 {
			continue
		}
		keycode := setup.MinKeycode + xproto.Keycode(i/per)
		if _, exists := out[ks]; !exists {
			out[ks] = keycode
		}
	}
	return out, nil
}

func modMask(tokens []string) (uint16, error) {
	var mask uint16
	for _, raw := range tokens {
		switch strings.ToUpper(strings.TrimSpace(raw)) {
		case "SHIFT":
			mask |= xproto.ModMaskShift
		case "CTRL":
			mask |= xproto.ModMaskControl
		case "ALT":
			mask |= xproto.ModMask1
		case "SUPER":
			mask |= xproto.ModMask4
		default:
			return 0, fmt.Errorf("x11: unsupported modifier %q", raw)
		}
	}
	return mask, nil
}

func keysymForToken(token string) (xproto.Keysym, error) {
	t := strings.ToLower(strings.TrimSpace(token))
	if len(t) == 1 {
		ch := t[0]
		if (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') {
			return xproto.Keysym(ch), nil
		}
	}
	switch t {
	case "return", "enter":
		return 0xff0d, nil
	case "space":
		return 0x20, nil
	case "tab":
		return 0xff09, nil
	case "escape", "esc":
		return 0xff1b, nil
	case "backspace":
		return 0xff08, nil
	case "delete":
		return 0xffff, nil
	case "insert":
		return 0xff63, nil
	case "home":
		return 0xff50, nil
	case "end":
		return 0xff57, nil
	case "pageup", "page_up", "prior":
		return 0xff55, nil
	case "pagedown", "page_down", "next":
		return 0xff56, nil
	case "left":
		return 0xff51, nil
	case "up":
		return 0xff52, nil
	case "right":
		return 0xff53, nil
	case "down":
		return 0xff54, nil
	case "print":
		return 0xff61, nil
	case "menu":
		return 0xff67, nil
	case "pause":
		return 0xff13, nil
	case "scrolllock":
		return 0xff14, nil
	}
	if strings.HasPrefix(t, "f") {
		n, err := strconv.Atoi(t[1:])
		if err == nil && n >= 1 && n <= 35 {
			return xproto.Keysym(0xffbe + n - 1), nil
		}
	}
	return 0, fmt.Errorf("x11: unsupported key %q", token)
}

func keycodeFor(m map[xproto.Keysym]xproto.Keycode, ks xproto.Keysym) (xproto.Keycode, bool) {
	if kc, ok := m[ks]; ok {
		return kc, true
	}
	// Some layouts only expose uppercase for letters; fall back to it.
	if ks >= 'a' && ks <= 'z' {
		kc, ok := m[ks-('a'-'A')]
		return kc, ok
	}
	return 0, false
}

// GrabShortcut grabs the modifier+key combination on the root window and
// calls onTrigger on activation. Returns a close function that releases the
// grab and closes the X connection.
func GrabShortcut(modTokens []string, key string, onTrigger func()) (func() error, error) {
	c, root, err := open()
	if err != nil {
		return nil, err
	}
	mods, err := modMask(modTokens)
	if err != nil {
		c.Close()
		return nil, err
	}
	ks, err := keysymForToken(key)
	if err != nil {
		c.Close()
		return nil, err
	}
	km, err := keyboardMap(c)
	if err != nil {
		c.Close()
		return nil, fmt.Errorf("x11: keyboard map: %w", err)
	}
	keycode, ok := keycodeFor(km, ks)
	if !ok {
		c.Close()
		return nil, fmt.Errorf("x11: no keycode for %q", key)
	}

	// Grab with lock modifiers so CapsLock/NumLock do not disable it.
	extras := []uint16{0, xproto.ModMaskLock, xproto.ModMask2, xproto.ModMaskLock | xproto.ModMask2}
	grabbed := make([]uint16, 0, len(extras))
	for _, extra := range extras {
		m := mods | extra
		if err := xproto.GrabKeyChecked(c, true, root, m, keycode,
			xproto.GrabModeAsync, xproto.GrabModeAsync).Check(); err != nil {
			for _, g := range grabbed {
				_ = xproto.UngrabKeyChecked(c, keycode, root, g).Check()
			}
			c.Close()
			return nil, fmt.Errorf("x11: grab %s: %w", formatCombo(modTokens, key), err)
		}
		grabbed = append(grabbed, m)
	}

	done := make(chan struct{})
	var closeOnce sync.Once
	go func() {
		var pressed bool
		var haveRelease bool
		var lastRelease uint32
		for {
			ev, err := c.WaitForEvent()
			if err != nil || ev == nil {
				return
			}
			switch e := ev.(type) {
			case xproto.KeyReleaseEvent:
				if e.Detail == keycode {
					pressed = false
					haveRelease = true
					lastRelease = uint32(e.Time)
				}
			case xproto.KeyPressEvent:
				if e.Detail != keycode {
					continue
				}
				// X11 auto-repeat arrives as KeyRelease+KeyPress with the
				// same timestamp. Ignore that repeat and a still-held key.
				if pressed || (haveRelease && uint32(e.Time) == lastRelease) {
					continue
				}
				state := e.State &^ (xproto.ModMaskLock | xproto.ModMask2)
				if state&mods != mods {
					continue
				}
				pressed = true
				haveRelease = false
				if onTrigger != nil {
					go onTrigger()
				}
			}
		}
	}()

	closeFn := func() error {
		closeOnce.Do(func() {
			close(done)
			for _, g := range grabbed {
				_ = xproto.UngrabKey(c, keycode, root, g).Check()
			}
			c.Close()
		})
		return nil
	}
	return closeFn, nil
}

func formatCombo(mods []string, key string) string {
	if len(mods) == 0 {
		return key
	}
	return strings.Join(append(append([]string{}, mods...), key), " + ")
}

func pressKey(c *xgb.Conn, root xproto.Window, keycode xproto.Keycode, down bool) error {
	typ := byte(xproto.KeyRelease)
	if down {
		typ = byte(xproto.KeyPress)
	}
	return xtest.FakeInputChecked(c, typ, byte(keycode), 0, root, 0, 0, 0).Check()
}

// SendPasteChord injects Ctrl+V (or Ctrl+Shift+V for terminals) through
// the XTEST extension. No /dev/uinput access is needed.
func SendPasteChord(terminal bool) error {
	c, root, err := open()
	if err != nil {
		return err
	}
	defer c.Close()
	if err := xtest.Init(c); err != nil {
		return fmt.Errorf("x11: XTEST extension unavailable: %w", err)
	}
	km, err := keyboardMap(c)
	if err != nil {
		return fmt.Errorf("x11: keyboard map: %w", err)
	}
	ctrl, ok := keycodeFor(km, keysymControlL)
	if !ok {
		ctrl, ok = keycodeFor(km, keysymControlR)
	}
	if !ok {
		return errors.New("x11: no Control keycode")
	}
	v, ok := keycodeFor(km, xproto.Keysym('v'))
	if !ok {
		return errors.New("x11: no V keycode")
	}
	var shift xproto.Keycode
	if terminal {
		shift, ok = keycodeFor(km, keysymShiftL)
		if !ok {
			shift, ok = keycodeFor(km, keysymShiftR)
		}
		if !ok {
			return errors.New("x11: no Shift keycode")
		}
	}
	mods := []xproto.Keycode{ctrl}
	if terminal {
		mods = append(mods, shift)
	}
	for _, k := range mods {
		if err := pressKey(c, root, k, true); err != nil {
			return err
		}
	}
	if err := pressKey(c, root, v, true); err != nil {
		return err
	}
	if err := pressKey(c, root, v, false); err != nil {
		return err
	}
	for i := len(mods) - 1; i >= 0; i-- {
		if err := pressKey(c, root, mods[i], false); err != nil {
			return err
		}
	}
	c.Sync()
	return nil
}

func internAtom(c *xgb.Conn, name string) (xproto.Atom, error) {
	reply, err := xproto.InternAtom(c, false, uint16(len(name)), name).Reply()
	if err != nil {
		return 0, err
	}
	return reply.Atom, nil
}

// ActiveWindow returns the focused X11 window's WM_CLASS and address.
func ActiveWindow() (class, addr string, err error) {
	c, root, err := open()
	if err != nil {
		return "", "", err
	}
	defer c.Close()
	activeAtom, err := internAtom(c, "_NET_ACTIVE_WINDOW")
	if err != nil {
		return "", "", err
	}
	reply, err := xproto.GetProperty(c, false, root, activeAtom, xproto.GetPropertyTypeAny, 0, 1).Reply()
	if err != nil {
		return "", "", err
	}
	if len(reply.Value) < 4 {
		return "", "", errors.New("x11: no active window")
	}
	win := xproto.Window(xgb.Get32(reply.Value))
	if win == 0 {
		return "", "", errors.New("x11: no active window")
	}
	classAtom, err := internAtom(c, "WM_CLASS")
	if err != nil {
		return "", "", err
	}
	classReply, err := xproto.GetProperty(c, false, win, classAtom, xproto.GetPropertyTypeAny, 0, 1024).Reply()
	if err != nil {
		return "", "", err
	}
	return parseWMClass(classReply.Value), fmt.Sprintf("0x%x", uint32(win)), nil
}

func parseWMClass(raw []byte) string {
	parts := strings.Split(string(raw), "\x00")
	last := ""
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			last = p
		}
	}
	return last
}

// FocusWindow sets X11 input focus to the given window address.
func FocusWindow(addr string) error {
	raw := strings.TrimSpace(strings.TrimPrefix(strings.ToLower(addr), "0x"))
	id, err := strconv.ParseUint(raw, 16, 32)
	if err != nil || id == 0 {
		return fmt.Errorf("x11: invalid window address %q", addr)
	}
	c, root, err := open()
	if err != nil {
		return err
	}
	defer c.Close()
	// Ask an EWMH window manager to activate the destination, then set
	// input focus directly as the bare-X11/no-WM fallback.
	activeAtom, err := internAtom(c, "_NET_ACTIVE_WINDOW")
	if err == nil {
		msg := xproto.ClientMessageEvent{
			Format: 32,
			Window: xproto.Window(id),
			Type:   activeAtom,
			Data:   xproto.ClientMessageDataUnionData32New([]uint32{1, 0, 0, 0, 0}),
		}
		_ = xproto.SendEvent(c, false, root,
			xproto.EventMaskSubstructureRedirect|xproto.EventMaskSubstructureNotify,
			string(msg.Bytes())).Check()
	}
	return xproto.SetInputFocusChecked(c, xproto.InputFocusPointerRoot, xproto.Window(id), 0).Check()
}
