// Package demo runs a simulated session: a host server and four fake
// players with fake Xboxes, realistic latency, and a few planted problems,
// so the console can be explored without consoles or friends.
package demo

import (
	"math/rand"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"xchaos/internal/app"
	"xchaos/internal/capture"
	"xchaos/internal/client"
	"xchaos/internal/frame"
	"xchaos/internal/proto"
	"xchaos/internal/server"
	"xchaos/internal/sim"
)

type bot struct {
	name    string
	dist    float64 // one-way "distance" in ms
	mac     frame.MAC
	slip    [4]byte
	lan     [4]byte
	pcIP    string
	wifi    bool
	adapter string
}

var bots = []bot{
	{name: "Ghost", dist: 14, mac: frame.MAC{0x98, 0x5f, 0xd3, 0x4a, 0x10, 0x02}, slip: [4]byte{192, 168, 1, 101}, lan: [4]byte{192, 168, 1, 101}, pcIP: "192.168.1.12", adapter: "Ethernet (Realtek PCIe GbE)"},
	{name: "Nomad", dist: 28, mac: frame.MAC{0x00, 0x50, 0xf2, 0x8c, 0x33, 0x03}, slip: frame.SystemLinkIP, lan: [4]byte{10, 0, 0, 23}, pcIP: "10.0.0.5", adapter: "USB 10/100/1000 LAN"},
	{name: "Viper", dist: 22, mac: frame.MAC{0x7c, 0xed, 0x8d, 0x51, 0x77, 0x04}, slip: [4]byte{192, 168, 1, 101}, lan: [4]byte{192, 168, 1, 101}, pcIP: "192.168.1.30", adapter: "Ethernet (Intel I219-V)"},
	{name: "Echo", dist: 55, mac: frame.MAC{0x98, 0x5f, 0xd3, 0x0e, 0xc4, 0x05}, slip: [4]byte{192, 168, 0, 40}, lan: [4]byte{192, 168, 0, 40}, pcIP: "192.168.0.18", wifi: true, adapter: "Wi-Fi (Intel AX201)"},
}

const youDist = 8

// hostBot is the bot that hosts when the demo runs in join mode.
const hostBot = "Ghost"

// Config is the in-memory settings the demo app starts with: hosting, or
// with join, joining hostBot's session with the code it "texted" you.
func Config(join bool) app.Config {
	c := app.DefaultConfig()
	c.Gamertag = "You"
	k, _ := proto.NewJoinKey()
	if join {
		c.Mode = "join"
		c.Invite, _ = proto.JoinCode(net.IPv4(198, 51, 100, 14), proto.DefaultPort, k)
		return c
	}
	c.Mode = "host"
	c.Host.Code = k.String()
	return c
}

