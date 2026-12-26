//go:build linux

package hyprland

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeInstance starts a Unix socket server at <runtime>/hypr/<name>/.socket.sock
// and sets XDG_RUNTIME_DIR to the fake runtime root.
type fakeInstance struct {
	t       *testing.T
	dir     string
	mu      sync.Mutex
	reqs    []string
	handler func(req string) string
}

func newFakeRuntime(t *testing.T) string {
	t.Helper()
	root, err := os.MkdirTemp("", "steno-hypr-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	t.Setenv("XDG_RUNTIME_DIR", root)
	t.Setenv("HYPRLAND_INSTANCE_SIGNATURE", "")
	return root
}

func startFake(t *testing.T, handler func(req string) string) *fakeInstance {
	t.Helper()
	root := newFakeRuntime(t)
	f := &fakeInstance{t: t, handler: handler}
	f.dir = filepath.Join(root, "hypr", "instance")
	if err := os.MkdirAll(f.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("unix", filepath.Join(f.dir, ".socket.sock"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer func() { _ = c.Close() }()
				buf := make([]byte, 4096)
				n, err := c.Read(buf)
				if err != nil || n == 0 {
					return
				}
				req := string(buf[:n])
				f.mu.Lock()
				f.reqs = append(f.reqs, req)
				h := f.handler
				f.mu.Unlock()
				reply := "ok"
				if h != nil {
					reply = h(req)
				}
				_, _ = c.Write([]byte(reply))
			}(conn)
		}
	}()
	return f
}

func (f *fakeInstance) requests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.reqs...)
}

func TestQueries(t *testing.T) {
	f := startFake(t, func(req string) string {
		switch req {
		case "j/activewindow":
			return `{"address":"0xabc","class":"org.example.App","title":"Hi","at":[10,20],"size":[300,200]}`
		case "j/monitors":
			return `[{"id":0,"name":"DP-1","x":0,"y":0,"width":1920,"height":1080,"scale":1.25,"focused":true}]`
		case "j/clients":
			return `[{"address":"0xabc","class":"org.example.App","at":[10,20],"size":[300,200]}]`
		case "j/version":
			return `{"branch":"v0.57.2","commit":"deadbeef","version":"0.57.2"}`
		}
		return "error: unexpected " + req
	})
	c, err := New()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	w, err := c.ActiveWindow(ctx)
	if err != nil || w.Address != "0xabc" || w.Class != "org.example.App" || w.At[0] != 10 || w.Size[1] != 200 {
		t.Fatalf("ActiveWindow = %+v, err=%v", w, err)
	}
	mons, err := c.Monitors(ctx)
	if err != nil || len(mons) != 1 || mons[0].Width != 1920 || mons[0].Name != "DP-1" || !mons[0].Focused || mons[0].Scale != 1.25 {
		t.Fatalf("Monitors = %+v, err=%v", mons, err)
	}
	cls, err := c.Clients(ctx)
	if err != nil || len(cls) != 1 || cls[0].Address != "0xabc" {
		t.Fatalf("Clients = %+v, err=%v", cls, err)
	}
	v, err := c.Version(ctx)
	if err != nil || v.Version != "0.57.2" || v.Commit != "deadbeef" {
		t.Fatalf("Version = %+v, err=%v", v, err)
	}
	// Requests must be sent without trailing newline (Hyprland answers
	// "unknown request" to "j/version\n").
	for _, req := range f.requests() {
		if strings.HasSuffix(req, "\n") {
			t.Fatalf("request has trailing newline: %q", req)
		}
	}
}

func TestFocusWindowLua(t *testing.T) {
	f := startFake(t, func(string) string { return "ok" })
	c, err := New()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.FocusWindow(context.Background(), "0xabc"); err != nil {
		t.Fatal(err)
	}
	want := `dispatch hl.dsp.focus({ window = "address:0xabc" })`
	got := f.requests()
	if len(got) != 1 || got[0] != want {
		t.Fatalf("requests = %q, want [%q]", got, want)
	}
}

func TestFocusWindowNoWarp(t *testing.T) {
	f := startFake(t, func(string) string { return "ok" })
	c, err := New()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.FocusWindowNoWarp(context.Background(), "0xabc"); err != nil {
		t.Fatal(err)
	}
	got := f.requests()
	if len(got) != 1 {
		t.Fatalf("requests = %q", got)
	}
	for _, want := range []string{
		"eval ", `hl.get_config("cursor:no_warps")`, `cursor = { no_warps = true }`,
		`hl.dsp.focus({ window = "address:0xabc" })`, `cursor = { no_warps = prev }`,
	} {
		if !strings.Contains(got[0], want) {
			t.Fatalf("request %q missing %q", got[0], want)
		}
	}
}

