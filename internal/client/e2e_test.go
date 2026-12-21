package client

import (
	"net"
	"sync"
	"testing"
	"time"

	"xchaos/internal/capture"
	"xchaos/internal/frame"
	"xchaos/internal/proto"
	"xchaos/internal/server"
	"xchaos/internal/sim"
)

type player struct {
	e   *Engine
	lan *sim.LAN
	x   sim.Xbox
}

func startServer(t *testing.T, secret []byte) *server.Server {
	t.Helper()
	srv, err := server.New(server.Config{Listen: "127.0.0.1:0", Secret: secret, MaxPlayers: 8,
		IsHost: func(*net.UDPAddr) bool { return false }})
	if err != nil {
		t.Fatal(err)
	}
	srv.Run()
	t.Cleanup(srv.Close)
	return srv
}

func startPlayer(t *testing.T, srv *server.Server, secret []byte, name string, n byte, netem func(*net.UDPAddr) (time.Duration, bool)) *player {
	t.Helper()
	return startHouse(t, srv, secret, name, n, 1, netem)
}

// simXbox is console k of player n. Console 0 keeps the addresses the
// single-console tests expect.
func simXbox(n, k byte) sim.Xbox {
	ip := 100 + n
	if k > 0 {
		ip = 150 + 10*n + k
	}
	return sim.Xbox{
		MAC:    frame.MAC{0x00, 0x50, 0xf2, 0, k, n},
		SLIP:   frame.SystemLinkIP,
		LanIP:  [4]byte{192, 168, 1, ip},
		Router: frame.MAC{0x10, 0, 0, 0, 0, n},
		GwIP:   [4]byte{192, 168, 1, 1},
	}
}

