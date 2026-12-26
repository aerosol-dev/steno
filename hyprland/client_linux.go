//go:build linux

package hyprland

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// maxReply caps a socket reply. `j/clients` on a busy desktop is the
	// biggest response; several MiB is plenty.
	maxReply = 8 << 20
	// defaultTimeout bounds one request when the context has no earlier
	// deadline. Hyprland replies in milliseconds; a hung socket should not
	// block dictation forever.
	defaultTimeout = 2 * time.Second
	// dialTimeout is the connect deadline; a missing socket fails fast.
	dialTimeout = 500 * time.Millisecond

	dialectLua     = "lua"
	dialectClassic = "classic"
)

var (
	addrRe = regexp.MustCompile(`^0x[0-9a-fA-F]+$`)
	keyRe  = regexp.MustCompile(`^[A-Za-z0-9]+$`)
)

// Client is a Hyprland IPC client. Safe for concurrent use.
type Client struct {
	mu      sync.Mutex
	dir     string // chosen instance dir; "" means re-resolve
	dialect string // cached dispatch syntax: dialectLua or dialectClassic
}

// New discovers the live Hyprland instance socket. Returns ErrNotRunning
// when no instance directory with a command socket exists.
func New() (*Client, error) {
	dirs := candidateDirs()
	if len(dirs) == 0 {
		return nil, ErrNotRunning
	}
	return &Client{dir: dirs[0]}, nil
}

// candidateDirs lists instance directories that have a .socket.sock,
// preferring HYPRLAND_INSTANCE_SIGNATURE when it is valid and then newest
// mtime first (stale dirs from old sessions can exist).
func candidateDirs() []string {
	hyprDir := filepath.Join(runtimeRoot(), "hypr")
	type cand struct {
		dir string
		mod time.Time
		env bool
	}
	var out []cand
	seen := map[string]bool{}
	if sig := os.Getenv("HYPRLAND_INSTANCE_SIGNATURE"); sig != "" {
		p := filepath.Join(hyprDir, sig)
		if fi, err := os.Stat(p); err == nil && fi.IsDir() && hasSocket(p) {
			out = append(out, cand{p, fi.ModTime(), true})
			seen[p] = true
		}
	}
	if entries, err := os.ReadDir(hyprDir); err == nil {
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			p := filepath.Join(hyprDir, e.Name())
			if seen[p] || !hasSocket(p) {
				continue
			}
			fi, err := e.Info()
			if err != nil {
				continue
			}
			out = append(out, cand{p, fi.ModTime(), false})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].env != out[j].env {
			return out[i].env
		}
		return out[i].mod.After(out[j].mod)
	})
	dirs := make([]string, len(out))
	for i, c := range out {
		dirs[i] = c.dir
	}
	return dirs
}

func runtimeRoot() string {
	if rd := os.Getenv("XDG_RUNTIME_DIR"); rd != "" {
		return rd
	}
	return fmt.Sprintf("/run/user/%d", os.Getuid())
}

func hasSocket(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, ".socket.sock"))
	return err == nil
}

func (c *Client) instance() (string, error) {
	c.mu.Lock()
	if c.dir != "" {
		d := c.dir
		c.mu.Unlock()
		return d, nil
	}
	c.mu.Unlock()
	dirs := candidateDirs()
	if len(dirs) == 0 {
		return "", ErrNotRunning
	}
	c.mu.Lock()
	if c.dir == "" {
		c.dir = dirs[0]
	}
	d := c.dir
	c.mu.Unlock()
	return d, nil
}

// switchInstance drops a dir that failed to dial and picks another valid
// one (Hyprland restart / stale socket from an old session).
func (c *Client) switchInstance(failed string) (string, error) {
	for _, d := range candidateDirs() {
		if d == failed {
			continue
		}
		c.mu.Lock()
		c.dir = d
		c.mu.Unlock()
		return d, nil
	}
	c.mu.Lock()
	if c.dir == failed {
		c.dir = ""
	}
	c.mu.Unlock()
	return "", ErrNotRunning
}