// Start is an app.Starter that builds the simulated session.
func Start(a *app.App, cfg app.Config) (*app.Session, error) {
	join := cfg.Mode == "join"
	var secret []byte
	var err error
	if join {
		var inv proto.Invite
		if inv, err = proto.ParseInvite(cfg.Invite); err != nil {
			return nil, err
		}
		secret = inv.Secret
	} else if secret, _, err = cfg.Host.Secret(); err != nil {
		return nil, err
	}
	var hostPort atomic.Int32 // whoever runs the server: you, or hostBot
	logf := func(sev, msg string) { a.Logf(sev, "[host] "+msg) }
	if join {
		logf = nil // the host's log is on their PC, not yours
	}
	srv, err := server.New(server.Config{Listen: "127.0.0.1:0", Secret: secret, MaxPlayers: cfg.Host.MaxPlayers,
		Logf:   logf,
		IsHost: func(u *net.UDPAddr) bool { return u.Port == int(hostPort.Load()) }})
	if err != nil {
		return nil, err
	}
	srv.Run()
	inv := proto.Invite{Host: "127.0.0.1", Port: srv.Addr().Port, Secret: secret}

	var mu sync.Mutex
	dist := map[int]float64{srv.Addr().Port: youDist} // server sits with its host
	if join {
		for _, b := range bots {
			if b.name == hostBot {
				dist[srv.Addr().Port] = b.dist
			}
		}
	}
	names := map[int]string{}
	rng := rand.New(rand.NewSource(time.Now().UnixNano()))
	netem := func(me string, myDist float64) func(*net.UDPAddr) (time.Duration, bool) {
		return func(to *net.UDPAddr) (time.Duration, bool) {
			mu.Lock()
			defer mu.Unlock()
			d, ok := dist[to.Port]
			if !ok {
				return 0, false
			}
			other := names[to.Port]
			pair := me + "|" + other
			// Echo and Nomad's NATs can't hole-punch: force the relay.
			if pair == "Echo|Nomad" || pair == "Nomad|Echo" {
				return 0, true
			}
			// Echo's Wi-Fi drops packets on the way to Viper.
			if (pair == "Echo|Viper" || pair == "Viper|Echo") && rng.Float64() < 0.05 {
				return 0, true
			}
			ms := (myDist+d)/2 + rng.Float64()*(myDist+d)/14
			if me == "Echo" || other == "Echo" {
				ms += rng.Float64() * 14 // Wi-Fi jitter
			}
			return time.Duration(ms * float64(time.Millisecond)), false
		}
	}
	seedHome := func(router frame.MAC) func() []frame.MAC {
		return func() []frame.MAC { return []frame.MAC{router} }
	}

	// "You".
	youX := sim.Xbox{MAC: frame.MAC{0x98, 0x5f, 0xd3, 0x77, 0x01, 0x01}, SLIP: [4]byte{192, 168, 1, 50}, LanIP: [4]byte{192, 168, 1, 50},
		Router: frame.MAC{0x3c, 0x37, 0x86, 0x10, 0x00, 0x01}, GwIP: [4]byte{192, 168, 1, 1}}
	youLAN := sim.New(youX)
	okCap := proto.CaptureState{State: "ok", Lib: "Simulated LAN (demo)"}
	you, err := client.New(client.Options{
		Name: cfg.Gamertag, Invite: inv, Device: youLAN, Capture: okCap, AutoDetect: true, Policy: cfg.Policy(),
		DeviceInfo: capture.Iface{ID: "demo0", Name: "Ethernet", Desc: "Ethernet (simulated)", MAC: "a4:83:e7:2b:00:01",
			IPs: []string{"192.168.1.20"}, Kind: "ethernet", Wired: true, Up: true, Gateway: true},
		NoLocalCand: true, Netem: netem("You", youDist), SeedLocal: seedHome(youX.Router),
	})
	if err != nil {
		srv.Close()
		return nil, err
	}
	if err := you.Start(); err != nil {
		srv.Close()
		return nil, err
	}
	if !join {
		hostPort.Store(int32(you.LocalPort()))
	}
	mu.Lock()
	dist[you.LocalPort()], names[you.LocalPort()] = youDist, "You"
	mu.Unlock()
	if join {
		you.Log("info", "Demo: joined "+hostBot+"'s simulated room with 3 other players")
	} else {
		you.Log("info", "Demo: created a simulated room with 4 other players")
	}

	var engines []*client.Engine
	var echo *client.Engine
	for i, b := range bots {
		b := b
		x := sim.Xbox{MAC: b.mac, SLIP: b.slip, LanIP: b.lan, Router: frame.MAC{0x10, 0x7b, 0x44, 0x00, 0x00, byte(i + 2)}, GwIP: [4]byte{b.lan[0], b.lan[1], b.lan[2], 1}}
		kind := "ethernet"
		if b.wifi {
			kind = "wifi"
		}
		di := capture.Iface{ID: "eth0", Desc: b.adapter, MAC: "02:00:00:00:00:0" + string(rune('2'+i)), IPs: []string{b.pcIP}, Kind: kind, Wired: !b.wifi, Up: true}
		e, err := client.New(client.Options{
			Name: b.name, Invite: inv, Device: sim.New(x), Capture: okCap, DeviceInfo: di, AutoDetect: true,
			Policy: frame.DefaultPolicy(), NoLocalCand: true, Netem: netem(b.name, b.dist), SeedLocal: seedHome(x.Router),
		})
		if err != nil {
			continue
		}
		if err := e.Start(); err != nil {
			continue
		}
		if join && b.name == hostBot {
			hostPort.Store(int32(e.LocalPort()))
		}
		mu.Lock()
		dist[e.LocalPort()], names[e.LocalPort()] = b.dist, b.name
		mu.Unlock()
		engines = append(engines, e)
		if b.name == "Echo" {
			echo = e
		}
		time.Sleep(150 * time.Millisecond)
	}

	// Echo's PC is "compromised": every 20 s it sends frames at your
	// router, and frames pretending to BE your router. Your ingress filter
	// blocks them; watch My Network › Security filter and the Log.
	stop := make(chan struct{})
	go func() {
		t := time.NewTicker(20 * time.Second)
		defer t.Stop()
		first := time.After(12 * time.Second)
		for {
			select {
			case <-stop:
				return
			case <-first:
			case <-t.C:
			}
			if echo == nil {
				continue
			}
			var youID uint16
			for _, p := range echo.Snapshot(false).Peers {
				if p.Name == cfg.Gamertag {
					youID = p.ID
				}
			}
			if youID == 0 {
				continue
			}
			echoMAC := bots[3].mac
			echo.InjectTestFrame(youID, frame.BuildUDP(youX.Router, echoMAC, [4]byte{192, 168, 0, 40}, [4]byte{192, 168, 1, 1}, 3074, 80, make([]byte, 64)))
			echo.InjectTestFrame(youID, frame.BuildUDP(frame.Broadcast, youX.Router, [4]byte{192, 168, 1, 1}, [4]byte{255, 255, 255, 255}, 3074, 3074, make([]byte, 64)))
			echo.InjectTestFrame(youID, frame.BuildARP(frame.Broadcast, echoMAC, 2, [4]byte{192, 168, 1, 1}, [4]byte{192, 168, 1, 50}))
		}
	}()

	// Pretend the router accepted automatic port setup (only hosts ask).
	if !join {
		a.SimulateReach(app.Reach{State: "ok", Method: "UPnP", External: "203.0.113.7", NAT: "public",
			ExtPort: cfg.Host.Port, LocalIP: "192.168.1.20", RouterIP: "192.168.1.1"})
	}

	cleanup := func() {
		a.SimulateReach(app.Reach{})
		close(stop)
		for _, e := range engines {
			e.Stop()
		}
		if join {
			srv.Close() // the app only closes the server of a session you host
		}
	}
	if join {
		// The server is hostBot's: the app must not see it, or the console
		// would treat you as the host.
		return &app.Session{Engine: you, Cleanup: cleanup}, nil
	}
	return &app.Session{Engine: you, Server: srv, Cleanup: cleanup}, nil
}
