package hotkey

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"steno/platform"
)

// Backend identifies the desktop mechanism used to bind the dictation
// hotkey while the app is running.
type Backend string

const (
	BackendHyprland Backend = "hyprland"
	BackendX11      Backend = "x11"
	BackendPortal   Backend = "global-shortcuts"
	BackendWindows  Backend = "win32"
	BackendNone     Backend = "none"
)

// Binding is a live hotkey registration that can be removed on shutdown or
// before rebinding.
type Binding interface {
	Close() error
}

// BindingInfo reports which backend was selected and its human-readable
// description.
type BindingInfo struct {
	Backend Backend
	Detail  string
}

type bindFunc func(context.Context, Parsed, string, string, func()) (Binding, error)

type bindBackend struct {
	backend Backend
	detail  string
	bind    bindFunc
}

// bindWithBackends tries the ordered backend list and returns the first
// success. Errors from earlier backends are preserved in the final error so
// Settings can report why automatic setup failed.
func bindWithBackends(ctx context.Context, p Parsed, pressCmd, releaseCmd string, onTrigger func(), backends []bindBackend) (BindingInfo, Binding, error) {
	if len(backends) == 0 {
		return BindingInfo{}, nil, errors.New("no automatic hotkey backend available for this session")
	}
	var failures []string
	for _, b := range backends {
		if b.bind == nil {
			continue
		}
		binding, err := b.bind(ctx, p, pressCmd, releaseCmd, onTrigger)
		if err == nil && binding != nil {
			detail := b.detail
			if detail == "" {
				detail = string(b.backend)
			}
			return BindingInfo{Backend: b.backend, Detail: detail}, binding, nil
		}
		if err == nil {
			err = errors.New("backend returned no binding")
		}
		failures = append(failures, string(b.backend)+": "+err.Error())
	}
	return BindingInfo{}, nil, fmt.Errorf("automatic hotkey bind failed: %s", strings.Join(failures, "; "))
}

// backendOrder is the deterministic preference order for a detected
// desktop. Hyprland IPC stays preferred where available; non-Hyprland
// Wayland uses the GlobalShortcuts portal; X11 uses XGrabKey first with
// the portal as fallback.
func backendOrder(env platform.Info) []Backend {
	if env.Desktop == "Hyprland" {
		return []Backend{BackendHyprland, BackendPortal}
	}
	switch env.Session {
	case "x11":
		return []Backend{BackendX11, BackendPortal}
	case "wayland":
		return []Backend{BackendPortal}
	default:
		return nil
	}
}

type bindingFunc func() error

func (f bindingFunc) Close() error {
	if f == nil {
		return nil
	}
	return f()
}
