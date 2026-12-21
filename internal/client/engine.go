// Package client is the xChaos tunnel client: it joins a session, connects
// to the other players (directly when NATs allow, else via the server),
// forwards System Link frames, and measures every link for the console.
package client

import (
	"bytes"
	"crypto/ecdh"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"runtime"
	"sort"
	"sync"
	"time"

	"xchaos/internal/capture"
	"xchaos/internal/frame"
	"xchaos/internal/proto"
)

// Options configures an Engine.
type Options struct {
	Name       string
	Invite     proto.Invite
	ListenPort int // local UDP port (0 = any)
	AdminKey   string

	Device     capture.Device // nil = no capture
	DeviceInfo capture.Iface
	Capture    proto.CaptureState

	XboxMACs   []frame.MAC // pinned consoles
	IgnoreMACs []frame.MAC
	AutoDetect bool
	RelayOnly  bool
	Policy     frame.Policy

	Logf func(sev, msg string)

	// Testing/demo hooks.
	Netem       func(dst *net.UDPAddr) (delay time.Duration, drop bool)
	ReportHook  func(*proto.Report)
	SeedLocal   func() []frame.MAC
	NoLocalCand bool
}

// Engine states.
const (
	StateStarting     = "starting"
	StateJoining      = "joining"
	StateConnected    = "connected"
	StateReconnecting = "reconnecting"
	StateRejected     = "rejected"
	StateKicked       = "kicked"
	StateStopped      = "stopped"
)

const (
	tickEvery      = 250 * time.Millisecond
	helloEvery     = time.Second
	rejectRetry    = 10 * time.Second
	keepaliveEvery = time.Second
	serverTimeout  = 10 * time.Second
	pingEvery      = time.Second
	reportEvery    = 2 * time.Second
	directAlive    = 3500 * time.Millisecond
	ingressPPS     = 2500
	ingressBurst   = 500
	ingressBPS     = 2_000_000 // bytes/s
)

// Engine is one session membership.
type Engine struct {
	opts  Options
	conn  *net.UDPConn
	epoch time.Time
	pcMAC frame.MAC

	mu       sync.Mutex
	state    string
	stateMsg string
	srvAddr  *net.UDPAddr
	authKey  *proto.Key
	priv     *ecdh.PrivateKey
	pub      []byte
	csKey    *proto.Key
	srvWin   proto.ReplayWindow
	ctr      proto.Counter
	reasm    *proto.Reassembler
	myID     uint16
	session  string
	salt     []byte
	isHost   bool
	pubAddr  string
	locked   bool
	maxP     int
	me       proto.Player
	myMACs   map[frame.MAC]bool // Xboxes the server has bound to us
	srvStats proto.ServerStats
	srvRTT   *pathStats
	kaSeq    uint32

	peers      map[uint16]*Peer
	remoteMACs map[frame.MAC]uint16

	xboxes   map[frame.MAC]*xbox
	ignored  map[frame.MAC]bool
	localDev *macSet
	injected hashSet
	drops    proto.DropReport
	cnt      Counters
	sameLAN  map[uint16]time.Time

	events  *ring[Event]
	trace   *ring[TraceItem]
	traceOn bool

	connectedAt  time.Time
	lastHello    time.Time
	lastSrvRx    time.Time
	lastKA       time.Time
	lastPing     time.Time
	lastReport   time.Time
	reportSoon   bool
	joinAttempts int

	stop chan struct{}
	wg   sync.WaitGroup
	once sync.Once
}

// Counters are totals for this client.
type Counters struct {
	FramesOut    uint64 `json:"frames_out"`
	FramesIn     uint64 `json:"frames_in"`
	BytesOut     uint64 `json:"bytes_out"`
	BytesIn      uint64 `json:"bytes_in"`
	InjectErrors uint64 `json:"inject_errors"`
	CaptureErrs  uint64 `json:"capture_errors"`
	BadPackets   uint64 `json:"bad_packets"`
}