func TestSetWindowNoFocusLua(t *testing.T) {
	f := startFake(t, func(string) string { return "ok" })
	c, err := New()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.SetWindowNoFocus(context.Background(), "0xabc", true); err != nil {
		t.Fatal(err)
	}
	if err := c.SetWindowNoFocus(context.Background(), "0xabc", false); err != nil {
		t.Fatal(err)
	}
	reqs := f.requests()
	if len(reqs) != 2 ||
		reqs[0] != `dispatch hl.dsp.window.set_prop({ prop = "no_focus", value = "1", window = "address:0xabc" })` ||
		reqs[1] != `dispatch hl.dsp.window.set_prop({ prop = "no_focus", value = "0", window = "address:0xabc" })` {
		t.Fatalf("requests = %q", reqs)
	}
}

func TestMoveWindowLua(t *testing.T) {
	f := startFake(t, func(string) string { return "ok" })
	c, err := New()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.MoveWindow(context.Background(), "0xabc", 123, 45); err != nil {
		t.Fatal(err)
	}
	want := `dispatch hl.dsp.window.move({ x = 123, y = 45, window = "address:0xabc" })`
	got := f.requests()
	if len(got) != 1 || got[0] != want {
		t.Fatalf("requests = %q, want [%q]", got, want)
	}
}

func TestMoveWindowClassic(t *testing.T) {
	f := startFake(t, func(req string) string {
		if strings.Contains(req, "hl.dsp") {
			return "error: unexpected symbol near 'hl'"
		}
		return "ok"
	})
	c, err := New()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.MoveWindow(context.Background(), "0xabc", -10, 45); err != nil {
		t.Fatal(err)
	}
	reqs := f.requests()
	if len(reqs) != 2 || reqs[1] != "dispatch movewindowpixel exact -10 45,address:0xabc" {
		t.Fatalf("requests = %q", reqs)
	}
}

func TestCursorPos(t *testing.T) {
	_ = startFake(t, func(req string) string {
		if req != "cursorpos" {
			return "error: unexpected " + req
		}
		return "1234, 567\n"
	})
	c, err := New()
	if err != nil {
		t.Fatal(err)
	}
	x, y, err := c.CursorPos(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if x != 1234 || y != 567 {
		t.Fatalf("CursorPos = %d, %d", x, y)
	}
}

func TestSendShortcutLua(t *testing.T) {
	f := startFake(t, func(string) string { return "ok" })
	c, err := New()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.SendShortcut(context.Background(), []string{"ctrl", "shift"}, "v", "activewindow"); err != nil {
		t.Fatal(err)
	}
	want := `dispatch hl.dsp.send_shortcut({ mods = "CTRL + SHIFT", key = "v", window = "activewindow" })`
	got := f.requests()
	if len(got) != 1 || got[0] != want {
		t.Fatalf("requests = %q, want [%q]", got, want)
	}
}

func TestDialectFallbackToClassic(t *testing.T) {
	f := startFake(t, func(req string) string {
		if strings.Contains(req, "hl.dsp") {
			return "error: unexpected symbol near 'hl'"
		}
		return "ok"
	})
	c, err := New()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := c.FocusWindow(ctx, "0xabc"); err != nil {
		t.Fatal(err)
	}
	// Second call should go straight to the classic form.
	if err := c.FocusWindow(ctx, "0xdef"); err != nil {
		t.Fatal(err)
	}
	reqs := f.requests()
	if len(reqs) != 3 {
		t.Fatalf("requests = %q, want Lua probe + 2 classic", reqs)
	}
	if reqs[0] != `dispatch hl.dsp.focus({ window = "address:0xabc" })` {
		t.Fatalf("first = %q", reqs[0])
	}
	if reqs[1] != "dispatch focuswindow address:0xabc" || reqs[2] != "dispatch focuswindow address:0xdef" {
		t.Fatalf("classic requests = %q", reqs[1:])
	}
}

func TestClassicSendShortcut(t *testing.T) {
	f := startFake(t, func(req string) string {
		if strings.Contains(req, "hl.dsp") {
			return "error: invalid dispatcher"
		}
		return "ok"
	})
	c, err := New()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.SendShortcut(context.Background(), []string{"CTRL"}, "v", "activewindow"); err != nil {
		t.Fatal(err)
	}
	reqs := f.requests()
	if len(reqs) != 2 || reqs[1] != "dispatch sendshortcut CTRL, V, activewindow" {
		t.Fatalf("requests = %q", reqs)
	}
}

func TestWarningIsErrorWithoutClassicRetry(t *testing.T) {
	f := startFake(t, func(string) string {
		return `warning: =[C]:-1: hl.focus: window not found`
	})
	c, err := New()
	if err != nil {
		t.Fatal(err)
	}
	err = c.FocusWindow(context.Background(), "0xabc")
	if err == nil || !strings.Contains(err.Error(), "window not found") {
		t.Fatalf("err = %v", err)
	}
	if n := len(f.requests()); n != 1 {
		t.Fatalf("request count = %d, want 1", n)
	}
}

func TestInvalidArguments(t *testing.T) {
	f := startFake(t, func(string) string { return "ok" })
	c, err := New()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := c.FocusWindow(ctx, "not-an-address"); err == nil {
		t.Fatal("want invalid address error")
	}
	if err := c.SendShortcut(ctx, nil, "v", "activewindow"); err == nil {
		t.Fatal("want no modifiers error")
	}
	if err := c.SendShortcut(ctx, []string{"HYPER"}, "v", "activewindow"); err == nil {
		t.Fatal("want invalid modifier error")
	}
	if err := c.SendShortcut(ctx, []string{"CTRL"}, "v", "window"); err == nil {
		t.Fatal("want invalid window error")
	}
	if err := c.SendShortcut(ctx, []string{"CTRL"}, "v", "address:zzz"); err == nil {
		t.Fatal("want invalid address error")
	}
	if n := len(f.requests()); n != 0 {
		t.Fatalf("invalid args reached the socket: %q", f.requests())
	}
}

func TestNotRunning(t *testing.T) {
	_ = newFakeRuntime(t) // empty runtime dir, no hypr instance
	if _, err := New(); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("err = %v, want ErrNotRunning", err)
	}
}

