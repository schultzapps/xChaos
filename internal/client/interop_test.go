package client

import (
	"os"
	"runtime"
	"testing"
	"time"

	"xchaos/internal/capture"
	"xchaos/internal/frame"
	"xchaos/internal/proto"
	"xchaos/internal/sim"
)

// TestInterop joins a real, separately running xChaos server from its own
// process, so two builds (different OS/CPU) can be checked against each
// other. Run one copy per player, e.g. on a Mac:
//
//	xchaos server --port 34999 --public 127.0.0.1    (prints the invite)
//	XCHAOS_INTEROP_INVITE=... XCHAOS_INTEROP_NAME=MacPlayer XCHAOS_INTEROP_PEER=PCPlayer go test -run Interop ./internal/client
//	XCHAOS_INTEROP_INVITE=... XCHAOS_INTEROP_NAME=PCPlayer XCHAOS_INTEROP_PEER=MacPlayer GOARCH=amd64 go test -run Interop ./internal/client
//
// Each passes once it sees the other player over a direct path and its
// simulated Xbox has received the other Xbox's System Link traffic.
func TestInterop(t *testing.T) {
	link := os.Getenv("XCHAOS_INTEROP_INVITE")
	if link == "" {
		t.Skip("set XCHAOS_INTEROP_INVITE to run")
	}
	me, peer := os.Getenv("XCHAOS_INTEROP_NAME"), os.Getenv("XCHAOS_INTEROP_PEER")
	inv, err := proto.ParseInvite(link)
	if err != nil {
		t.Fatal(err)
	}
	var n byte = 1
	if me > peer {
		n = 2
	}
	x := sim.Xbox{
		MAC:    frame.MAC{0x00, 0x50, 0xf2, 0xee, 0, n},
		SLIP:   frame.SystemLinkIP,
		LanIP:  [4]byte{192, 168, 50, 100 + n},
		Router: frame.MAC{0x10, 0, 0, 0xee, 0, n},
		GwIP:   [4]byte{192, 168, 50, 1},
	}
	lan := sim.New(x)
	e, err := New(Options{
		Name: me, Invite: inv, Device: lan,
		DeviceInfo: capture.Iface{ID: "sim0", Kind: "ethernet", Wired: true, IPs: []string{"192.168.50.10"}},
		Capture:    proto.CaptureState{State: "sim"}, AutoDetect: true, Policy: frame.DefaultPolicy(),
		NoLocalCand: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Start(); err != nil {
		t.Fatal(err)
	}
	defer e.Stop()

	deadline := time.Now().Add(40 * time.Second)
	for time.Now().Before(deadline) {
		s := e.Snapshot(false)
		for _, p := range s.Peers {
			if p.Name == peer && (p.Path == "direct" || p.Path == "lan") && lan.Remotes() >= 1 && lan.RxUnicast.Load() >= 5 && p.Report != nil {
				t.Logf("%s (%s/%s) sees %s (%s): path=%s rtt=%.1fms; Xbox got %d unicast frames from the remote Xbox; remote app %s",
					me, runtime.GOOS, runtime.GOARCH, peer, p.OS, p.Path, p.RTT, lan.RxUnicast.Load(), p.App)
				time.Sleep(8 * time.Second) // stay so the other player can finish too
				return
			}
		}
		time.Sleep(250 * time.Millisecond)
	}
	s := e.Snapshot(false)
	t.Fatalf("%s never fully connected to %s: state=%s peers=%d remotes=%d rxUnicast=%d", me, peer, s.State, len(s.Peers), lan.Remotes(), lan.RxUnicast.Load())
}