// Peer is another player.
type Peer struct {
	proto.Player
	key       *proto.Key
	win       proto.ReplayWindow
	macs      map[frame.MAC]bool
	pubAddr   *net.UDPAddr
	locals    []*net.UDPAddr
	reflexive *net.UDPAddr
	direct    *net.UDPAddr
	dstats    *pathStats
	rstats    *pathStats
	seq       uint32
	path      string
	report    *proto.Report
	reportAt  time.Time
	firstSeen time.Time

	txFrames, rxFrames, txBytes, rxBytes uint64
	dropPolicy, dropSpoof, dropRate      uint64
	badAuth, replays                     uint64
	lastDrop                             string
	lastDropLog                          time.Time
	pkts                                 bucket
	bytesB                               bucket
}

type xbox struct {
	mac       frame.MAC
	auto      bool
	ips       map[string]time.Time
	slip      string
	firstSeen time.Time
	lastSeen  time.Time
	out, in   uint64
	dropOut   uint64
}

// New creates an engine. Start begins joining.
func New(opts Options) (*Engine, error) {
	if opts.Logf == nil {
		opts.Logf = func(string, string) {}
	}
	if len(opts.Policy.Ports) == 0 {
		opts.Policy = frame.DefaultPolicy()
	}
	ak, err := proto.NewKey(proto.AuthKey(opts.Invite.Secret))
	if err != nil {
		return nil, err
	}
	e := &Engine{
		opts:       opts,
		epoch:      time.Now(),
		state:      StateStarting,
		authKey:    ak,
		reasm:      proto.NewReassembler(),
		peers:      map[uint16]*Peer{},
		remoteMACs: map[frame.MAC]uint16{},
		xboxes:     map[frame.MAC]*xbox{},
		ignored:    map[frame.MAC]bool{},
		localDev:   newMACSet(2048),
		sameLAN:    map[uint16]time.Time{},
		events:     newRing[Event](400),
		trace:      newRing[TraceItem](400),
		srvRTT:     newPathStats(),
		stop:       make(chan struct{}),
	}
	if m, err := frame.ParseMAC(opts.DeviceInfo.MAC); err == nil {
		e.pcMAC = m
	}
	for _, m := range opts.IgnoreMACs {
		e.ignored[m] = true
	}
	for _, m := range opts.XboxMACs {
		e.xboxes[m] = newXbox(m, false)
	}
	return e, nil
}

func newXbox(m frame.MAC, auto bool) *xbox {
	return &xbox{mac: m, auto: auto, ips: map[string]time.Time{}, firstSeen: time.Now()}
}

// Start opens the UDP socket and begins joining the session.
func (e *Engine) Start() error {
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{Port: e.opts.ListenPort})
	if err != nil {
		return fmt.Errorf("cannot open UDP port %d: %w", e.opts.ListenPort, err)
	}
	e.conn = conn
	e.mu.Lock()
	e.setStateLocked(StateJoining, "Contacting server "+e.opts.Invite.Addr())
	e.logLocked("info", fmt.Sprintf("xChaos %s started on UDP port %d", proto.AppVersion, e.LocalPort()))
	e.mu.Unlock()
	e.wg.Add(2)
	go e.readLoop()
	go e.tickLoop()
	if e.opts.Device != nil {
		e.wg.Add(1)
		go e.captureLoop()
		if e.opts.SeedLocal != nil {
			e.wg.Add(1)
			go e.seedLoop()
		}
	}
	return nil
}

// LocalPort is the bound UDP port.
func (e *Engine) LocalPort() int {
	if e.conn == nil {
		return 0
	}
	return e.conn.LocalAddr().(*net.UDPAddr).Port
}

// Stop leaves the session and releases the socket and capture device.
func (e *Engine) Stop() {
	e.once.Do(func() {
		e.mu.Lock()
		if e.state == StateConnected {
			e.sendServerLocked(proto.TBye, nil)
		}
		e.setStateLocked(StateStopped, "Stopped")
		e.mu.Unlock()
		close(e.stop)
		if e.conn != nil {
			e.conn.Close()
		}
		if e.opts.Device != nil {
			e.opts.Device.Close()
		}
		e.wg.Wait()
	})
}

