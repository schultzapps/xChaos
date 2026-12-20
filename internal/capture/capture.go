// Package capture reads and injects raw Ethernet frames on a network
// adapter: BPF on macOS, Npcap on Windows. No third-party code is used.
package capture

import (
	"errors"
	"net"
	"sort"
	"strings"
)

// Device is an open capture adapter.
type Device interface {
	// ReadFrame returns the next frame. It returns (nil, nil) on a read
	// timeout so callers can check for shutdown, and ErrClosed after Close.
	ReadFrame() ([]byte, error)
	// WriteFrame injects a complete Ethernet frame (source MAC preserved).
	WriteFrame([]byte) error
	Close() error
}

// Errors.
var (
	ErrClosed      = errors.New("capture closed")
	ErrPermission  = errors.New("permission denied opening the packet-capture device")
	ErrNoDriver    = errors.New("Npcap is not installed")
	ErrUnsupported = errors.New("packet capture is not supported on this OS (server mode only)")
)

// Iface describes a network adapter.
type Iface struct {
	ID        string   `json:"id"`   // what Open takes (en7, \Device\NPF_{...})
	Name      string   `json:"name"` // friendly name
	Desc      string   `json:"desc"`
	MAC       string   `json:"mac"`
	IPs       []string `json:"ips"`
	Kind      string   `json:"kind"` // ethernet, wifi, virtual, loopback, other
	Up        bool     `json:"up"`
	Gateway   bool     `json:"gateway"`              // carries the default route
	GatewayIP string   `json:"gateway_ip,omitempty"` // the router, when Gateway
	Wired     bool     `json:"wired"`
	Selected  bool     `json:"selected,omitempty"`
}

// Usable reports an adapter worth offering for capture.
func (i Iface) Usable() bool {
	return i.Up && i.Kind != "loopback" && i.MAC != "" && len(i.IPs) > 0
}

// Pick chooses the best adapter: wired, up, with an IPv4 address,
// preferring the one with the default route.
func Pick(list []Iface) (Iface, bool) {
	score := func(i Iface) int {
		if !i.Usable() {
			return -1
		}
		s := 0
		if i.Kind == "ethernet" {
			s += 100
		} else if i.Kind == "wifi" {
			s += 10
		} else if i.Kind == "virtual" {
			s -= 50
		}
		if i.Gateway {
			s += 20
		}
		return s
	}
	best, bs := Iface{}, -1
	for _, i := range list {
		if sc := score(i); sc > bs {
			best, bs = i, sc
		}
	}
	return best, bs >= 0
}

// virtualHints marks adapters that are not real NICs.
var virtualHints = []string{"virtual", "hyper-v", "vmware", "virtualbox", "vbox", "tap-", "tap ", "tun",
	"wan miniport", "bluetooth", "zerotier", "tailscale", "wireguard", "loopback", "npcap", "vpn",
	"teredo", "isatap", "pseudo", "docker", "vethernet", "openvpn", "hamachi", "radmin"}

var wifiHints = []string{"wi-fi", "wifi", "wireless", "802.11", "wlan", "airport"}

func hasHint(s string, hints []string) bool {
	s = strings.ToLower(s)
	for _, h := range hints {
		if strings.Contains(s, h) {
			return true
		}
	}
	return false
}

// baseList builds adapter info from the standard library.
func baseList() []Iface {
	ifs, _ := net.Interfaces()
	var out []Iface
	for _, ni := range ifs {
		i := Iface{ID: ni.Name, Name: ni.Name, MAC: ni.HardwareAddr.String(), Up: ni.Flags&net.FlagUp != 0}
		if ni.Flags&net.FlagLoopback != 0 {
			i.Kind = "loopback"
		}
		addrs, _ := ni.Addrs()
		for _, a := range addrs {
			if ipn, ok := a.(*net.IPNet); ok {
				if v4 := ipn.IP.To4(); v4 != nil {
					i.IPs = append(i.IPs, v4.String())
				}
			}
		}
		out = append(out, i)
	}
	return out
}

func sortIfaces(l []Iface) {
	sort.SliceStable(l, func(a, b int) bool {
		ua, ub := l[a].Usable(), l[b].Usable()
		if ua != ub {
			return ua
		}
		return l[a].Name < l[b].Name
	})
}
