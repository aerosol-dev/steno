//go:build !linux

package hyprland

import "context"

// Client is a stub on non-Linux platforms: Hyprland is Linux-only.
type Client struct{}

// New returns ErrUnsupported off Linux.
func New() (*Client, error) { return nil, ErrUnsupported }

func (c *Client) ActiveWindow(context.Context) (Window, error)    { return Window{}, ErrUnsupported }
func (c *Client) Monitors(context.Context) ([]Monitor, error)     { return nil, ErrUnsupported }
func (c *Client) Clients(context.Context) ([]ClientWindow, error) { return nil, ErrUnsupported }
func (c *Client) Version(context.Context) (Version, error)        { return Version{}, ErrUnsupported }
func (c *Client) Binds(context.Context) ([]Binding, error)        { return nil, ErrUnsupported }
func (c *Client) Eval(context.Context, string) error              { return ErrUnsupported }
func (c *Client) Bind(context.Context, string, string, string) error {
	return ErrUnsupported
}
func (c *Client) Unbind(context.Context, string) error { return ErrUnsupported }
func (c *Client) Reload(context.Context) error         { return ErrUnsupported }

// Reload is unavailable off Linux.
func Reload(context.Context) error                          { return ErrUnsupported }
func (c *Client) FocusWindow(context.Context, string) error           { return ErrUnsupported }
func (c *Client) FocusWindowNoWarp(context.Context, string) error     { return ErrUnsupported }
func (c *Client) SetWindowNoFocus(context.Context, string, bool) error { return ErrUnsupported }
func (c *Client) SendShortcut(context.Context, []string, string, string) error {
	return ErrUnsupported
}