func (e *Engine) logLocked(sev, msg string) {
	e.events.add(Event{T: proto.NowMS(), Sev: sev, Msg: msg})
	e.opts.Logf(sev, msg)
}

func (e *Engine) setStateLocked(s, msg string) {
	e.state, e.stateMsg = s, msg
}

func (e *Engine) now() int64 { return int64(time.Since(e.epoch)) }

// ---- sending ----

func (e *Engine) write(b []byte, to *net.UDPAddr) {
	if to == nil {
		return
	}
	if e.opts.Netem != nil {
		d, drop := e.opts.Netem(to)
		if drop {
			return
		}
		if d > 0 {
			cp := append([]byte(nil), b...)
			time.AfterFunc(d, func() { e.conn.WriteToUDP(cp, to) })
			return
		}
	}
	e.conn.WriteToUDP(b, to)
}

func (e *Engine) sendServerLocked(typ byte, payload []byte) {
	if e.csKey == nil {
		return
	}
	dgs, err := e.csKey.Seal(typ, e.myID, proto.ServerID, &e.ctr, payload, true)
	if err != nil {
		return
	}
	for _, d := range dgs {
		e.write(d, e.srvAddr)
	}
}

// sendPeerLocked sends a message to a peer over a direct address, or via
// the server relay if to is nil.
func (e *Engine) sendPeerLocked(p *Peer, typ byte, payload []byte, to *net.UDPAddr) {
	dgs, err := p.key.Seal(typ, e.myID, p.ID, &e.ctr, payload, true)
	if err != nil {
		return
	}
	for _, d := range dgs {
		if to != nil {
			e.write(d, to)
			continue
		}
		e.sendServerLocked(proto.TRelay, d)
	}
}

// dataPathLocked picks where data to p goes: a healthy direct address, or
// nil for the relay.
func (e *Engine) dataPathLocked(p *Peer, now time.Time) *net.UDPAddr {
	if p.direct != nil && p.dstats.alive(now, directAlive) {
		return p.direct
	}
	return nil
}

// ---- loops ----

func (e *Engine) readLoop() {
	defer e.wg.Done()
	buf := make([]byte, proto.MaxDatagram+1)
	for {
		n, addr, err := e.conn.ReadFromUDP(buf)
		if err != nil {
			select {
			case <-e.stop:
				return
			default:
			}
			if errors.Is(err, net.ErrClosed) {
				return
			}
			continue // e.g. ICMP unreachable on Windows
		}
		if n > proto.MaxDatagram {
			continue
		}
		b := append([]byte(nil), buf[:n]...)
		e.handle(b, addr)
	}
}

func (e *Engine) tickLoop() {
	defer e.wg.Done()
	t := time.NewTicker(tickEvery)
	defer t.Stop()
	e.tick(time.Now())
	for {
		select {
		case <-e.stop:
			return
		case now := <-t.C:
			e.tick(now)
		}
	}
}

