// Package app ties together the client, the optional built-in host server,
// packet capture and saved settings. The web console drives it.
package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"xchaos/internal/capture"
	"xchaos/internal/client"
	"xchaos/internal/frame"
	"xchaos/internal/proto"
	"xchaos/internal/server"
)

// Session is what a start produces.
type Session struct {
	Engine  *client.Engine
	Server  *server.Server // non-nil when hosting
	Cleanup func()
}

// Starter builds a session from settings. The demo supplies its own.
type Starter func(a *App, cfg Config) (*Session, error)

// App is the running application.
type App struct {
	mu       sync.Mutex
	cfg      Config
	cfgPath  string
	starter  Starter
	demo     bool
	sess     *Session
	lastErr  string
	busy     bool
	events   []client.Event
	logger   *log.Logger
	quit     chan struct{}
	quitOnce sync.Once
	reach    Reach
	npcap    npcapStatus
	inst     Options // JustInstalled, CanUninstall, Uninstall
}

// npcapStatus tracks the "Install Npcap" button (Windows).
type npcapStatus struct {
	State string // "", working, installer, done, error
	Msg   string
}

// Options configures New.
type Options struct {
	ConfigPath string // "" = in-memory only (demo)
	Config     *Config
	Starter    Starter
	Demo       bool
	LogFile    string

	JustInstalled bool         // Windows: first run after installing itself
	CanUninstall  bool         // Windows: this is the installed copy
	Uninstall     func() error // removes the installed program (Windows)
}

// New creates the app.
func New(o Options) *App {
	a := &App{cfgPath: o.ConfigPath, starter: o.Starter, demo: o.Demo, quit: make(chan struct{}),
		inst: Options{JustInstalled: o.JustInstalled, CanUninstall: o.CanUninstall && o.Uninstall != nil, Uninstall: o.Uninstall}}
	if a.starter == nil {
		a.starter = realStart
	}
	if o.Config != nil {
		a.cfg = *o.Config
	} else if o.ConfigPath != "" {
		a.cfg = LoadConfig(o.ConfigPath)
	} else {
		a.cfg = DefaultConfig()
	}
	var w io.Writer = io.Discard
	if o.LogFile != "" {
		if fi, err := os.Stat(o.LogFile); err == nil && fi.Size() > 5<<20 {
			os.Rename(o.LogFile, o.LogFile+".old")
		}
		if f, err := os.OpenFile(o.LogFile, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
			w = f
		}
	}
	a.logger = log.New(w, "", log.LstdFlags)
	return a
}

// Quit returns a channel closed when the user quits from the console.
func (a *App) Quit() <-chan struct{} { return a.quit }

// Uninstall removes the installed program (Windows) and quits. Settings
// are kept.
// InstalledNoticeSeen hides the "xChaos is installed" banner for good (it
// shows only on the first run after installing, until Got it is clicked).
func (a *App) InstalledNoticeSeen() {
	a.mu.Lock()
	a.inst.JustInstalled = false
	a.mu.Unlock()
}

func (a *App) Uninstall() error {
	if !a.inst.CanUninstall {
		return errors.New("this copy of xChaos isn't installed, so there's nothing to uninstall: just delete it")
	}
	a.Stop()
	if err := a.inst.Uninstall(); err != nil {
		return err
	}
	a.Logf("info", "xChaos was uninstalled")
	go func() {
		time.Sleep(500 * time.Millisecond) // let the console get its answer
		a.RequestQuit()
	}()
	return nil
}

// RequestQuit stops everything and signals Quit.
func (a *App) RequestQuit() {
	a.Stop()
	a.quitOnce.Do(func() { close(a.quit) })
}

// Logf records an app-level event.
func (a *App) Logf(sev, msg string) {
	a.logger.Printf("[%s] %s", sev, msg)
	a.mu.Lock()
	a.events = append(a.events, client.Event{T: proto.NowMS(), Sev: sev, Msg: msg})
	if len(a.events) > 200 {
		a.events = a.events[len(a.events)-200:]
	}
	a.mu.Unlock()
}

