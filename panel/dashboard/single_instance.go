package main

// watchDashboardInstance forwards a second launch's "show" request to the
// existing dashboard window without creating another Wails app or tray icon.
func (a *App) watchDashboardInstance() {
	if a.instance == nil {
		return
	}
	go func() {
		for {
			select {
			case <-a.ctx.Done():
				return
			case <-a.instance.Done():
				return
			case <-a.instance.Shows():
				go a.restoreDashboard()
			}
		}
	}()
}
