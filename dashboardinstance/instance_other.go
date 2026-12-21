//go:build !linux && !windows

package dashboardinstance

// Claim is a no-op outside Linux until a per-OS single-instance facade is
// implemented.
func Claim() (*Owner, bool, error) {
	return nil, false, nil
}

type Owner struct{}

func (c *Owner) Shows() <-chan struct{} { return nil }
func (c *Owner) Done() <-chan struct{}  { return nil }
func (c *Owner) Close()                 {}
