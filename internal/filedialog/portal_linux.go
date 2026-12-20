//go:build linux

package filedialog

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"

	"github.com/godbus/dbus/v5"
)

const (
	portalDest   = "org.freedesktop.portal.Desktop"
	portalPath   = dbus.ObjectPath("/org/freedesktop/portal/desktop")
	portalIface  = "org.freedesktop.portal.FileChooser"
	requestIface = "org.freedesktop.portal.Request"
)

type portalPattern struct {
	Type  uint32
	Value string
}

type portalFilter struct {
	Name     string
	Patterns []portalPattern
}

// Save asks the desktop portal to show its native save dialog and returns
// the selected local path. ErrCancelled means the user cancelled; errors
// before a dialog is shown wrap ErrUnavailable so callers can fall back.
func Save(ctx context.Context, opts Options) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	conn, err := dbus.SessionBusPrivate()
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	if err := conn.Auth(nil); err != nil {
		_ = conn.Close()
		return "", fmt.Errorf("%w: auth: %v", ErrUnavailable, err)
	}
	if err := conn.Hello(); err != nil {
		_ = conn.Close()
		return "", fmt.Errorf("%w: hello: %v", ErrUnavailable, err)
	}
	defer func() { _ = conn.Close() }()

	if err := conn.AddMatchSignal(
		dbus.WithMatchInterface(requestIface),
		dbus.WithMatchMember("Response"),
	); err != nil {
		return "", fmt.Errorf("%w: match response: %v", ErrUnavailable, err)
	}
	signals := make(chan *dbus.Signal, 4)
	conn.Signal(signals)

	token := newToken()
	callOpts := portalOptions(token, opts)
	obj := conn.Object(portalDest, portalPath)
	call := obj.Call(portalIface+".SaveFile", 0, "", opts.Title, callOpts)
	if call.Err != nil {
		return "", fmt.Errorf("%w: SaveFile: %v", ErrUnavailable, call.Err)
	}
	var handle dbus.ObjectPath
	if err := call.Store(&handle); err != nil {
		return "", fmt.Errorf("%w: SaveFile reply: %v", ErrUnavailable, err)
	}
	if handle == "" {
		return "", fmt.Errorf("%w: portal returned empty request handle", ErrUnavailable)
	}

	for {
		select {
		case sig, ok := <-signals:
			if !ok || sig == nil {
				return "", fmt.Errorf("%w: response channel closed", ErrUnavailable)
			}
			if sig.Path != handle || sig.Name != requestIface+".Response" {
				continue
			}
			return handleResponse(sig)
		case <-ctx.Done():
			_ = conn.Object(portalDest, handle).Call(requestIface+".Close", 0).Err
			return "", ctx.Err()
		}
	}
}

func newToken() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("steno_save_%d_%s", os.Getpid(), hex.EncodeToString(b[:]))
}

func portalOptions(token string, opts Options) map[string]dbus.Variant {
	out := map[string]dbus.Variant{
		"handle_token": dbus.MakeVariant(token),
		"modal":        dbus.MakeVariant(true),
	}
	if strings.TrimSpace(opts.DefaultName) != "" {
		out["current_name"] = dbus.MakeVariant(opts.DefaultName)
	}
	var filters []portalFilter
	for _, f := range opts.Filters {
		var patterns []portalPattern
		for _, p := range strings.Split(f.Pattern, ";") {
			p = strings.TrimSpace(p)
			if p == "" {
				continue
			}
			patterns = append(patterns, portalPattern{Type: 0, Value: p})
		}
		if len(patterns) > 0 {
			filters = append(filters, portalFilter{Name: f.Name, Patterns: patterns})
		}
	}
	if len(filters) > 0 {
		out["filters"] = dbus.MakeVariant(filters)
	}
	return out
}

func handleResponse(sig *dbus.Signal) (string, error) {
	if len(sig.Body) < 2 {
		return "", errors.New("filedialog: malformed portal response")
	}
	response, ok := sig.Body[0].(uint32)
	if !ok {
		return "", errors.New("filedialog: invalid portal response code")
	}
	switch response {
	case 0:
	case 1:
		return "", ErrCancelled
	default:
		return "", fmt.Errorf("filedialog: portal response %d", response)
	}
	results, ok := sig.Body[1].(map[string]dbus.Variant)
	if !ok {
		return "", errors.New("filedialog: invalid portal results")
	}
	urisVar, ok := results["uris"]
	if !ok {
		return "", errors.New("filedialog: portal response has no uris")
	}
	uris, ok := urisVar.Value().([]string)
	if !ok || len(uris) == 0 {
		return "", errors.New("filedialog: portal response has no selected uri")
	}
	return fileURIToPath(uris[0])
}

func fileURIToPath(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("filedialog: parse uri %q: %w", raw, err)
	}
	if !strings.EqualFold(u.Scheme, "file") {
		return "", fmt.Errorf("filedialog: unsupported uri scheme %q", u.Scheme)
	}
	if u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
		return "", fmt.Errorf("filedialog: unsupported file uri host %q", u.Host)
	}
	if u.Path == "" || u.Path == "/" {
		return "", fmt.Errorf("filedialog: empty path in uri %q", raw)
	}
	return u.Path, nil
}