func (e *Engine) tick(now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	switch e.state {
	case StateJoining, StateReconnecting:
		if now.Sub(e.lastHello) >= helloEvery {
			e.sendHelloLocked(now)
		}
	case StateRejected:
		if now.Sub(e.lastHello) >= rejectRetry {
			e.sendHelloLocked(now)
		}
	case StateConnected:
		if now.Sub(e.lastSrvRx) > serverTimeout {
			e.logLocked("error", "Lost contact with the server (no reply for 10s). Reconnecting...")
			e.resetSessionLocked(StateReconnecting, "Lost contact with server, reconnecting")
			return
		}
		if now.Sub(e.lastKA) >= keepaliveEvery {
			e.lastKA = now
			e.kaSeq++
			var b [12]byte
			binary.BigEndian.PutUint32(b[0:], e.kaSeq)
			binary.BigEndian.PutUint64(b[4:], uint64(e.now()))
			e.srvRTT.sent(e.kaSeq, now)
			e.sendServerLocked(proto.TKeepalive, b[:])
		}
		e.srvRTT.expire(now)
		if now.Sub(e.lastPing) >= pingEvery {
			e.lastPing = now
			for _, p := range e.sortedPeersLocked() {
				e.pingPeerLocked(p, now)
			}
		}
		for _, p := range e.peers {
			p.dstats.expire(now)
			p.rstats.expire(now)
			e.updatePathLocked(p, now)
		}
		if e.reportSoon || now.Sub(e.lastReport) >= reportEvery {
			e.reportSoon = false
			e.lastReport = now
			r := e.buildReportLocked(now)
			e.sendServerLocked(proto.TReport, mustJSON(r))
		}
	}
	e.reasm.Expire(now)
	e.injected.expire(now, 2*time.Second)
}

// ---- joining ----

func (e *Engine) sendHelloLocked(now time.Time) {
	e.lastHello = now
	e.joinAttempts++
	if e.priv == nil {
		k, err := proto.NewKeypair()
		if err != nil {
			return
		}
		e.priv, e.pub = k, k.PublicKey().Bytes()
	}
	// Resolve every few attempts so a dynamic-DNS change is picked up.
	if e.srvAddr == nil || e.joinAttempts%5 == 1 {
		ua, err := net.ResolveUDPAddr("udp4", e.opts.Invite.Addr())
		if err != nil {
			e.setStateLocked(e.state, "Cannot resolve server address "+e.opts.Invite.Host+": "+err.Error())
			return
		}
		e.srvAddr = ua
	}
	h := proto.Hello{App: proto.AppVersion, Proto: proto.Version, Name: e.opts.Name, Pub: e.pub,
		TS: proto.NowMS(), OS: runtime.GOOS + "/" + runtime.GOARCH, RelayOnly: e.opts.RelayOnly}
	if !e.opts.NoLocalCand && !e.opts.RelayOnly {
		h.Locals = localCandidates(e.LocalPort())
	}
	dg, err := e.authKey.SealRandom(proto.THello, proto.AnonID, proto.ServerID, mustJSON(h))
	if err != nil {
		return
	}
	e.write(dg, e.srvAddr)
	if e.state == StateJoining && e.joinAttempts == 6 {
		e.logLocked("warn", "No answer from the server after 5 tries. Check the server address and that the room owner's UDP port "+
			fmt.Sprint(e.opts.Invite.Port)+" is forwarded and their xChaos is running.")
		e.stateMsg = "No answer from " + e.opts.Invite.Addr() + " — is the room owner online and the port forwarded?"
	}
}

func (e *Engine) resetSessionLocked(state, msg string) {
	e.setStateLocked(state, msg)
	e.csKey, e.priv, e.pub, e.myID = nil, nil, nil, 0
	e.srvWin = proto.ReplayWindow{}
	e.peers = map[uint16]*Peer{}
	e.remoteMACs = map[frame.MAC]uint16{}
	e.myMACs = nil
	e.joinAttempts = 0
	e.srvRTT.reset()
	e.connectedAt = time.Time{}
}

func (e *Engine) handleWelcomeLocked(b []byte) {
	o, err := e.authKey.Open(b)
	if err != nil {
		return
	}
	var w proto.Welcome
	if json.Unmarshal(o.Plain, &w) != nil || !bytes.Equal(w.ClientPub, e.pub) {
		return
	}
	if e.state == StateConnected {
		return // duplicate
	}
	if w.Error != "" {
		if e.state != StateRejected || e.stateMsg != w.Error {
			e.logLocked("error", "Server refused to let us join: "+w.Error)
		}
		e.setStateLocked(StateRejected, w.Error)
		return
	}
	shared, err := proto.DH(e.priv, w.Pub)
	if err != nil {
		return
	}
	k, err := proto.NewKey(proto.SessionKey(e.opts.Invite.Secret, shared, e.pub, w.Pub))
	if err != nil {
		return
	}
	e.csKey, e.myID, e.session, e.salt = k, w.ID, w.Session, w.Salt
	e.isHost, e.pubAddr = w.Host, w.YourAddr
	now := time.Now()
	e.lastSrvRx, e.connectedAt, e.reportSoon = now, now, true
	e.setStateLocked(StateConnected, "Connected")
	where := e.opts.Invite.Addr()
	if w.Host {
		where = "your own server (your room)"
	}
	e.logLocked("info", fmt.Sprintf("Joined room %s on %s as %q (player #%d)", w.Session, where, e.opts.Name, w.ID))
}

