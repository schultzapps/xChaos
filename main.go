// xChaos: System Link tunnelling for a few friends.
//
//	xchaos                 open the app (console in your browser)
//	xchaos demo            explore the console with simulated players
//	xchaos demo --join     the same, joining Ghost's room instead of creating one
//	xchaos server [flags]  run a standalone session server (e.g. on a VPS)
//	xchaos version
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"xchaos/internal/app"
	"xchaos/internal/demo"
	"xchaos/internal/proto"
	"xchaos/internal/realtime"
	"xchaos/internal/server"
	"xchaos/internal/tray"
	"xchaos/internal/web"
	"xchaos/internal/winsetup"
)

func main() {
	args := os.Args[1:]
	// macOS passes -psn_... when launched from Finder on old systems.
	if len(args) > 0 && strings.HasPrefix(args[0], "-psn") {
		args = args[1:]
	}
	if len(args) > 0 {
		switch args[0] {
		case "server":
			runServer(args[1:])
			return
		case "demo":
			runApp(args[1:], true)
			return
		case "uninstall": // run by Windows' Settings > Apps
			cfgPath, _, err := app.Paths()
			if err != nil {
				fatal("%v", err)
			}
			if err := winsetup.Uninstall(filepath.Join(filepath.Dir(cfgPath), "session.json"), true); err != nil {
				fatal("%v", err)
			}
			return
		case "version", "--version", "-v":
			fmt.Printf("xChaos %s (%s/%s)\n", proto.AppVersion, runtime.GOOS, runtime.GOARCH)
			return
		case "help", "--help", "-h":
			fmt.Println(usage)
			return
		}
	}
	runApp(args, false)
}

const usage = `xChaos ` + proto.AppVersion + ` — Xbox System Link over the internet

  xchaos                 open the app (console opens in your browser)
  xchaos demo            explore the console with simulated players
  xchaos demo --join     the same, joining Ghost's room instead of creating one
  xchaos server [flags]  run a standalone session server (e.g. on a VPS)
  xchaos version

  xchaos uninstall       Windows: remove the installed copy (settings are kept)

App flags:   --no-browser   --no-tray   --ui-port N   --portable (Windows: don't install)
Server flags: run "xchaos server -h"`

type sessionFile struct {
	Port  int    `json:"port"`
	Token string `json:"token"`
	PID   int    `json:"pid"`
}

func runApp(args []string, demoMode bool) {
	fs := flag.NewFlagSet("xchaos", flag.ExitOnError)
	noBrowser := fs.Bool("no-browser", false, "don't open the browser")
	noTray := fs.Bool("no-tray", false, "no menu-bar / system-tray icon")
	uiPort := fs.Int("ui-port", 0, "console port (default from settings, 47800)")
	cfgFlag := fs.String("config", "", "settings file to use (default: your user settings folder)")
	portable := fs.Bool("portable", false, "Windows: run from here instead of installing")
	justInstalled := fs.Bool("installed", false, "") // set by the installer for the first run
	demoJoin := fs.Bool("join", false, "demo: join a simulated player's room instead of creating one")
	fs.Parse(args)

	var a *app.App
	var sessPath string
	port := *uiPort
	if demoMode {
		cfg := demo.Config(*demoJoin)
		a = app.New(app.Options{Config: &cfg, Starter: demo.Start, Demo: true})
		if port == 0 {
			port = app.DefaultUIPort + 9
		}
	} else {
		cfgPath, logPath, err := app.Paths()
		if err != nil {
			fatal("cannot find a settings folder: %v", err)
		}
		if *cfgFlag != "" {
			if cfgPath, err = filepath.Abs(*cfgFlag); err != nil {
				fatal("settings file: %v", err)
			}
			logPath = strings.TrimSuffix(cfgPath, filepath.Ext(cfgPath)) + ".log"
		}
		sessPath = filepath.Join(filepath.Dir(cfgPath), "session.json")
		// Windows: the first run of a downloaded copy installs it for this
		// user and starts the installed copy; a newer download updates it.
		if !*portable && *cfgFlag == "" {
			os.MkdirAll(filepath.Dir(logPath), 0o700)
			logf := func(f string, v ...interface{}) {
				if lf, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
					fmt.Fprintf(lf, "%s [info] %s\n", time.Now().Format("2006/01/02 15:04:05"), fmt.Sprintf(f, v...))
					lf.Close()
				}
			}
			var pass []string
			fs.Visit(func(f *flag.Flag) {
				if f.Name != "installed" {
					pass = append(pass, "--"+f.Name+"="+f.Value.String())
				}
			})
			if winsetup.Run(winsetup.Options{Version: proto.AppVersion, SessionFile: sessPath, Args: pass, Logf: logf}) {
				return
			}
		}
		a = app.New(app.Options{ConfigPath: cfgPath, LogFile: logPath, JustInstalled: *justInstalled,
			CanUninstall: winsetup.Installed(), Uninstall: func() error { return winsetup.Uninstall("", false) }})
		if port == 0 {
			port = a.Config().UIPort
		}
		// Single instance: if xChaos is already running, just show it.
		if focusExisting(sessPath, *noBrowser) {
			return
		}
	}

	ws, err := web.Listen(a, port)
	if err != nil {
		ws, err = web.Listen(a, 0) // port busy: take any free one
		if err != nil {
			fatal("cannot open the console: %v", err)
		}
	}
	if sessPath != "" {
		b, _ := json.Marshal(sessionFile{Port: ws.Port(), Token: ws.Token(), PID: os.Getpid()})
		os.WriteFile(sessPath, b, 0o600)
		defer os.Remove(sessPath)
	}
	ws.ResumeRemote() // Settings › Phone, if it was left on
	go func() {
		if err := ws.Serve(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			a.Logf("error", "console server: "+err.Error())
		}
	}()
	url := ws.URL()
	fmt.Printf("xChaos %s console: %s\n", proto.AppVersion, url)
	a.Logf("info", fmt.Sprintf("xChaos %s started (%s)", proto.AppVersion, app.OSName()))
	if err := realtime.Keep(); err != nil {
		a.Logf("warn", "Could not stop the OS from throttling xChaos in the background (game traffic may stutter): "+err.Error())
	}
	if !*noBrowser {
		openBrowser(url)
	}
	if demoMode || a.Config().AutoStart {
		a.Start()
	}

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	done := make(chan struct{})
	go func() {
		select {
		case <-sig:
		case <-a.Quit():
		}
		close(done)
		a.RequestQuit() // also closes the tray
	}()
	// The menu-bar / tray icon keeps xChaos reachable after the browser
	// closes. It runs on the main goroutine (macOS requires that) until quit.
	if !*noTray {
		tray.Run(tray.Options{App: a, Open: func() { openBrowser(url) }})
	}
	<-done
	a.Stop()
	ws.Close()
}

