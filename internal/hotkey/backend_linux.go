//go:build linux

package hotkey

import (
	"context"
	"fmt"
	"time"

	"steno/internal/x11"
	"steno/platform"
)

// BindRuntime selects and installs the best hotkey backend for the current
// Linux session. The returned Binding lives until Close is called (normally
// dashboard shutdown or a Settings Apply rebind). The trigger callback is
// used by in-process backends (X11, GlobalShortcuts portal); Hyprland uses
// recordCmd through its existing IPC bind.
func BindRuntime(ctx context.Context, p Parsed, pressCmd, releaseCmd string, onTrigger func()) (BindingInfo, Binding, error) {
	env := platform.Detect()
	order := backendOrder(env)
	backends := make([]bindBackend, 0, len(order))
	for _, kind := range order {
		switch kind {
		case BackendHyprland:
			backends = append(backends, bindBackend{
				backend: BackendHyprland,
				detail:  "Hyprland IPC",
				bind: func(ctx context.Context, p Parsed, pressCmd, releaseCmd string, _ func()) (Binding, error) {
					if err := EnsureRuntimeBind(ctx, p, pressCmd, releaseCmd); err != nil {
						return nil, err
					}
					return bindingFunc(func() error {
						cctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
						defer cancel()
						return ClearRuntimeBind(cctx)
					}), nil
				},
			})
		case BackendX11:
			backends = append(backends, bindBackend{
				backend: BackendX11,
				detail:  "X11 key grab",
				bind: func(_ context.Context, p Parsed, _, _ string, onTrigger func()) (Binding, error) {
					if len(p) < 2 {
						return nil, fmt.Errorf("hotkey: incomplete combo %q", p.String())
					}
					mods := append([]string(nil), p[:len(p)-1]...)
					key := p[len(p)-1]
					closeFn, err := x11.GrabShortcut(mods, key, onTrigger)
					if err != nil {
						return nil, err
					}
					return bindingFunc(closeFn), nil
				},
			})
		case BackendPortal:
			backends = append(backends, bindBackend{
				backend: BackendPortal,
				detail:  "Global Shortcuts portal",
				bind: func(ctx context.Context, p Parsed, _, _ string, onTrigger func()) (Binding, error) {
					if onTrigger == nil {
						return nil, fmt.Errorf("hotkey: portal trigger callback is missing")
					}
					return bindPortalGlobalShortcut(ctx, p, onTrigger)
				},
			})
		}
	}
	return bindWithBackends(ctx, p, pressCmd, releaseCmd, onTrigger, backends)
}