// startHouse starts a player whose home network has the given number of
// Xboxes, all behind one xChaos client.
func startHouse(t *testing.T, srv *server.Server, secret []byte, name string, n, consoles byte, netem func(*net.UDPAddr) (time.Duration, bool)) *player {
	t.Helper()
	var xs []sim.Xbox
	for k := byte(0); k < consoles; k++ {
		xs = append(xs, simXbox(n, k))
	}
	x := xs[0]
	lan := sim.New(xs...)
	e, err := New(Options{
		Name:        name,
		Invite:      proto.Invite{Host: "127.0.0.1", Port: srv.Addr().Port, Secret: secret},
		Device:      lan,
		DeviceInfo:  capture.Iface{ID: "sim0", MAC: "02:00:00:00:00:0" + string('0'+n), Kind: "ethernet", Wired: true, IPs: []string{"192.168.1.10"}},
		Capture:     proto.CaptureState{State: "sim"},
		AutoDetect:  true,
		Policy:      frame.DefaultPolicy(),
		NoLocalCand: true,
		Netem:       netem,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.Stop)
	return &player{e: e, lan: lan, x: x}
}

func waitFor(t *testing.T, what string, d time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for: %s", what)
}

func TestEndToEnd(t *testing.T) {
	secret, _ := proto.NewSecret()
	srv := startServer(t, secret)

	// Block direct traffic between player 2 and player 3 to force a relay.
	var mu sync.Mutex
	ports := map[int]string{}
	block := func(me string) func(*net.UDPAddr) (time.Duration, bool) {
		return func(a *net.UDPAddr) (time.Duration, bool) {
			mu.Lock()
			defer mu.Unlock()
			other := ports[a.Port]
			if (me == "Bob" && other == "Cara") || (me == "Cara" && other == "Bob") {
				return 0, true
			}
			return 0, false
		}
	}
	a := startPlayer(t, srv, secret, "Ana", 1, block("Ana"))
	b := startPlayer(t, srv, secret, "Bob", 2, block("Bob"))
	c := startPlayer(t, srv, secret, "Cara", 3, block("Cara"))
	mu.Lock()
	ports[a.e.LocalPort()], ports[b.e.LocalPort()], ports[c.e.LocalPort()] = "Ana", "Bob", "Cara"
	mu.Unlock()

	all := []*player{a, b, c}
	waitFor(t, "everyone connected with 2 peers", 10*time.Second, func() bool {
		for _, p := range all {
			s := p.e.Snapshot(false)
			if s.State != StateConnected || len(s.Peers) != 2 {
				return false
			}
		}
		return true
	})
	waitFor(t, "every simulated Xbox sees the other two", 15*time.Second, func() bool {
		for _, p := range all {
			if p.lan.Remotes() != 2 || p.lan.RxUnicast.Load() < 5 {
				return false
			}
		}
		return true
	})
	// Paths: Ana<->Bob and Ana<->Cara direct; Bob<->Cara relayed.
	waitFor(t, "path selection", 8*time.Second, func() bool {
		sb := b.e.Snapshot(false)
		ok := true
		for _, p := range sb.Peers {
			if p.Name == "Ana" && p.Path != "direct" {
				ok = false
			}
			if p.Name == "Cara" && p.Path != "relay" {
				ok = false
			}
		}
		return ok
	})
	// The console's LAN IP was learned from its ARP and reported.
	sa := a.e.Snapshot(false)
	if len(sa.Xboxes) != 1 || len(sa.Xboxes[0].IPs) == 0 || sa.Xboxes[0].IPs[0] != "192.168.1.101" || sa.Xboxes[0].SLIP != "0.0.0.1" {
		t.Fatalf("xbox ip detection: %+v", sa.Xboxes)
	}
	// Xbox Live / ARP / SSDP traffic stayed home.
	for _, p := range all {
		if p.lan.RxOther.Load() != 0 {
			t.Fatalf("non-System-Link traffic was injected onto a LAN: %d frames", p.lan.RxOther.Load())
		}
	}

	// A malicious Ana tries to reach Bob's router and impersonate it.
	var bobID uint16
	for _, p := range sa.Peers {
		if p.Name == "Bob" {
			bobID = p.ID
		}
	}
	bobRouter := b.x.Router
	toRouter := frame.BuildUDP(bobRouter, a.x.MAC, frame.SystemLinkIP, frame.SystemLinkIP, 3074, 3074, make([]byte, 60))
	asRouter := frame.BuildUDP(frame.Broadcast, bobRouter, [4]byte{192, 168, 1, 1}, [4]byte{255, 255, 255, 255}, 3074, 3074, make([]byte, 60))
	arpSpoof := frame.BuildARP(frame.Broadcast, a.x.MAC, 2, [4]byte{192, 168, 1, 1}, [4]byte{192, 168, 1, 102})
	before := b.lan.RxOther.Load()
	for i := 0; i < 5; i++ {
		a.e.InjectTestFrame(bobID, toRouter)
		a.e.InjectTestFrame(bobID, asRouter)
		a.e.InjectTestFrame(bobID, arpSpoof)
	}
	waitFor(t, "attacks counted as blocked", 5*time.Second, func() bool {
		d := b.e.Snapshot(false).Drops
		return d.IngressPolicy >= 10 && d.IngressSpoof >= 5
	})
	if b.lan.RxOther.Load() != before {
		t.Fatal("a malicious frame reached Bob's LAN")
	}

	// Wrong invite code is rejected with a clear state.
	bad, _ := proto.NewSecret()
	eve := startPlayer(t, srv, bad, "Eve", 9, nil)
	waitFor(t, "wrong code rejected", 8*time.Second, func() bool {
		return eve.e.Snapshot(false).State == StateRejected
	})

	// Kick.
	var caraID uint16
	for _, p := range sa.Peers {
		if p.Name == "Cara" {
			caraID = p.ID
		}
	}
	if err := srv.Kick(caraID, "test"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "kicked", 5*time.Second, func() bool { return c.e.Snapshot(false).State == StateKicked })
	waitFor(t, "others see Cara leave", 8*time.Second, func() bool { return len(a.e.Snapshot(false).Peers) == 1 })

	// Lock: new joins refused.
	srv.SetLocked(true)
	dan := startPlayer(t, srv, secret, "Dan", 4, nil)
	waitFor(t, "locked room refuses", 8*time.Second, func() bool {
		s := dan.e.Snapshot(false)
		return s.State == StateRejected && s.Message == "The room owner has locked this room"
	})
}

// One house with several Xboxes and one xChaos client: every console must
// see every other console in the session, the house's consoles keep talking
// to each other over their own LAN, and none of that local traffic leaks to
// other players.
func TestSeveralXboxesBehindOneClient(t *testing.T) {
	secret, _ := proto.NewSecret()
	srv := startServer(t, secret)
	const n = 6 // more than the old limit of 4
	a := startHouse(t, srv, secret, "Ana", 1, n, nil)
	b := startPlayer(t, srv, secret, "Bob", 2, nil)
	c := startPlayer(t, srv, secret, "Cara", 3, nil)

	waitFor(t, "Ana's client detects all her Xboxes", 10*time.Second, func() bool {
		return len(a.e.Snapshot(false).Xboxes) == n
	})
	waitFor(t, "the server binds all of Ana's Xboxes to her", 10*time.Second, func() bool {
		for _, p := range b.e.Snapshot(false).Peers {
			if p.Name == "Ana" {
				return len(p.MACs) == n
			}
		}
		return false
	})
	total := n + 2
	waitFor(t, "every console sees every other console", 20*time.Second, func() bool {
		for k := 0; k < n; k++ {
			if a.lan.RemotesOf(k) != total-1 {
				return false
			}
		}
		return b.lan.Remotes() == total-1 && c.lan.Remotes() == total-1
	})
	// Bob's console reaches each of Ana's consoles individually (unicast).
	for k := byte(0); k < n; k++ {
		if !a.lan.Sees(int(k), b.x.MAC) || !b.lan.Sees(0, simXbox(1, k).MAC) {
			t.Fatalf("Bob and Ana's Xbox %d don't see each other", k)
		}
	}
	before := a.lan.RxUnicast.Load()
	time.Sleep(1500 * time.Millisecond)
	if got := a.lan.RxUnicast.Load() - before; got < uint64(n)*2*5 {
		t.Fatalf("too little game traffic reached Ana's consoles from Bob and Cara: %d frames", got)
	}
	// Traffic between Ana's own consoles (and their Xbox Live, ARP, SSDP)
	// stayed in her house, and nothing else was injected anywhere.
	for _, p := range []*player{a, b, c} {
		if p.lan.RxOther.Load() != 0 {
			t.Fatalf("%s: %d frames reached the LAN that no console there should get", p.e.Snapshot(false).Name, p.lan.RxOther.Load())
		}
		// A console that was just detected must not trip the spoof filter
		// on the other end before the server has bound it to its owner.
		if d := p.e.Snapshot(false).Drops; d.IngressSpoof != 0 {
			t.Fatalf("%s blocked %d frames as spoofed in a clean session", p.e.Snapshot(false).Name, d.IngressSpoof)
		}
	}
}