// Config returns the settings.
func (a *App) Config() Config {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

// IsDemo reports demo mode.
func (a *App) IsDemo() bool { return a.demo }

// SetConfig validates and saves settings. Changes apply on (re)start.
func (a *App) SetConfig(c Config) error {
	if err := c.Validate(); err != nil {
		return err
	}
	a.mu.Lock()
	a.cfg = c
	path := a.cfgPath
	a.mu.Unlock()
	if path != "" {
		if err := SaveConfig(path, c); err != nil {
			return fmt.Errorf("could not save settings: %v", err)
		}
	}
	return nil
}

// Running reports whether a session is active.
func (a *App) Running() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.sess != nil
}

// Start starts the client (and the host server in host mode).
func (a *App) Start() error {
	a.mu.Lock()
	if a.sess != nil || a.busy {
		a.mu.Unlock()
		return errors.New("already running")
	}
	a.busy = true
	cfg := a.cfg
	a.mu.Unlock()

	sess, err := a.starter(a, cfg)

	a.mu.Lock()
	defer a.mu.Unlock()
	a.busy = false
	if err != nil {
		a.lastErr = err.Error()
		go a.Logf("error", "Could not start: "+err.Error())
		return err
	}
	a.sess, a.lastErr = sess, ""
	return nil
}

// Stop stops the session.
func (a *App) Stop() {
	a.mu.Lock()
	s := a.sess
	a.sess = nil
	a.mu.Unlock()
	if s == nil {
		return
	}
	s.Engine.Stop()
	if s.Cleanup != nil {
		s.Cleanup()
	}
	if s.Server != nil {
		s.Server.Close()
	}
	a.Logf("info", "Client stopped")
}

// Brief is a one-line status for the menu bar / system tray.
type Brief struct {
	Running   bool
	Connected bool
	Busy      bool
	Text      string // e.g. "Connected · 3 players" or "Stopped"
}

// Brief summarises the client's state without building the full View.
func (a *App) Brief() Brief {
	a.mu.Lock()
	sess, busy, lastErr, mode := a.sess, a.busy, a.lastErr, a.cfg.Mode
	a.mu.Unlock()
	switch {
	case busy:
		return Brief{Busy: true, Text: "Starting…"}
	case sess == nil && lastErr != "":
		return Brief{Text: "Stopped (could not start)"}
	case sess == nil:
		return Brief{Text: "Stopped"}
	}
	s := sess.Engine.Snapshot(false)
	b := Brief{Running: true}
	switch s.State {
	case client.StateConnected:
		b.Connected = true
		n := len(s.Peers) + 1
		word := "players"
		if n == 1 {
			word = "player"
		}
		b.Text = fmt.Sprintf("Connected · %d %s", n, word)
		if mode == "host" {
			b.Text = fmt.Sprintf("Your room · %d %s", n, word)
		}
	case client.StateReconnecting:
		b.Text = "Reconnecting…"
	case client.StateRejected, client.StateKicked:
		b.Text = "Not connected (see console)"
	default:
		b.Text = "Connecting…"
	}
	return b
}

// NeedNpcap reports whether the console should offer to install Npcap.
func (a *App) NeedNpcap() bool {
	return !a.demo && capture.CanInstallNpcap() && !capture.NpcapInstalled()
}

func (a *App) setNpcap(state, msg string) {
	a.mu.Lock()
	a.npcap = npcapStatus{State: state, Msg: msg}
	a.mu.Unlock()
}