// ---- receiving ----

func (e *Engine) handle(b []byte, from *net.UDPAddr) {
	defer func() {
		if r := recover(); r != nil {
			e.opts.Logf("error", fmt.Sprintf("recovered from panic handling packet: %v", r))
		}
	}()
	if len(b) == 5 && b[0] == proto.Magic0 && b[1] == proto.Magic1 && b[3] == proto.TAuthFail {
		e.mu.Lock()
		if sameAddr(from, e.srvAddr) && e.state != StateConnected {
			msg := "The room rejected the join code. Ask the room owner for their current code (it changes if they press New join code)."
			if b[4] == proto.AuthFailVersion {
				msg = "The server runs an incompatible xChaos version. Everyone must use the same version."
			}
			if e.stateMsg != msg {
				e.logLocked("error", msg)
			}
			e.setStateLocked(StateRejected, msg)
		}
		e.mu.Unlock()
		return
	}
	h, err := proto.ParseHeader(b)
	if err != nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	switch {
	case h.Type == proto.TWelcome:
		if sameAddr(from, e.srvAddr) {
			e.handleWelcomeLocked(b)
		}
	case proto.IsSessionType(h.Type):
		if e.csKey == nil || h.From != proto.ServerID || h.To != e.myID {
			return
		}
		o, err := e.csKey.Open(b)
		if err != nil {
			e.cnt.BadPackets++
			return
		}
		if !e.srvWin.Accept(o.Counter) {
			return
		}
		e.lastSrvRx = time.Now()
		if h.Type == proto.TRelayed {
			e.handlePeerDatagramLocked(o.Plain, nil)
			return
		}
		msg, ok := e.reasm.Add(o)
		if ok {
			e.handleServerMsgLocked(h.Type, msg)
		}
	case proto.IsPeerType(h.Type):
		e.handlePeerDatagramLocked(b, from)
	}
}

func (e *Engine) handleServerMsgLocked(typ byte, msg []byte) {
	now := time.Now()
	switch typ {
	case proto.TKeepaliveAck:
		if len(msg) >= 12 {
			seq := binary.BigEndian.Uint32(msg)
			sent := int64(binary.BigEndian.Uint64(msg[4:]))
			e.srvRTT.got(seq, time.Duration(e.now()-sent), now)
		}
	case proto.TRosterIDs:
		var r proto.RosterIDs
		if json.Unmarshal(msg, &r) != nil {
			return
		}
		e.locked, e.maxP = r.Locked, r.Max
		keep := map[uint16]bool{}
		for _, id := range r.IDs {
			keep[id] = true
		}
		for id, p := range e.peers {
			if !keep[id] {
				delete(e.peers, id)
				e.logLocked("info", p.Name+" left the room")
			}
		}
		e.rebuildRemoteMACsLocked()
	case proto.TPlayer:
		var p proto.Player
		if json.Unmarshal(msg, &p) != nil {
			return
		}
		p.Name = proto.CleanName(p.Name)
		if p.ID == e.myID {
			if len(p.Conflicts) > 0 && len(e.me.Conflicts) == 0 {
				e.logLocked("error", "The server refused your Xbox MAC because another player already registered it (duplicate MAC).")
			}
			e.me = p
			e.myMACs = map[frame.MAC]bool{}
			for _, s := range p.MACs {
				if m, err := frame.ParseMAC(s); err == nil {
					e.myMACs[m] = true
				}
			}
			return
		}
		e.upsertPeerLocked(p, now)
	case proto.TPeerReport:
		if len(msg) < 2 {
			return
		}
		id := binary.BigEndian.Uint16(msg)
		p := e.peers[id]
		if p == nil {
			return
		}
		var r proto.Report
		if json.Unmarshal(msg[2:], &r) != nil {
			return
		}
		proto.SanitizeReport(&r)
		p.report, p.reportAt = &r, now
	case proto.TServerStats:
		var st proto.ServerStats
		if json.Unmarshal(msg, &st) == nil {
			e.srvStats = st
		}
	case proto.TKicked:
		var k proto.Kicked
		json.Unmarshal(msg, &k)
		reason := proto.CleanText(k.Reason, 120)
		e.logLocked("error", "Removed from the room: "+reason)
		e.resetSessionLocked(StateKicked, reason)
	case proto.TAdminResult:
		var r proto.AdminResult
		if json.Unmarshal(msg, &r) == nil {
			if r.OK {
				e.logLocked("info", "Room owner command accepted")
			} else {
				e.logLocked("error", "Room owner command refused: "+proto.CleanText(r.Error, 80))
			}
		}
	}
}

