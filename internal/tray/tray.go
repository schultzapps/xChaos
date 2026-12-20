// Package tray puts xChaos in the macOS menu bar and the Windows
// notification area (system tray), so the console can be reopened and the
// client started or stopped after the browser has been closed.
package tray

import "xchaos/internal/app"

// Options configures Run.
type Options struct {
	App  *app.App
	Open func() // opens the console in the browser
}

// Run shows the tray icon and blocks until the app quits (from the console,
// the tray's "Quit xChaos" or a signal). It must be called from the main
// goroutine. Where there is no tray support (Linux, or a Mac build without
// cgo) it returns false at once.
func Run(o Options) bool { return run(o) }