// InstallNpcap downloads Npcap's official installer and opens it, in the
// background. Once Npcap is installed, a running client restarts so packet
// capture starts, with no need to restart xChaos.
func (a *App) InstallNpcap() error {
	if !a.NeedNpcap() {
		return errors.New("Npcap is already installed")
	}
	a.mu.Lock()
	if st := a.npcap.State; st == "working" || st == "installer" {
		a.mu.Unlock()
		return errors.New("Npcap is already being installed")
	}
	a.npcap = npcapStatus{State: "working", Msg: "Starting…"}
	a.mu.Unlock()
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		defer cancel()
		go func() {
			select {
			case <-a.quit:
				cancel()
			case <-ctx.Done():
			}
		}()
		err := capture.InstallNpcap(ctx, func(step string) { a.setNpcap("working", step) })
		if err != nil {
			a.setNpcap("error", err.Error())
			a.Logf("error", "Npcap install: "+err.Error())
			return
		}
		a.setNpcap("installer", "Npcap's installer is open. Click Yes if Windows asks, keep the default options and click Install. xChaos continues by itself when it's done.")
		a.Logf("info", "Opened the Npcap installer (downloaded from npcap.com, signature checked)")
		deadline := time.Now().Add(30 * time.Minute)
		for time.Now().Before(deadline) {
			select {
			case <-ctx.Done():
				return
			case <-time.After(2 * time.Second):
			}
			if !capture.NpcapInstalled() {
				continue
			}
			// The driver finishes installing just after its files appear.
			select {
			case <-ctx.Done():
				return
			case <-time.After(10 * time.Second):
			}
			a.setNpcap("done", "Npcap is installed.")
			a.Logf("info", "Npcap is installed")
			if a.Running() {
				a.Restart()
			}
			return
		}
		a.setNpcap("", "") // installer closed without installing: offer the button again
	}()
	return nil
}

// Restart stops and starts with the current settings.
func (a *App) Restart() error {
	a.Stop()
	return a.Start()
}

func (a *App) session() *Session {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.sess
}

// ---- host actions ----

// HostAction runs kick / lock / unlock on the built-in server, or on a
// remote server when an admin key is configured.
func (a *App) HostAction(action string, id uint16) error {
	s := a.session()
	if s == nil {
		return errors.New("not running")
	}
	if s.Server != nil {
		switch action {
		case "kick":
			return s.Server.Kick(id, "Removed by the room owner")
		case "lock":
			s.Server.SetLocked(true)
		case "unlock":
			s.Server.SetLocked(false)
		default:
			return errors.New("unknown action")
		}
		return nil
	}
	if a.Config().AdminKey == "" {
		return errors.New("you are not the room owner")
	}
	s.Engine.Admin(action, id)
	return nil
}

// NewInviteCode generates and saves a fresh host invite code. A running
// server switches to it at once; connected players stay connected.
func (a *App) NewInviteCode() (string, error) {
	k, err := proto.NewJoinKey()
	if err != nil {
		return "", err
	}
	c := a.Config()
	c.Host.Code = k.String()
	if err := a.SetConfig(c); err != nil {
		return "", err
	}
	if s := a.session(); s != nil && s.Server != nil {
		s.Server.SetSecret(k.Secret())
	}
	return c.Host.Code, nil
}

// publicAddr is the address friends should connect to: the configured
// one, else the router's internet address learned by automatic port setup.
func (a *App) publicAddr() (host string, port int) {
	c := a.Config()
	r := a.Reach()
	port = c.Host.Port
	if r.State == "ok" && r.ExtPort != 0 {
		port = r.ExtPort
	}
	if c.Host.PublicAddr != "" {
		return c.Host.PublicAddr, port
	}
	if r.NAT == "public" {
		return r.External, port
	}
	return "", port
}

// InviteLink is the full link the host can share (host mode).
func (a *App) InviteLink() string {
	c := a.Config()
	if c.Mode != "host" || c.Host.Code == "" {
		return ""
	}
	secret, _, err := c.Host.Secret()
	if err != nil {
		return ""
	}
	host, port := a.publicAddr()
	if host == "" {
		host = "YOUR-PUBLIC-IP"
	}
	return proto.Invite{Host: host, Port: port, Secret: secret}.Link()
}

