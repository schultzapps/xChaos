package client

import (
	"time"

	"xchaos/internal/capture"
	"xchaos/internal/frame"
	"xchaos/internal/proto"
)

// Snapshot is everything the console shows, taken under one lock.
type Snapshot struct {
	State       string             `json:"state"`
	Message     string             `json:"message"`
	MyID        uint16             `json:"my_id"`
	Name        string             `json:"name"`
	Server      string             `json:"server"`
	ServerRTT   float64            `json:"server_rtt"`
	ServerLoss  float64            `json:"server_loss"`
	PublicAddr  string             `json:"public_addr"`
	LocalPort   int                `json:"local_port"`
	Session     string             `json:"session"`
	Locked      bool               `json:"locked"`
	MaxPlayers  int                `json:"max_players"`
	IsHost      bool               `json:"is_host"`
	ConnectedS  float64            `json:"connected_s"`
	Iface       capture.Iface      `json:"iface"`
	Capture     proto.CaptureState `json:"capture"`
	Xboxes      []proto.XboxReport `json:"xboxes"`
	LocalDevs   int                `json:"local_devices"`
	Me          proto.Player       `json:"me"`
	MyReport    proto.Report       `json:"my_report"`
	Peers       []PeerView         `json:"peers"`
	ServerStats proto.ServerStats  `json:"server_stats"`
	Counters    Counters           `json:"counters"`
	Drops       proto.DropReport   `json:"drops"`
	Policy      frame.Policy       `json:"policy"`
	RelayOnly   bool               `json:"relay_only"`
	Events      []Event            `json:"events"`
	TraceOn     bool               `json:"trace_on"`
	Trace       []TraceItem        `json:"trace"`
}

// PeerView is one remote player.
type PeerView struct {
	proto.Player
	Path       string        `json:"path"`
	DirectAddr string        `json:"direct_addr"`
	RTT        float64       `json:"rtt"`
	Jitter     float64       `json:"jitter"`
	Loss       float64       `json:"loss"`
	DirectRTT  float64       `json:"direct_rtt"`
	RelayRTT   float64       `json:"relay_rtt"`
	RelayLoss  float64       `json:"relay_loss"`
	Hist       []float64     `json:"hist"`
	TxFrames   uint64        `json:"tx_frames"`
	RxFrames   uint64        `json:"rx_frames"`
	TxBytes    uint64        `json:"tx_bytes"`
	RxBytes    uint64        `json:"rx_bytes"`
	DropPolicy uint64        `json:"drop_policy"`
	DropSpoof  uint64        `json:"drop_spoof"`
	DropRate   uint64        `json:"drop_rate"`
	BadAuth    uint64        `json:"bad_auth"`
	Replays    uint64        `json:"replays"`
	LastDrop   string        `json:"last_drop"`
	Report     *proto.Report `json:"report"`
	ReportAge  float64       `json:"report_age"`
	SameLAN    bool          `json:"same_lan"`
}

// Snapshot returns the current state. withTrace includes the packet trace.
func (e *Engine) Snapshot(withTrace bool) Snapshot {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := time.Now()
	s := Snapshot{
		State: e.state, Message: e.stateMsg, MyID: e.myID, Name: e.opts.Name,
		Server: e.opts.Invite.Addr(), PublicAddr: e.pubAddr, LocalPort: e.LocalPort(),
		Session: e.session, Locked: e.locked, MaxPlayers: e.maxP, IsHost: e.isHost,
		Iface: e.opts.DeviceInfo, Capture: e.opts.Capture, LocalDevs: len(e.localDev.m),
		Me: e.me, ServerStats: e.srvStats, Counters: e.cnt, Drops: e.drops,
		Policy: e.opts.Policy, RelayOnly: e.opts.RelayOnly, TraceOn: e.traceOn,
		Events: e.events.last(250),
	}
	if e.srvRTT.has {
		s.ServerRTT, s.ServerLoss = round1(e.srvRTT.rtt), round1(e.srvRTT.loss())
	}
	if !e.connectedAt.IsZero() {
		s.ConnectedS = now.Sub(e.connectedAt).Seconds()
	}
	for _, x := range e.sortedXboxesLocked() {
		s.Xboxes = append(s.Xboxes, x.report(now))
	}
	s.MyReport = e.buildReportLocked(now)
	for _, p := range e.sortedPeersLocked() {
		l := e.linkReportLocked(p, now)
		v := PeerView{Player: p.Player, Path: p.path, RTT: l.RTT, Jitter: l.Jitter, Loss: l.Loss,
			RelayRTT: l.RelayRTT, RelayLoss: round1(p.rstats.loss()),
			TxFrames: p.txFrames, RxFrames: p.rxFrames, TxBytes: p.txBytes, RxBytes: p.rxBytes,
			DropPolicy: p.dropPolicy, DropSpoof: p.dropSpoof, DropRate: p.dropRate,
			BadAuth: p.badAuth, Replays: p.replays, LastDrop: p.lastDrop, Report: p.report}
		if p.dstats.has {
			v.DirectRTT = round1(p.dstats.rtt)
		}
		if p.direct != nil {
			v.DirectAddr = p.direct.String()
		}
		if p.path == "direct" || p.path == "lan" {
			v.Hist = append([]float64(nil), p.dstats.hist...)
		} else {
			v.Hist = append([]float64(nil), p.rstats.hist...)
		}
		if !p.reportAt.IsZero() {
			v.ReportAge = round1(now.Sub(p.reportAt).Seconds())
		}
		if t, ok := e.sameLAN[p.ID]; ok && now.Sub(t) < 2*time.Minute {
			v.SameLAN = true
		}
		s.Peers = append(s.Peers, v)
	}
	if withTrace {
		s.Trace = e.trace.last(300)
	}
	return s
}

// SetTrace turns the packet trace on or off.
func (e *Engine) SetTrace(on bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if on && !e.traceOn {
		e.trace.clear()
	}
	e.traceOn = on
}

// ForgetXbox removes a detected console and ignores it from now on.
func (e *Engine) ForgetXbox(m frame.MAC) {
	e.mu.Lock()
	defer e.mu.Unlock()
	delete(e.xboxes, m)
	e.ignored[m] = true
	e.reportSoon = true
	e.logLocked("info", "Stopped using "+m.String()+" as an Xbox")
}

// Admin sends a host command (kick/lock/unlock) to a remote server. Only
// works if the server was started with the same admin key.
func (e *Engine) Admin(action string, id uint16) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.sendServerLocked(proto.TAdmin, mustJSON(proto.Admin{Key: e.opts.AdminKey, Action: action, ID: id}))
}

// Log adds an event to this engine's log.
func (e *Engine) Log(sev, msg string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.logLocked(sev, msg)
}