func TestReload(t *testing.T) {
	_ = startFake(t, func(req string) string {
		if req != "reload" {
			return "error: unexpected " + req
		}
		return "ok"
	})
	c, err := New()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Reload(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestStaleInstanceSwitch(t *testing.T) {
	root := newFakeRuntime(t)
	// Live instance, older.
	liveDir := filepath.Join(root, "hypr", "live")
	if err := os.MkdirAll(liveDir, 0o700); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("unix", filepath.Join(liveDir, ".socket.sock"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer func() { _ = c.Close() }()
				buf := make([]byte, 4096)
				if n, err := c.Read(buf); err == nil && n > 0 {
					_, _ = c.Write([]byte("ok"))
				}
			}(conn)
		}
	}()
	old := time.Now().Add(-time.Hour)
	_ = os.Chtimes(liveDir, old, old)

	// Stale instance, newer: has a .socket.sock file nobody listens on.
	staleDir := filepath.Join(root, "hypr", "stale")
	if err := os.MkdirAll(staleDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(staleDir, ".socket.sock"), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	c, err := New()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.FocusWindow(context.Background(), "0xabc"); err != nil {
		t.Fatalf("switch to live instance failed: %v", err)
	}
}

func TestEnvSignaturePreferred(t *testing.T) {
	root := newFakeRuntime(t)
	// Two live instances; env signature must pick "chosen" even though
	// "newer" has a newer mtime.
	for _, name := range []string{"chosen", "newer"} {
		dir := filepath.Join(root, "hypr", name)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		ln, err := net.Listen("unix", filepath.Join(dir, ".socket.sock"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = ln.Close() })
		go func(l net.Listener, tag string) {
			for {
				conn, err := l.Accept()
				if err != nil {
					return
				}
				go func(c net.Conn) {
					defer func() { _ = c.Close() }()
					buf := make([]byte, 4096)
					if n, err := c.Read(buf); err == nil && n > 0 {
						_, _ = c.Write([]byte(`{"address":"0x1","class":"` + tag + `"}`))
					}
				}(conn)
			}
		}(ln, name)
		mod := time.Now()
		if name == "newer" {
			mod = mod.Add(time.Minute)
		}
		_ = os.Chtimes(dir, mod, mod)
	}
	t.Setenv("HYPRLAND_INSTANCE_SIGNATURE", "chosen")
	c, err := New()
	if err != nil {
		t.Fatal(err)
	}
	w, err := c.ActiveWindow(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if w.Class != "chosen" {
		t.Fatalf("class = %q, want env-signature instance", w.Class)
	}
}

func TestContextTimeout(t *testing.T) {
	release := make(chan struct{})
	_ = startFake(t, func(string) string {
		<-release
		return "ok"
	})
	defer close(release)
	c, err := New()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	err = c.FocusWindow(ctx, "0xabc")
	if err == nil {
		t.Fatal("want timeout error")
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("timeout took %v", d)
	}
}

func TestMalformedJSON(t *testing.T) {
	_ = startFake(t, func(string) string { return "not json" })
	c, err := New()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.ActiveWindow(context.Background()); err == nil {
		t.Fatal("want parse error")
	}
}

func TestLiveInstanceQueries(t *testing.T) {
	if os.Getenv("STENO_HYPR_TEST") != "1" {
		t.Skip("set STENO_HYPR_TEST=1 to run against the live Hyprland instance")
	}
	c, err := New()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if v, err := c.Version(ctx); err != nil || v.Version == "" {
		t.Fatalf("Version = %+v, err=%v", v, err)
	}
	if mons, err := c.Monitors(ctx); err != nil || len(mons) == 0 {
		t.Fatalf("Monitors = %+v, err=%v", mons, err)
	}
	if _, err := c.ActiveWindow(ctx); err != nil {
		t.Fatalf("ActiveWindow: %v", err)
	}
	if _, err := c.Clients(ctx); err != nil {
		t.Fatalf("Clients: %v", err)
	}
}

func TestBinds(t *testing.T) {
	f := startFake(t, func(req string) string {
		if req != "j/binds" {
			return "error: unexpected " + req
		}
		return `[{"key":"D","modmask":65,"submap":"","description":"steno dictation"}]`
	})
	c, err := New()
	if err != nil {
		t.Fatal(err)
	}
	binds, err := c.Binds(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(binds) != 1 || binds[0].Key != "D" || binds[0].ModMask != 65 || binds[0].Description != "steno dictation" {
		t.Fatalf("binds = %+v", binds)
	}
	if reqs := f.requests(); len(reqs) != 1 || reqs[0] != "j/binds" {
		t.Fatalf("requests = %q", reqs)
	}
}

func TestBindUnbindEval(t *testing.T) {
	f := startFake(t, func(req string) string {
		if req == `eval hl.bind([=[SUPER + SHIFT + D]=], hl.dsp.exec_cmd([=[/bin/steno record]=]), { description = [=[steno dictation (app)]=] })` {
			return "ok"
		}
		if req == `eval hl.unbind([=[SUPER + SHIFT + D]=])` {
			return "ok"
		}
		return "warning: " + req
	})
	c, err := New()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := c.Bind(ctx, "SUPER + SHIFT + D", "/bin/steno record", "steno dictation (app)"); err != nil {
		t.Fatal(err)
	}
	if err := c.Unbind(ctx, "SUPER + SHIFT + D"); err != nil {
		t.Fatal(err)
	}
	// Repeated requests are not retried (eval is not a dispatch dialect
	// probe): exactly two calls reached the fake socket.
	if reqs := f.requests(); len(reqs) != 2 {
		t.Fatalf("requests = %q", reqs)
	}
}

func TestEvalErrors(t *testing.T) {
	f := startFake(t, func(string) string { return "warning: =[C]:-1: boom" })
	c, err := New()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Eval(context.Background(), "hl.bind()"); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("err = %v", err)
	}
	if err := c.Eval(context.Background(), " "); err == nil {
		t.Fatal("want empty eval error")
	}
	if n := len(f.requests()); n != 1 {
		t.Fatalf("request count = %d, want 1", n)
	}
}

func TestLuaStringGrowsDelimiter(t *testing.T) {
	if got := luaString("a]]b"); got != "[=[a]]b]=]" {
		t.Fatalf("luaString = %q", got)
	}
}

func TestBindReleaseEval(t *testing.T) {
	f := startFake(t, func(req string) string {
		if req == `eval hl.bind([=[SUPER + SHIFT + D]=], hl.dsp.exec_cmd([=[/bin/steno record --release]=]), { description = [=[steno stop (app hold)]=], release = true })` {
			return "ok"
		}
		return "warning: " + req
	})
	c, err := New()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.BindRelease(context.Background(), "SUPER + SHIFT + D", "/bin/steno record --release", "steno stop (app hold)"); err != nil {
		t.Fatal(err)
	}
	if reqs := f.requests(); len(reqs) != 1 {
		t.Fatalf("requests = %q", reqs)
	}
}