// JoinCode is the short code friends type in, or "" and the reason.
func (a *App) JoinCode() (code, why string) {
	c := a.Config()
	if c.Mode != "host" || c.Host.Code == "" {
		return "", "Press Start to create your join code."
	}
	_, k, err := c.Host.Secret()
	if err != nil || k == nil {
		return "", "Your invite code is from an older version. Press \"New join code\" on Overview › Room."
	}
	host, port := a.publicAddr()
	ip := net.ParseIP(host).To4()
	switch {
	case host == "":
		return "", "xChaos doesn't know your internet address yet. Press Detect in Settings › Room, or turn on automatic router setup there."
	case ip == nil:
		return "", "Join codes need an IP address, and your public address is a name (" + host + "). Share the full link instead."
	}
	code, err = proto.JoinCode(ip, port, *k)
	if err != nil {
		return "", err.Error()
	}
	return code, ""
}

// DetectPublicIP asks a public "what is my IP" service. Only called when
// the user clicks Detect.
func DetectPublicIP() (string, error) {
	cl := &http.Client{Timeout: 6 * time.Second}
	resp, err := cl.Get("https://api.ipify.org")
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 64))
	ip := net.ParseIP(strings.TrimSpace(string(b)))
	if ip == nil || ip.To4() == nil {
		return "", errors.New("unexpected answer from api.ipify.org")
	}
	return ip.String(), nil
}

// ---- real starter ----

func realStart(a *App, cfg Config) (*Session, error) {
	if cfg.Gamertag == "" {
		return nil, errors.New("set your gamertag in Settings first")
	}
	var inv proto.Invite
	var srv *server.Server
	if cfg.Mode == "host" {
		if cfg.Host.Code == "" {
			code, err := a.NewInviteCode()
			if err != nil {
				return nil, err
			}
			cfg.Host.Code = code
		}
		secret, _, err := cfg.Host.Secret()
		if err != nil {
			return nil, err
		}
		srv, err = server.New(server.Config{Listen: ":" + strconv.Itoa(cfg.Host.Port), Secret: secret,
			MaxPlayers: cfg.Host.MaxPlayers, AdminKey: cfg.AdminKey,
			Logf: func(sev, msg string) { a.Logf(sev, "[host] "+msg) }})
		if err != nil {
			return nil, err
		}
		srv.Run()
		inv = proto.Invite{Host: "127.0.0.1", Port: cfg.Host.Port, Secret: secret}
	} else {
		if cfg.Invite == "" {
			return nil, errors.New("enter the room owner's join code on Overview › Room first (or choose Create a room there)")
		}
		var err error
		inv, err = proto.ParseInvite(cfg.Invite)
		if err != nil {
			return nil, fmt.Errorf("join code: %v", err)
		}
	}

	// Capture adapter.
	opts := client.Options{Name: cfg.Gamertag, Invite: inv, ListenPort: cfg.ClientPort, AdminKey: cfg.AdminKey,
		AutoDetect: cfg.AutoDetect, RelayOnly: cfg.RelayOnly, Policy: cfg.Policy(),
		Logf: func(sev, msg string) { a.logger.Printf("[%s] %s", sev, msg) }, SeedLocal: capture.NeighborMACs}
	for _, s := range cfg.XboxMACs {
		if m, err := frame.ParseMAC(s); err == nil {
			opts.XboxMACs = append(opts.XboxMACs, m)
		}
	}
	opts.Capture = proto.CaptureState{Lib: capture.LibVersion()}
	list, err := capture.List()
	if err != nil {
		opts.Capture.State, opts.Capture.Err = "error", captureHelp(err)
	} else {
		var dev capture.Iface
		found := false
		if cfg.Interface != "" {
			for _, i := range list {
				if i.ID == cfg.Interface {
					dev, found = i, true
				}
			}
			if !found {
				opts.Capture.State, opts.Capture.Err = "error", "The selected network adapter is not present. Pick one in Settings."
			}
		} else {
			dev, found = capture.Pick(list)
			if !found {
				opts.Capture.State, opts.Capture.Err = "error", "No usable network adapter found."
			}
		}
		if found {
			opts.DeviceInfo = dev
			pc, _ := frame.ParseMAC(dev.MAC)
			d, err := capture.Open(dev.ID, pc)
			if err != nil {
				opts.Capture.State, opts.Capture.Err = "error", captureHelp(err)
			} else {
				opts.Device = d
				opts.Capture.State = "ok"
			}
		}
	}
	eng, err := client.New(opts)
	if err == nil {
		err = eng.Start()
	}
	if err != nil {
		if opts.Device != nil {
			opts.Device.Close()
		}
		if srv != nil {
			srv.Close()
		}
		return nil, err
	}
	if opts.Capture.State == "ok" {
		eng.Log("info", fmt.Sprintf("Capturing on %s (%s, %s)", opts.DeviceInfo.Desc, opts.DeviceInfo.ID, opts.Capture.Lib))
	} else {
		eng.Log("error", "Packet capture is not running: "+opts.Capture.Err)
	}
	sess := &Session{Engine: eng, Server: srv}
	if srv != nil {
		eng.Log("info", fmt.Sprintf("Room open on UDP port %d.", cfg.Host.Port))
		sess.Cleanup = a.startPortMap(cfg.Host.Port, cfg.Host.AutoPortMap)
	}
	return sess, nil
}