// request sends one command on .socket.sock and returns the raw reply.
// Requests are sent WITHOUT a trailing newline (Hyprland answers
// "unknown request" to "j/version\n"). A dial failure retries one other
// instance directory, but errors after the write are NOT retried because a
// dispatch may already have taken effect (retrying a chord would paste
// twice).
func (c *Client) request(ctx context.Context, req string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	dir, err := c.instance()
	if err != nil {
		return "", err
	}
	deadline := time.Now().Add(defaultTimeout)
	if dl, ok := ctx.Deadline(); ok && dl.Before(deadline) {
		deadline = dl
	}
	conn, err := dial(ctx, filepath.Join(dir, ".socket.sock"), deadline)
	if err != nil {
		next, nerr := c.switchInstance(dir)
		if nerr != nil {
			return "", fmt.Errorf("hyprland: dial: %w", err)
		}
		conn, err = dial(ctx, filepath.Join(next, ".socket.sock"), deadline)
		if err != nil {
			return "", fmt.Errorf("hyprland: dial: %w", err)
		}
	}
	defer func() { _ = conn.Close() }()
	if err := conn.SetDeadline(deadline); err != nil {
		return "", fmt.Errorf("hyprland: deadline: %w", err)
	}
	if _, err := conn.Write([]byte(req)); err != nil {
		return "", fmt.Errorf("hyprland: write: %w", err)
	}
	raw, err := io.ReadAll(io.LimitReader(conn, maxReply+1))
	if err != nil {
		return "", fmt.Errorf("hyprland: read: %w", err)
	}
	if len(raw) > maxReply {
		return "", fmt.Errorf("hyprland: reply exceeds %d bytes", maxReply)
	}
	return string(raw), nil
}

func dial(ctx context.Context, path string, deadline time.Time) (net.Conn, error) {
	d := net.Dialer{Timeout: dialTimeout, Deadline: deadline}
	return d.DialContext(ctx, "unix", path)
}

func (c *Client) query(ctx context.Context, name string, out any) error {
	raw, err := c.request(ctx, "j/"+name)
	if err != nil {
		return err
	}
	trimmed := bytes.TrimSpace([]byte(raw))
	if len(trimmed) == 0 {
		return fmt.Errorf("hyprland: empty %s reply", name)
	}
	if err := json.Unmarshal(trimmed, out); err != nil {
		return fmt.Errorf("hyprland: parse %s: %w", name, err)
	}
	return nil
}

// ActiveWindow returns the focused window (zero Window if none).
func (c *Client) ActiveWindow(ctx context.Context) (Window, error) {
	var w Window
	if err := c.query(ctx, "activewindow", &w); err != nil {
		return Window{}, err
	}
	return w, nil
}

// Monitors returns all monitors with geometry.
func (c *Client) Monitors(ctx context.Context) ([]Monitor, error) {
	var mons []Monitor
	if err := c.query(ctx, "monitors", &mons); err != nil {
		return nil, err
	}
	return mons, nil
}

// Clients returns all windows with geometry.
func (c *Client) Clients(ctx context.Context) ([]ClientWindow, error) {
	var cls []ClientWindow
	if err := c.query(ctx, "clients", &cls); err != nil {
		return nil, err
	}
	return cls, nil
}

// Version returns the running compositor version info.
func (c *Client) Version(ctx context.Context) (Version, error) {
	var v Version
	if err := c.query(ctx, "version", &v); err != nil {
		return Version{}, err
	}
	return v, nil
}

// Binds returns the active key bindings (`j/binds`).
func (c *Client) Binds(ctx context.Context) ([]Binding, error) {
	var out []Binding
	if err := c.query(ctx, "binds", &out); err != nil {
		return nil, err
	}
	return out, nil
}

// Eval evaluates a Lua expression in the Hyprland Lua config runtime
// (`eval <lua>`). Only an exact "ok" reply is success. Runtime binds
// created with hl.bind are session-scoped: a config reload clears them.
func (c *Client) Eval(ctx context.Context, lua string) error {
	if strings.TrimSpace(lua) == "" {
		return errors.New("hyprland: empty eval")
	}
	reply, err := c.request(ctx, "eval "+lua)
	if err != nil {
		return err
	}
	trimmed := strings.TrimSpace(reply)
	if trimmed != "ok" {
		return fmt.Errorf("hyprland: eval: %s", trimmed)
	}
	return nil
}

// Bind adds a runtime key binding for combo ("SUPER + SHIFT + D") that
// runs command, tagged with description for later cleanup.
func (c *Client) Bind(ctx context.Context, combo, command, description string) error {
	lua := fmt.Sprintf(
		"hl.bind(%s, hl.dsp.exec_cmd(%s), { description = %s })",
		luaString(combo), luaString(command), luaString(description),
	)
	return c.Eval(ctx, lua)
}

