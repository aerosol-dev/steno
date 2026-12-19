//go:build linux

// Package dashboardinstance enforces one running steno-dashboard process.
// A second launch sends "show" to the primary over a private Unix socket
// and exits, so the tray has one icon and one owner for capture.
package dashboardinstance

import (
	"bufio"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Owner is the primary instance's listening endpoint.
type Owner struct {
	listener net.Listener
	path     string
	shows    chan struct{}
	done     chan struct{}
	once     sync.Once
}

// SocketPath returns $XDG_RUNTIME_DIR/steno/dashboard.sock.
func SocketPath() string {
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if dir == "" {
		dir = os.TempDir()
	}
	return filepath.Join(dir, "steno", "dashboard.sock")
}

// Claim acquires the single-instance socket. If another dashboard owns it,
// Claim sends "show" to that instance and returns existing=true. A stale
// socket left by a crashed process is removed and reclaimed.
func Claim() (*Owner, bool, error) {
	path := SocketPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, false, err
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		if showExisting(path) {
			return nil, true, nil
		}
		// Dial failed: the socket file is stale.
		_ = os.Remove(path)
		ln, err = net.Listen("unix", path)
		if err != nil {
			if showExisting(path) {
				return nil, true, nil
			}
			return nil, false, err
		}
	}
	_ = os.Chmod(path, 0o600)
	c := &Owner{
		listener: ln,
		path:     path,
		shows:    make(chan struct{}, 1),
		done:     make(chan struct{}),
	}
	go c.acceptLoop()
	return c, false, nil
}

func showExisting(path string) bool {
	conn, err := net.DialTimeout("unix", path, 500*time.Millisecond)
	if err != nil {
		return false
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(time.Second))
	if _, err := conn.Write([]byte("show\n")); err != nil {
		return true
	}
	// Read an acknowledgement so a just-closing primary is still treated
	// as the existing owner. Timeout means the socket exists and accepted.
	sc := bufio.NewScanner(conn)
	_ = sc.Scan()
	return true
}

func (c *Owner) acceptLoop() {
	for {
		conn, err := c.listener.Accept()
		if err != nil {
			return
		}
		go c.handle(conn)
	}
}

func (c *Owner) handle(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
	sc := bufio.NewScanner(conn)
	if !sc.Scan() {
		return
	}
	line := strings.TrimSpace(sc.Text())
	if line != "show" {
		_, _ = conn.Write([]byte("error\n"))
		return
	}
	select {
	case c.shows <- struct{}{}:
	default:
	}
	_, _ = conn.Write([]byte("ok\n"))
}

// Shows yields one signal when another launch (or tray activation) asks
// the primary dashboard to restore itself.
func (c *Owner) Shows() <-chan struct{} {
	if c == nil {
		return nil
	}
	return c.shows
}

// Done closes when Close is called.
func (c *Owner) Done() <-chan struct{} {
	if c == nil {
		return nil
	}
	return c.done
}

// Close releases the socket. Safe to call multiple times.
func (c *Owner) Close() {
	if c == nil {
		return
	}
	c.once.Do(func() {
		close(c.done)
		_ = c.listener.Close()
		_ = os.Remove(c.path)
	})
}

// ErrUnsupported is returned by Claim on platforms without a single
// instance implementation yet.
var ErrUnsupported = errors.New("dashboard single-instance not supported")