func (e *Engine) upsertPeerLocked(pl proto.Player, now time.Time) {
	p := e.peers[pl.ID]
	if p != nil && !bytes.Equal(p.Pub, pl.Pub) {
		p = nil // same id, new identity
	}
	if p == nil {
		shared, err := proto.DH(e.priv, pl.Pub)
		if err != nil {
			return
		}
		k, err := proto.NewKey(proto.PeerKey(e.salt, shared, e.pub, pl.Pub))
		if err != nil {
			return
		}
		p = &Peer{key: k, dstats: newPathStats(), rstats: newPathStats(), firstSeen: now, path: "connecting"}
		e.peers[pl.ID] = p
		e.logLocked("info", fmt.Sprintf("%s joined (%s)", pl.Name, pl.OS))
	}
	p.Player = pl
	p.macs = map[frame.MAC]bool{}
	for _, s := range pl.MACs {
		if m, err := frame.ParseMAC(s); err == nil && m.IsUnicastHost() {
			p.macs[m] = true
		}
	}
	p.pubAddr = nil
	if ua, err := net.ResolveUDPAddr("udp4", pl.Addr); err == nil && pl.Addr != "" {
		p.pubAddr = ua
	}
	p.locals = nil
	for _, l := range pl.Locals {
		if ua, err := net.ResolveUDPAddr("udp4", l); err == nil {
			p.locals = append(p.locals, ua)
		}
	}
	e.rebuildRemoteMACsLocked()
}

func (e *Engine) rebuildRemoteMACsLocked() {
	e.remoteMACs = map[frame.MAC]uint16{}
	for id, p := range e.peers {
		for m := range p.macs {
			e.remoteMACs[m] = id
		}
	}
}

func (e *Engine) handlePeerDatagramLocked(b []byte, from *net.UDPAddr) {
	h, err := proto.ParseHeader(b)
	if err != nil || !proto.IsPeerType(h.Type) || h.To != e.myID {
		return
	}
	p := e.peers[h.From]
	if p == nil {
		return
	}
	o, err := p.key.Open(b)
	if err != nil {
		p.badAuth++
		return
	}
	if !p.win.Accept(o.Counter) {
		p.replays++
		return
	}
	direct := from != nil
	if direct && !e.knownCandidateLocked(p, from) {
		// Authenticated packet from an address we didn't know: their NAT
		// mapped them somewhere new. Learn it (peer-reflexive candidate).
		p.reflexive = from
	}
	msg, ok := e.reasm.Add(o)
	if !ok {
		return
	}
	switch h.Type {
	case proto.TPing:
		if len(msg) == 13 {
			e.sendPeerLocked(p, proto.TPong, msg, from)
		}
	case proto.TPong:
		e.onPongLocked(p, msg, from)
	case proto.TFrame:
		e.ingressLocked(p, msg, direct)
	}
}

