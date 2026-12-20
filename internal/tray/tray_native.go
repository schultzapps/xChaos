//go:build windows || (darwin && cgo)

package tray

import (
	_ "embed"
	"runtime"
	"sync"
	"time"

	"fyne.io/systray"

	"xchaos/internal/app"
)

var (
	//go:embed icons/on.ico
	icoOn []byte
	//go:embed icons/off.ico
	icoOff []byte
	//go:embed icons/menubar.png
	pngOn []byte
	//go:embed icons/menubar-off.png
	pngOff []byte
)

func run(o Options) bool {
	systray.Run(func() { onReady(o) }, nil)
	return true
}

func setIcon(on bool) {
	if runtime.GOOS == "darwin" {
		if on {
			systray.SetTemplateIcon(pngOn, pngOn)
		} else {
			systray.SetTemplateIcon(pngOff, pngOff)
		}
		return
	}
	if on {
		systray.SetIcon(icoOn)
	} else {
		systray.SetIcon(icoOff)
	}
}

func onReady(o Options) {
	a := o.App
	// Quitting from the console, the tray or Ctrl-C all close a.Quit().
	go func() { <-a.Quit(); systray.Quit() }()
	setIcon(false)
	systray.SetTooltip("xChaos")

	status := systray.AddMenuItem("xChaos: Stopped", "")
	status.Disable()
	systray.AddSeparator()
	open := systray.AddMenuItem("Open xChaos Console", "Show the console in your browser")
	systray.AddSeparator()
	start := systray.AddMenuItem("Start", "Connect to the session in your settings")
	restart := systray.AddMenuItem("Restart", "Stop and start again with the current settings")
	stop := systray.AddMenuItem("Stop", "Disconnect from the session")
	systray.AddSeparator()
	quitItem := systray.AddMenuItem("Quit xChaos", "Stop the client and close xChaos")

	// Windows: a left click opens the console, a right click shows the menu
	// (as most tray apps do). On a Mac a click always shows the menu.
	if runtime.GOOS == "windows" {
		systray.SetOnTapped(o.Open)
	}

	refresh := make(chan struct{}, 1)
	poke := func() {
		select {
		case refresh <- struct{}{}:
		default:
		}
	}
	// Start can take a few seconds (port mapping, finding the Xbox), so run
	// actions off the menu's goroutine and refresh the menu straight after.
	var busy sync.Mutex
	act := func(f func()) {
		go func() {
			if !busy.TryLock() {
				return // one action at a time
			}
			defer busy.Unlock()
			poke()
			f()
			poke()
		}()
	}

	go func() {
		last := app.Brief{Text: "?"}
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		for {
			b := a.Brief()
			if b != last {
				last = b
				status.SetTitle("xChaos: " + b.Text)
				systray.SetTooltip("xChaos: " + b.Text)
				setIcon(b.Connected)
				enable(start, !b.Running && !b.Busy)
				enable(restart, b.Running)
				enable(stop, b.Running)
			}
			select {
			case <-tick.C:
			case <-refresh:
			case <-a.Quit():
				return
			}
		}
	}()

	go func() {
		for {
			select {
			case <-open.ClickedCh:
				o.Open()
			case <-start.ClickedCh:
				act(func() { a.Start() })
			case <-restart.ClickedCh:
				act(func() { a.Restart() })
			case <-stop.ClickedCh:
				act(a.Stop)
			case <-quitItem.ClickedCh:
				a.RequestQuit()
				return
			case <-a.Quit():
				return
			}
		}
	}()
}

func enable(m *systray.MenuItem, on bool) {
	if on {
		m.Enable()
	} else {
		m.Disable()
	}
}
