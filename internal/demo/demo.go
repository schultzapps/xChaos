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

// Config is the in-memory settings the demo app starts with.
func Config() app.Config {
	c := app.DefaultConfig()
	c.Gamertag = "You"
	c.Mode = "host"
	c.Host.PublicAddr = "203.0.113.7"
	k, _ := proto.NewJoinKey()
	c.Host.Code = k.String()
	c.Host.PublicAddr = ""
	return c
}

// Start is an app.Starter that builds the simulated session.
func Start(a *app.App, cfg app.Config) (*app.Session, error) {
	secret, _, err := cfg.Host.Secret()
	if err != nil {
		return nil, err
	}
	var youPort atomic.Int32
	srv, err := server.New(server.Config{Listen: "127.0.0.1:0", Secret: secret, MaxPlayers: cfg.Host.MaxPlayers,
		Logf:   func(sev, msg string) { a.Logf(sev, "[host] "+msg) },
		IsHost: func(u *net.UDPAddr) bool { return u.Port == int(youPort.Load()) }})
	if err != nil {
		return nil, err
	}
	srv.Run()
	inv := proto.Invite{Host: "127.0.0.1", Port: srv.Addr().Port, Secret: secret}

	var mu sync.Mutex
	dist := map[int]float64{srv.Addr().Port: youDist} // server sits with "You"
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
	youPort.Store(int32(you.LocalPort()))
	mu.Lock()
	dist[you.LocalPort()], names[you.LocalPort()] = youDist, "You"
	mu.Unlock()
	you.Log("info", "Demo: hosting a simulated session with 4 other players")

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

	// Pretend the router accepted automatic port setup.
	a.SimulateReach(app.Reach{State: "ok", Method: "UPnP", External: "203.0.113.7", NAT: "public",
		ExtPort: cfg.Host.Port, LocalIP: "192.168.1.20", RouterIP: "192.168.1.1"})

	cleanup := func() {
		a.SimulateReach(app.Reach{})
		close(stop)
		for _, e := range engines {
			e.Stop()
		}
	}
	return &app.Session{Engine: you, Server: srv, Cleanup: cleanup}, nil
}
