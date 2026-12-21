package app

import (
	"context"
	"fmt"
	"net"
	"time"

	"xchaos/internal/capture"
	"xchaos/internal/portmap"
)

// Reach is what the host knows about whether friends can reach it.
type Reach struct {
	State     string `json:"state"` // off, trying, ok, failed ("" when not hosting)
	Method    string `json:"method,omitempty"`
	External  string `json:"external,omitempty"` // the router's internet-side IP
	NAT       string `json:"nat,omitempty"`      // public, cgnat, double-nat
	ExtPort   int    `json:"ext_port,omitempty"`
	Err       string `json:"err,omitempty"`
	LocalIP   string `json:"local_ip,omitempty"`  // this PC
	RouterIP  string `json:"router_ip,omitempty"` // the default gateway
	Permanent bool   `json:"permanent,omitempty"` // router only does permanent forwards
	Outside   string `json:"outside,omitempty"`   // a friend who joined over the internet
}

// Reach returns the current reachability state.
func (a *App) Reach() Reach {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.reach
}

func (a *App) setReach(r Reach) {
	a.mu.Lock()
	a.reach = r
	a.mu.Unlock()
}

// homeNetwork finds this PC's address and router on the internet-facing
// adapter (which may differ from the Xbox capture adapter).
func homeNetwork() (local, router string) {
	list, _ := capture.List()
	for _, i := range list {
		if i.Gateway && len(i.IPs) > 0 {
			return i.IPs[0], i.GatewayIP
		}
	}
	return "", ""
}

// startPortMap asks the router to forward port while hosting (when auto is
// on) and returns a function that removes the forward again.
func (a *App) startPortMap(port int, auto bool) func() {
	local, router := homeNetwork()
	if !auto {
		a.setReach(Reach{State: "off", LocalIP: local, RouterIP: router})
		return func() { a.setReach(Reach{}) }
	}
	a.setReach(Reach{State: "trying", LocalIP: local, RouterIP: router})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		m, err := portmap.Open(ctx, router, local, port)
		if ctx.Err() != nil {
			if m != nil {
				m.Close()
			}
			return
		}
		if err != nil {
			a.setReach(Reach{State: "failed", Err: err.Error(), LocalIP: local, RouterIP: router})
			a.Logf("warn", "Automatic router setup didn't work: "+err.Error()+". Overview › Room has a step-by-step guide to do it by hand.")
			return
		}
		r := Reach{State: "ok", Method: m.Method, External: m.External, NAT: portmap.Classify(m.External),
			ExtPort: m.ExtPort, LocalIP: local, RouterIP: router, Permanent: m.Lease == 0}
		a.setReach(r)
		a.Logf("info", fmt.Sprintf("Router opened UDP port %d for xChaos automatically (%s).", m.ExtPort, m.Method))
		switch r.NAT {
		case "cgnat":
			a.Logf("warn", "Your internet provider shares one internet address between customers (CGNAT), so friends probably can't reach a room you create.")
		case "double-nat":
			a.Logf("warn", "Your router is behind another router, so friends probably can't reach you until the other router forwards the port too.")
		}
		t := time.NewTicker(portmap.Lease / 2)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				if err := m.Close(); err == nil {
					a.Logf("info", "Removed the xChaos port forward from the router.")
				}
				return
			case <-t.C:
				if err := m.Renew(ctx); err != nil {
					a.Logf("warn", "Couldn't renew the router's port forward: "+err.Error())
				}
			}
		}
	}()
	return func() {
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
		}
		a.setReach(Reach{})
	}
}

// RetryPortMap re-runs automatic router setup for the running host.
func (a *App) RetryPortMap() error {
	s := a.session()
	if s == nil || s.Server == nil {
		return fmt.Errorf("start your room first")
	}
	c := a.Config()
	if s.Cleanup != nil {
		s.Cleanup()
	}
	a.mu.Lock()
	s.Cleanup = a.startPortMap(c.Host.Port, true)
	a.mu.Unlock()
	return nil
}

// isInternetAddr reports whether host:port is a public internet address.
func isInternetAddr(hp string) bool {
	h, _, err := net.SplitHostPort(hp)
	if err != nil {
		h = hp
	}
	ip := net.ParseIP(h)
	return ip != nil && !ip.IsLoopback() && !ip.IsPrivate() && !ip.IsLinkLocalUnicast() && !ip.IsUnspecified() &&
		portmap.Classify(ip.String()) == "public"
}

// SimulateReach sets the reachability state directly (demo mode only).
func (a *App) SimulateReach(r Reach) {
	if a.demo {
		a.setReach(r)
	}
}