func (e *Engine) knownCandidateLocked(p *Peer, a *net.UDPAddr) bool {
	if sameAddr(a, p.pubAddr) || sameAddr(a, p.reflexive) {
		return true
	}
	for _, l := range p.locals {
		if sameAddr(a, l) {
			return true
		}
	}
	return false
}

// ---- pinging and path selection ----

func (e *Engine) candidatesLocked(p *Peer) []*net.UDPAddr {
	if e.opts.RelayOnly || p.RelayOnly {
		return nil
	}
	var out []*net.UDPAddr
	add := func(a *net.UDPAddr) {
		if a == nil {
			return
		}
		for _, x := range out {
			if sameAddr(x, a) {
				return
			}
		}
		out = append(out, a)
	}
	for _, l := range p.locals {
		add(l)
	}
	add(p.pubAddr)
	add(p.reflexive)
	if len(out) > 5 {
		out = out[:5]
	}
	return out
}

func (e *Engine) pingPeerLocked(p *Peer, now time.Time) {
	mk := func(path byte) []byte {
		p.seq++
		b := make([]byte, 13)
		binary.BigEndian.PutUint32(b[0:], p.seq)
		binary.BigEndian.PutUint64(b[4:], uint64(e.now()))
		b[12] = path
		return b
	}
	// Direct: ping the established address, or punch every candidate.
	if direct := e.dataPathLocked(p, now); direct != nil {
		b := mk(0)
		p.dstats.sent(p.seq, now)
		e.sendPeerLocked(p, proto.TPing, b, direct)
	} else if cands := e.candidatesLocked(p); len(cands) > 0 {
		b := mk(0)
		p.dstats.sent(p.seq, now)
		for _, c := range cands {
			e.sendPeerLocked(p, proto.TPing, b, c)
		}
	}
	// Relay path, measured continuously so the console can compare.
	b := mk(1)
	p.rstats.sent(p.seq, now)
	e.sendPeerLocked(p, proto.TPing, b, nil)
}

func (e *Engine) onPongLocked(p *Peer, msg []byte, from *net.UDPAddr) {
	if len(msg) != 13 {
		return
	}
	now := time.Now()
	seq := binary.BigEndian.Uint32(msg)
	sent := int64(binary.BigEndian.Uint64(msg[4:]))
	rtt := time.Duration(e.now() - sent)
	if rtt < 0 || rtt > 10*time.Second {
		return
	}
	if msg[12] == 1 {
		if from == nil {
			p.rstats.got(seq, rtt, now)
		}
		return
	}
	if from == nil {
		return
	}
	hadPath := p.direct != nil && p.dstats.alive(now, directAlive)
	if !p.dstats.got(seq, rtt, now) {
		return // duplicate answer from another candidate address
	}
	if !hadPath || sameAddr(p.direct, from) {
		p.direct = from
	}
}

func (e *Engine) updatePathLocked(p *Peer, now time.Time) {
	path := "down"
	switch {
	case e.dataPathLocked(p, now) != nil:
		path = "direct"
		if isPrivateIP(p.direct.IP) {
			path = "lan"
		}
	case p.rstats.alive(now, 5*time.Second):
		path = "relay"
		if p.Host || e.isHost {
			path = "host" // server runs on one end: as fast as direct
		}
	case now.Sub(p.firstSeen) < 6*time.Second:
		path = "connecting"
	}
	if path == p.path {
		return
	}
	old := p.path
	p.path = path
	switch path {
	case "direct", "lan":
		e.logLocked("info", fmt.Sprintf("%s: direct connection established via %s (%.0f ms)", p.Name, p.direct, p.dstats.rtt))
	case "host":
		e.logLocked("info", fmt.Sprintf("%s: connected through the room owner's server (%.0f ms)", p.Name, p.rstats.rtt))
	case "relay":
		if old == "direct" || old == "lan" {
			e.logLocked("warn", fmt.Sprintf("%s: direct connection lost, falling back to the server relay", p.Name))
		} else {
			e.logLocked("warn", fmt.Sprintf("%s: could not connect directly (NAT/firewall); using the server relay (%.0f ms)", p.Name, p.rstats.rtt))
		}
	case "down":
		e.logLocked("error", fmt.Sprintf("%s: no connection (neither direct nor relay pings are answered)", p.Name))
	}
}