// BindRelease adds a runtime binding that fires on key release instead of
// press (hold-to-talk release binds). Release binds are session-scoped
// like press binds.
func (c *Client) BindRelease(ctx context.Context, combo, command, description string) error {
	lua := fmt.Sprintf(
		"hl.bind(%s, hl.dsp.exec_cmd(%s), { description = %s, release = true })",
		luaString(combo), luaString(command), luaString(description),
	)
	return c.Eval(ctx, lua)
}

// Unbind removes runtime bind(s) for combo.
func (c *Client) Unbind(ctx context.Context, combo string) error {
	return c.Eval(ctx, "hl.unbind("+luaString(combo)+")")
}

// luaString quotes s as a Lua long-bracket string, growing the equals
// delimiter until the closing bracket cannot appear inside s.
func luaString(s string) string {
	level := "="
	for strings.Contains(s, "]"+level+"]") {
		level += "="
	}
	return "[" + level + "[" + s + "]" + level + "]"
}

// Reload is the convenience form for one-shot callers (steno hotkey
// --install / --uninstall) that just need to reload the compositor config.
func Reload(ctx context.Context) error {
	c, err := New()
	if err != nil {
		return err
	}
	return c.Reload(ctx)
}

// Reload asks the compositor to reload its configuration (`reload`).
func (c *Client) Reload(ctx context.Context) error {
	reply, err := c.request(ctx, "reload")
	if err != nil {
		return err
	}
	if strings.TrimSpace(reply) != "ok" {
		return fmt.Errorf("hyprland: reload: %s", strings.TrimSpace(reply))
	}
	return nil
}

func (c *Client) setDialect(d string) {
	c.mu.Lock()
	c.dialect = d
	c.mu.Unlock()
}

// dispatch sends a dispatcher command, trying the Lua expression form
// first (Hyprland 0.57+ Lua builds), then the classic keyword form. The
// winner is cached. Only exact "ok" is success: "warning:" replies mean
// the command parsed but did not take effect.
func (c *Client) dispatch(ctx context.Context, lua, classic string) error {
	c.mu.Lock()
	dialect := c.dialect
	c.mu.Unlock()

	if dialect != dialectClassic {
		reply, err := c.request(ctx, "dispatch "+lua)
		if err != nil {
			return err
		}
		trimmed := strings.TrimSpace(reply)
		if trimmed == "ok" {
			c.setDialect(dialectLua)
			return nil
		}
		// A warning is a semantic failure on an accepted dialect (for
		// example "window not found"); do not mask it with a classic retry.
		if strings.HasPrefix(trimmed, "warning:") {
			return fmt.Errorf("hyprland: dispatch: %s", trimmed)
		}
		// Otherwise fall through: classic builds reject Lua syntax.
	}

	reply, err := c.request(ctx, "dispatch "+classic)
	if err != nil {
		return err
	}
	trimmed := strings.TrimSpace(reply)
	if trimmed != "ok" {
		return fmt.Errorf("hyprland: dispatch: %s", trimmed)
	}
	c.setDialect(dialectClassic)
	return nil
}

// FocusWindow switches compositor focus to the window with this address.
func (c *Client) FocusWindow(ctx context.Context, address string) error {
	if !addrRe.MatchString(address) {
		return fmt.Errorf("hyprland: invalid window address %q", address)
	}
	lua := fmt.Sprintf(`hl.dsp.focus({ window = %q })`, "address:"+address)
	classic := "focuswindow address:" + address
	return c.dispatch(ctx, lua, classic)
}

// FocusWindowNoWarp switches compositor focus without moving the pointer.
// Hyprland's focus dispatcher always warps to the target window, so the Lua
// runtime temporarily disables cursor:no_warps for the synchronous focus
// call and restores the previous value before returning.
func (c *Client) FocusWindowNoWarp(ctx context.Context, address string) error {
	if !addrRe.MatchString(address) {
		return fmt.Errorf("hyprland: invalid window address %q", address)
	}
	lua := fmt.Sprintf(
		`local prev = hl.get_config("cursor:no_warps") == true; `+
			`hl.config({ cursor = { no_warps = true } }); `+
			`local ok, err = pcall(function() hl.dispatch(hl.dsp.focus({ window = %q })) end); `+
			`hl.config({ cursor = { no_warps = prev } }); `+
			`if not ok then error(err) end`,
		"address:"+address,
	)
	return c.Eval(ctx, lua)
}

