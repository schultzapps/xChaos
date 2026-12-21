package proto

import (
	"strings"
	"time"
	"unicode"
)

// AppVersion is the xChaos release version.
const AppVersion = "0.1.5"

// Hello is sent by a client to join (sealed with the invite key).
type Hello struct {
	App       string   `json:"app"`
	Proto     int      `json:"proto"`
	Name      string   `json:"name"`
	Pub       []byte   `json:"pub"`
	TS        int64    `json:"ts"` // unix ms, limits HELLO replay
	Locals    []string `json:"locals,omitempty"`
	OS        string   `json:"os"`
	RelayOnly bool     `json:"relay_only,omitempty"`
}

// Welcome answers a Hello (sealed with the invite key).
type Welcome struct {
	Error     string `json:"error,omitempty"`
	ID        uint16 `json:"id"`
	Pub       []byte `json:"pub"`
	ClientPub []byte `json:"cpub"` // binds this welcome to that hello
	Session   string `json:"session"`
	Salt      []byte `json:"salt"` // session salt for peer keys
	YourAddr  string `json:"your_addr"`
	Host      bool   `json:"host,omitempty"`
	Server    string `json:"server"`
}

// RosterIDs lists current members; members not listed have left.
type RosterIDs struct {
	Session string   `json:"session"`
	Locked  bool     `json:"locked"`
	Max     int      `json:"max"`
	IDs     []uint16 `json:"ids"`
}

// Player describes one member, as the server sees it.
type Player struct {
	ID        uint16   `json:"id"`
	Name      string   `json:"name"`
	Pub       []byte   `json:"pub"`
	Addr      string   `json:"addr,omitempty"`   // public endpoint (omitted for relay-only)
	Locals    []string `json:"locals,omitempty"` // LAN endpoints, for players in the same house
	MACs      []string `json:"macs,omitempty"`   // Xbox MACs bound to this player
	Conflicts []string `json:"conflicts,omitempty"`
	Host      bool     `json:"host,omitempty"`
	RelayOnly bool     `json:"relay_only,omitempty"`
	OS        string   `json:"os"`
	App       string   `json:"app"`
	Joined    int64    `json:"joined"`
}

// Report is a client's diagnostic snapshot, fanned out to every member so
// everyone can see the whole mesh.
type Report struct {
	App       string       `json:"app"`
	OS        string       `json:"os"`
	State     string       `json:"state"`
	Iface     IfaceReport  `json:"iface"`
	Capture   CaptureState `json:"capture"`
	Xboxes    []XboxReport `json:"xboxes"`
	Links     []LinkReport `json:"links"`
	SrvRTT    float64      `json:"srv_rtt"`
	RelayOnly bool         `json:"relay_only,omitempty"`
	Drops     DropReport   `json:"drops"`
	Warn      []string     `json:"warn,omitempty"`
}

// IfaceReport describes the capture adapter.
type IfaceReport struct {
	Name  string `json:"name"`
	Desc  string `json:"desc"`
	IP    string `json:"ip"` // the PC's LAN IP on this adapter
	Wired bool   `json:"wired"`
	Kind  string `json:"kind"`
}

// CaptureState is the packet-capture status.
type CaptureState struct {
	State string `json:"state"` // ok, error, off, sim
	Err   string `json:"err,omitempty"`
	Lib   string `json:"lib,omitempty"`
}

// XboxReport describes a detected console.
type XboxReport struct {
	MAC     string   `json:"mac"`
	IPs     []string `json:"ips,omitempty"`   // LAN IPs the console uses (from its ARP/IP traffic)
	SLIP    string   `json:"sl_ip,omitempty"` // source IP inside System Link packets
	Vendor  string   `json:"vendor,omitempty"`
	Auto    bool     `json:"auto"`
	SeenAgo float64  `json:"seen_ago"` // seconds, -1 never
	Out     uint64   `json:"out"`
	In      uint64   `json:"in"`
}

// LinkReport is one client's view of its link to another member.
type LinkReport struct {
	ID       uint16  `json:"id"`
	Path     string  `json:"path"` // direct, lan, relay, host, down
	RTT      float64 `json:"rtt"`
	Jitter   float64 `json:"jitter"`
	Loss     float64 `json:"loss"`
	RelayRTT float64 `json:"relay_rtt"`
	Up       bool    `json:"up"`
}

