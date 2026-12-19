//go:build !linux

package notify

// Send is not implemented outside Linux yet. Callers keep the in-app prompt.
func Send(opts Options) (Notification, error) {
	return nil, ErrUnsupported
}
