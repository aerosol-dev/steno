package bar

import "strings"

// focusedWindow is the active-window snapshot needed for handback.
type focusedWindow struct {
	Class   string
	Address string
}

func (w focusedWindow) isDictationBar() bool {
	class := strings.ToLower(strings.TrimSpace(w.Class))
	return class == "steno-live" || class == "stenolivebar"
}

func captureFocusTarget(active focusedWindow) focusedWindow {
	if active.Address == "" || active.isDictationBar() {
		return focusedWindow{}
	}
	return active
}

func focusRestoreAddress(target, current focusedWindow) (string, bool) {
	if target.Address == "" || target.Address == current.Address {
		return "", false
	}
	if !current.isDictationBar() {
		return "", false
	}
	return target.Address, true
}

func (c *Controller) logFocusedWindow(stage string) focusedWindow {
	if c.ui == nil {
		return focusedWindow{}
	}
	class, addr, err := c.ui.FocusedWindow()
	if err != nil {
		Logf("focus %s: error=%v", stage, err)
		return focusedWindow{}
	}
	Logf("focus %s: class=%q addr=%s", stage, class, addr)
	return focusedWindow{Class: class, Address: addr}
}

func (c *Controller) restoreStolenFocus(target focusedWindow) {
	for _, delay := range c.focusRestoreDelays {
		c.sleep(delay)
		stage := "after show +" + delay.String()
		current := c.logFocusedWindow(stage)
		addr, ok := focusRestoreAddress(target, current)
		if !ok {
			continue
		}
		Logf("focus restore -> %s (stolen by %q %s)", addr, current.Class, current.Address)
		if err := c.ui.FocusWindow(addr); err != nil {
			Logf("focus restore failed: %v", err)
			return
		}
		c.logFocusedWindow("after restore")
		return
	}
}