// DropReport counts frames rejected by the security filter.
type DropReport struct {
	IngressPolicy uint64 `json:"in_policy"`
	IngressSpoof  uint64 `json:"in_spoof"`
	IngressRate   uint64 `json:"in_rate"`
	EgressPolicy  uint64 `json:"out_policy"`
}

// ServerStats is the server's view, sent periodically.
type ServerStats struct {
	Version string       `json:"version"`
	Uptime  float64      `json:"uptime"`
	Clients []ClientStat `json:"clients"`
}

// ClientStat is the server's view of one member.
type ClientStat struct {
	ID        uint16  `json:"id"`
	LastSeen  float64 `json:"last_seen"`
	RxPkts    uint64  `json:"rx"`
	TxPkts    uint64  `json:"tx"`
	RelayPkts uint64  `json:"relay"`
	RelayKB   uint64  `json:"relay_kb"`
	Dropped   uint64  `json:"dropped"`
}

// Admin is a host-control command, valid only with the admin key.
type Admin struct {
	Key    string `json:"key"`
	Action string `json:"action"` // kick, lock, unlock
	ID     uint16 `json:"id,omitempty"`
}

// AdminResult answers an Admin command.
type AdminResult struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

// Kicked tells a client it was removed.
type Kicked struct {
	Reason string `json:"reason"`
}

// ---- sanitizing untrusted strings ----

// MaxNameLen is the longest gamertag.
const MaxNameLen = 20

// CleanName sanitizes a gamertag: printable characters only, trimmed,
// length-limited. Display code must still treat it as untrusted text.
func CleanName(s string) string {
	var b strings.Builder
	n := 0
	for _, r := range s {
		if n >= MaxNameLen {
			break
		}
		if unicode.IsPrint(r) && r != '<' && r != '>' && r != '"' && r != '\'' && r != '&' && r != '`' {
			b.WriteRune(r)
			n++
		}
	}
	out := strings.TrimSpace(b.String())
	if out == "" {
		out = "Player"
	}
	return out
}

// CleanText limits and sanitizes a short diagnostic string.
func CleanText(s string, max int) string {
	var b strings.Builder
	n := 0
	for _, r := range s {
		if n >= max {
			break
		}
		if unicode.IsPrint(r) {
			b.WriteRune(r)
			n++
		}
	}
	return b.String()
}

// MaxXboxes is how many consoles one client (one house) can bring into a
// session. The host enforces it: hosts on xChaos 0.1.1 or older accept 4.
const MaxXboxes = 8

// SanitizeReport bounds every field of an untrusted report.
func SanitizeReport(r *Report) {
	r.App = CleanText(r.App, 16)
	r.OS = CleanText(r.OS, 24)
	r.State = CleanText(r.State, 16)
	r.Iface.Name = CleanText(r.Iface.Name, 40)
	r.Iface.Desc = CleanText(r.Iface.Desc, 80)
	r.Iface.Kind = CleanText(r.Iface.Kind, 16)
	r.Iface.IP = CleanText(r.Iface.IP, 15)
	r.Capture.State = CleanText(r.Capture.State, 12)
	r.Capture.Err = CleanText(r.Capture.Err, 160)
	r.Capture.Lib = CleanText(r.Capture.Lib, 60)
	if len(r.Xboxes) > MaxXboxes {
		r.Xboxes = r.Xboxes[:MaxXboxes]
	}
	for i := range r.Xboxes {
		x := &r.Xboxes[i]
		x.MAC = CleanText(x.MAC, 17)
		x.Vendor = CleanText(x.Vendor, 32)
		x.SLIP = CleanText(x.SLIP, 15)
		if len(x.IPs) > 4 {
			x.IPs = x.IPs[:4]
		}
		for j := range x.IPs {
			x.IPs[j] = CleanText(x.IPs[j], 15)
		}
	}
	if len(r.Links) > 32 {
		r.Links = r.Links[:32]
	}
	for i := range r.Links {
		r.Links[i].Path = CleanText(r.Links[i].Path, 8)
	}
	if len(r.Warn) > 16 {
		r.Warn = r.Warn[:16]
	}
	for i := range r.Warn {
		r.Warn[i] = CleanText(r.Warn[i], 32)
	}
}

// NowMS returns the current unix time in milliseconds.
func NowMS() int64 { return time.Now().UnixNano() / int64(time.Millisecond) }