// SetWindowNoFocus toggles a runtime no_focus override for one window. While
// set, Hyprland ignores focus requests for that window and hit-testing skips
// it, so callers must clear it as soon as the interaction ends.
func (c *Client) SetWindowNoFocus(ctx context.Context, address string, enabled bool) error {
	if !addrRe.MatchString(address) {
		return fmt.Errorf("hyprland: invalid window address %q", address)
	}
	value := "0"
	if enabled {
		value = "1"
	}
	lua := fmt.Sprintf(
		`hl.dsp.window.set_prop({ prop = "no_focus", value = %q, window = %q })`,
		value, "address:"+address,
	)
	classic := fmt.Sprintf("setprop no_focus %s,address:%s", value, address)
	return c.dispatch(ctx, lua, classic)
}

// MoveWindow moves the window with this address to the absolute layout
// coordinates (x, y). Hyprland expects top-left screen coordinates and
// validates the address before interpolation.
func (c *Client) MoveWindow(ctx context.Context, address string, x, y int) error {
	if !addrRe.MatchString(address) {
		return fmt.Errorf("hyprland: invalid window address %q", address)
	}
	lua := fmt.Sprintf(
		`hl.dsp.window.move({ x = %d, y = %d, window = %q })`,
		x, y, "address:"+address,
	)
	classic := fmt.Sprintf("movewindowpixel exact %d %d,address:%s", x, y, address)
	return c.dispatch(ctx, lua, classic)
}

// CursorPos returns the global layout coordinates of the pointer
// (`cursorpos` reply "x, y").
func (c *Client) CursorPos(ctx context.Context) (int, int, error) {
	raw, err := c.request(ctx, "cursorpos")
	if err != nil {
		return 0, 0, err
	}
	trimmed := strings.TrimSpace(raw)
	left, right, ok := strings.Cut(trimmed, ",")
	if !ok {
		return 0, 0, fmt.Errorf("hyprland: parse cursorpos %q", trimmed)
	}
	x, err := strconv.Atoi(strings.TrimSpace(left))
	if err != nil {
		return 0, 0, fmt.Errorf("hyprland: parse cursorpos %q: %w", trimmed, err)
	}
	y, err := strconv.Atoi(strings.TrimSpace(right))
	if err != nil {
		return 0, 0, fmt.Errorf("hyprland: parse cursorpos %q: %w", trimmed, err)
	}
	return x, y, nil
}

// SendShortcut injects one chord into `window` ("activewindow" or
// "address:0x..."). mods are logical names: CTRL, SHIFT, ALT, SUPER.
// On Hyprland, `window` is a filter: the chord is only delivered when that
// window is focused, so callers focus the target first (see paste).
func (c *Client) SendShortcut(ctx context.Context, mods []string, key, window string) error {
	norm, err := normalizeMods(mods)
	if err != nil {
		return err
	}
	if !keyRe.MatchString(key) {
		return fmt.Errorf("hyprland: invalid key %q", key)
	}
	if !validWindow(window) {
		return fmt.Errorf("hyprland: invalid window selector %q", window)
	}
	lua := fmt.Sprintf(
		`hl.dsp.send_shortcut({ mods = %q, key = %q, window = %q })`,
		strings.Join(norm, " + "), strings.ToLower(key), window,
	)
	classic := fmt.Sprintf(
		"sendshortcut %s, %s, %s",
		strings.Join(norm, " "), strings.ToUpper(key), window,
	)
	return c.dispatch(ctx, lua, classic)
}

func normalizeMods(mods []string) ([]string, error) {
	out := make([]string, 0, len(mods))
	for _, m := range mods {
		m = strings.ToUpper(strings.TrimSpace(m))
		switch m {
		case "CTRL", "SHIFT", "ALT", "SUPER":
			out = append(out, m)
		default:
			return nil, fmt.Errorf("hyprland: invalid modifier %q", m)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("hyprland: no modifiers")
	}
	return out, nil
}

func validWindow(sel string) bool {
	if sel == "activewindow" {
		return true
	}
	if rest, ok := strings.CutPrefix(sel, "address:"); ok {
		return addrRe.MatchString(rest)
	}
	return false
}