// focusExisting opens the console of an already-running xChaos.
func focusExisting(path string, noBrowser bool) bool {
	b, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	var s sessionFile
	if json.Unmarshal(b, &s) != nil || s.Port == 0 || s.Token == "" {
		return false
	}
	req, _ := http.NewRequest("GET", fmt.Sprintf("http://127.0.0.1:%d/api/ping", s.Port), nil)
	req.AddCookie(&http.Cookie{Name: "xchaos_session", Value: s.Token})
	resp, err := (&http.Client{Timeout: 2 * time.Second}).Do(req)
	if err != nil {
		return false
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		return false
	}
	url := fmt.Sprintf("http://127.0.0.1:%d/?t=%s", s.Port, s.Token)
	fmt.Println("xChaos is already running:", url)
	if !noBrowser {
		openBrowser(url)
	}
	return true
}

func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("/usr/bin/open", url)
	case "windows":
		cmd = exec.Command(filepath.Join(os.Getenv("SystemRoot"), "System32", "rundll32.exe"), "url.dll,FileProtocolHandler", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	cmd.Start()
}

func runServer(args []string) {
	fs := flag.NewFlagSet("server", flag.ExitOnError)
	port := fs.Int("port", proto.DefaultPort, "UDP port to listen on")
	max := fs.Int("max", 8, "maximum players (up to 16)")
	code := fs.String("code", "", "invite code to use (default: generate one)")
	codeFile := fs.String("code-file", "", "file that stores the invite code across restarts")
	adminKey := fs.String("admin-key", "", "lets a player with this key kick/lock from their console")
	public := fs.String("public", "", "public IP or DNS name, to print a full invite link")
	bind := fs.String("bind", "", "local IP to listen on (default: all)")
	fs.Parse(args)

	var secret []byte
	var err error
	if *code == "" && *codeFile != "" {
		if b, err := os.ReadFile(*codeFile); err == nil {
			*code = strings.TrimSpace(string(b))
		}
	}
	var key *proto.JoinKey
	if *code != "" {
		if secret, key, err = (app.HostConfig{Code: *code}).Secret(); err != nil {
			fatal("invite code: %v", err)
		}
	} else {
		k, err := proto.NewJoinKey()
		if err != nil {
			fatal("%v", err)
		}
		secret, key = k.Secret(), &k
		if *codeFile != "" {
			if err := os.WriteFile(*codeFile, []byte(k.String()+"\n"), 0o600); err != nil {
				fatal("writing code file: %v", err)
			}
		}
	}
	logf := func(sev, msg string) { fmt.Printf("%s [%s] %s\n", time.Now().Format("2006-01-02 15:04:05"), sev, msg) }
	srv, err := server.New(server.Config{Listen: net.JoinHostPort(*bind, strconv.Itoa(*port)), Secret: secret, MaxPlayers: *max,
		AdminKey: *adminKey, Logf: logf,
		// A standalone server has no hosting player, even if one connects from this machine.
		IsHost: func(*net.UDPAddr) bool { return false }})
	if err != nil {
		fatal("%v", err)
	}
	srv.Run()
	host := *public
	if host == "" {
		host = "YOUR-SERVER-IP"
	}
	if ip := net.ParseIP(*public).To4(); ip != nil && key != nil {
		jc, _ := proto.JoinCode(ip, *port, *key)
		fmt.Printf("\nJoin code (text it to your friends):\n  %s\n", jc)
	}
	fmt.Printf("\nFull invite link (share privately):\n  %s\n\n", proto.Invite{Host: host, Port: *port, Secret: secret}.Link())
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	<-sig
	srv.Close()
}

func fatal(f string, a ...interface{}) {
	fmt.Fprintf(os.Stderr, "xchaos: "+f+"\n", a...)
	os.Exit(1)
}
