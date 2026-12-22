//go:build !linux && !windows

package notify

// Send is not implemented outside Linux and Windows yet. Callers keep the in-app prompt.
func Send(opts Options) (Notification, error) {
	return nil, ErrUnsupported
}
