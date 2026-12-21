//go:build !linux && !windows

package tray

// Start is a no-op on non-Linux systems until their native tray facade is built.
func Start(Options) (func(), error) {
	return func() {}, nil
}