func captureHelp(err error) string {
	switch {
	case errors.Is(err, capture.ErrPermission):
		return capture.PermissionHelp()
	case errors.Is(err, capture.ErrNoDriver):
		return "Npcap is not installed. Click Install Npcap on the Overview tab, or install it yourself from https://npcap.com with the default options."
	case errors.Is(err, capture.ErrUnsupported):
		return err.Error()
	}
	return err.Error()
}

// Paths returns the config and log file paths.
func Paths() (cfgPath, logPath string, err error) {
	dir, err := ConfigDir()
	if err != nil {
		return "", "", err
	}
	return filepath.Join(dir, "config.json"), filepath.Join(dir, "xchaos.log"), nil
}

// OSName is a friendly OS label.
func OSName() string { return runtime.GOOS + "/" + runtime.GOARCH }

// SetTrace turns the packet trace on or off.
func (a *App) SetTrace(on bool) {
	if s := a.session(); s != nil {
		s.Engine.SetTrace(on)
	}
}

// ForgetXbox stops using a console (and removes it from pinned MACs).
func (a *App) ForgetXbox(m frame.MAC) {
	c := a.Config()
	var keep []string
	for _, s := range c.XboxMACs {
		if pm, err := frame.ParseMAC(s); err != nil || pm != m {
			keep = append(keep, s)
		}
	}
	if len(keep) != len(c.XboxMACs) {
		c.XboxMACs = keep
		a.SetConfig(c)
	}
	if s := a.session(); s != nil {
		s.Engine.ForgetXbox(m)
	}
}

// ResetConfig puts settings back to defaults. With keepIdentity, the
// gamertag, mode and everything that makes up invite links (so links
// already sent to friends keep working) are kept.
func (a *App) ResetConfig(keepIdentity bool) error {
	cur := a.Config()
	d := DefaultConfig()
	if keepIdentity {
		d.Gamertag = cur.Gamertag
		d.Mode = cur.Mode
		d.Invite = cur.Invite
		d.AdminKey = cur.AdminKey
		d.Host.Port = cur.Host.Port
		d.Host.PublicAddr = cur.Host.PublicAddr
		d.Host.Code = cur.Host.Code
	}
	return a.SetConfig(d)
}