func (e *Engine) sortedPeersLocked() []*Peer {
	out := make([]*Peer, 0, len(e.peers))
	for _, p := range e.peers {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// ---- reports ----

func (e *Engine) buildReportLocked(now time.Time) proto.Report {
	r := proto.Report{App: proto.AppVersion, OS: runtime.GOOS + "/" + runtime.GOARCH, State: e.state,
		Capture: e.opts.Capture, RelayOnly: e.opts.RelayOnly, Drops: e.drops}
	r.Iface = proto.IfaceReport{Name: e.opts.DeviceInfo.ID, Desc: e.opts.DeviceInfo.Desc,
		Wired: e.opts.DeviceInfo.Wired, Kind: e.opts.DeviceInfo.Kind}
	if len(e.opts.DeviceInfo.IPs) > 0 {
		r.Iface.IP = e.opts.DeviceInfo.IPs[0]
	}
	if e.srvRTT.has {
		r.SrvRTT = round1(e.srvRTT.rtt)
	}
	for _, x := range e.sortedXboxesLocked() {
		r.Xboxes = append(r.Xboxes, x.report(now))
	}
	for _, p := range e.sortedPeersLocked() {
		r.Links = append(r.Links, e.linkReportLocked(p, now))
	}
	if !e.opts.DeviceInfo.Wired && e.opts.Capture.State != "sim" {
		r.Warn = append(r.Warn, "not-wired")
	}
	if e.opts.ReportHook != nil {
		e.opts.ReportHook(&r)
	}
	return r
}

func (e *Engine) linkReportLocked(p *Peer, now time.Time) proto.LinkReport {
	l := proto.LinkReport{ID: p.ID, Path: p.path}
	if p.rstats.has {
		l.RelayRTT = round1(p.rstats.rtt)
	}
	switch p.path {
	case "direct", "lan":
		l.RTT, l.Jitter, l.Loss, l.Up = round1(p.dstats.rtt), round1(p.dstats.jitter), round1(p.dstats.loss()), true
	case "relay", "host":
		l.RTT, l.Jitter, l.Loss, l.Up = round1(p.rstats.rtt), round1(p.rstats.jitter), round1(p.rstats.loss()), true
	default:
		l.Loss = 100
	}
	return l
}

func (e *Engine) sortedXboxesLocked() []*xbox {
	out := make([]*xbox, 0, len(e.xboxes))
	for _, x := range e.xboxes {
		out = append(out, x)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].mac.String() < out[j].mac.String() })
	return out
}

func (x *xbox) report(now time.Time) proto.XboxReport {
	r := proto.XboxReport{MAC: x.mac.String(), Vendor: frame.Vendor(x.mac), Auto: x.auto, SLIP: x.slip, Out: x.out, In: x.in, SeenAgo: -1}
	if !x.lastSeen.IsZero() {
		r.SeenAgo = round1(now.Sub(x.lastSeen).Seconds())
	}
	type ipT struct {
		ip string
		t  time.Time
	}
	var ips []ipT
	for ip, t := range x.ips {
		if now.Sub(t) < 15*time.Minute {
			ips = append(ips, ipT{ip, t})
		}
	}
	sort.Slice(ips, func(i, j int) bool { return ips[i].t.After(ips[j].t) })
	for i := 0; i < len(ips) && i < 4; i++ {
		r.IPs = append(r.IPs, ips[i].ip)
	}
	return r
}

func round1(f float64) float64 { return float64(int64(f*10+0.5)) / 10 }

func mustJSON(v interface{}) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}
