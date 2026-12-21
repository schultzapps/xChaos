// Package server is the xChaos rendezvous and relay server.
//
// It introduces players to each other (so they can connect directly) and
// relays traffic for pairs whose NATs prevent a direct connection. It only
// ever relays between authenticated members of the session; it is never an
// open relay, and it sends nothing to an address that has not proven it
// holds the invite code except a 5-byte, rate-limited rejection notice.
package server

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"sort"
	"strconv"
	"sync"
	"time"

	"xchaos/internal/frame"
	"xchaos/internal/proto"
)

// Config configures a server.
type Config struct {
	Listen     string // UDP listen address, e.g. ":34500"
	Secret     []byte // invite secret
	MaxPlayers int
	AdminKey   string // optional: lets a remote client kick/lock (VPS hosting)
	Logf       func(sev, msg string)
	// IsHost marks the hosting player's own client (default: loopback).
	// Its traffic to the server never leaves the PC, so relaying through
	// the server costs the host nothing.
	IsHost func(*net.UDPAddr) bool
}

// Timing and limits.
const (
	clientTimeout   = 20 * time.Second
	rosterInterval  = 5 * time.Second
	statsInterval   = 2 * time.Second
	helloMaxSkew    = 10 * time.Minute
	maxPlayersLimit = 16
	relayPPS        = 4000
	relayBurst      = 800
)

type client struct {
	id        uint16
	name      string
	pub       []byte
	addr      *net.UDPAddr
	key       *proto.Key
	win       proto.ReplayWindow
	joined    time.Time
	lastSeen  time.Time
	locals    []string
	relayOnly bool
	host      bool
	os, app   string
	macs      []frame.MAC
	conflicts []string
	report    []byte
	welcome   []byte
	rx, tx    uint64
	relay     uint64
	relayB    uint64
	dropped   uint64
	bucket    bucket
}

// Server is a running rendezvous/relay server.
type Server struct {
	cfg  Config
	conn *net.UDPConn

	mu          sync.Mutex
	authKey     *proto.Key
	secret      []byte
	session     string
	salt        []byte
	clients     map[uint16]*client
	byPub       map[string]*client
	macOwner    map[frame.MAC]uint16
	nextID      uint16
	locked      bool
	ctr         proto.Counter
	reasm       *proto.Reassembler
	helloNonces map[[proto.NonceLen]byte]time.Time
	failRL      map[string]time.Time
	helloRL     map[string]*bucket
	badJoins    []time.Time // wrong-code join attempts, newest last (bounded)
	badTotal    uint64
	dirty       bool
	lastRoster  time.Time
	lastStats   time.Time
	start       time.Time

	closeOnce sync.Once
	done      chan struct{}
	wg        sync.WaitGroup
}

// New starts listening. Call Run to serve.
func New(cfg Config) (*Server, error) {
	if len(cfg.Secret) != proto.SecretLen {
		return nil, errors.New("server needs a 16-byte invite secret")
	}
	if cfg.MaxPlayers <= 0 {
		cfg.MaxPlayers = 8
	}
	if cfg.MaxPlayers > maxPlayersLimit {
		cfg.MaxPlayers = maxPlayersLimit
	}
	if cfg.Logf == nil {
		cfg.Logf = func(string, string) {}
	}
	if cfg.IsHost == nil {
		cfg.IsHost = func(a *net.UDPAddr) bool { return a.IP.IsLoopback() }
	}
	ua, err := net.ResolveUDPAddr("udp4", cfg.Listen)
	if err != nil {
		return nil, err
	}
	conn, err := net.ListenUDP("udp4", ua)
	if err != nil {
		return nil, fmt.Errorf("cannot listen on UDP %s: %w", cfg.Listen, err)
	}
	s := &Server{
		cfg:         cfg,
		conn:        conn,
		clients:     map[uint16]*client{},
		byPub:       map[string]*client{},
		macOwner:    map[frame.MAC]uint16{},
		nextID:      1,
		reasm:       proto.NewReassembler(),
		helloNonces: map[[proto.NonceLen]byte]time.Time{},
		failRL:      map[string]time.Time{},
		helloRL:     map[string]*bucket{},
		start:       time.Now(),
		done:        make(chan struct{}),
	}
	if err := s.setSecretLocked(cfg.Secret); err != nil {
		conn.Close()
		return nil, err
	}
	sid := make([]byte, 6)
	rand.Read(sid)
	s.session = hex.EncodeToString(sid)
	s.salt = make([]byte, 16)
	rand.Read(s.salt)
	return s, nil
}

// Addr is the bound UDP address.
func (s *Server) Addr() *net.UDPAddr { return s.conn.LocalAddr().(*net.UDPAddr) }

// Run serves until Close.
func (s *Server) Run() {
	s.wg.Add(2)
	go s.readLoop()
	go s.tickLoop()
	s.cfg.Logf("info", fmt.Sprintf("Server listening on UDP %s (max %d players)", s.Addr(), s.cfg.MaxPlayers))
}

// Close stops the server and tells members it is shutting down.
func (s *Server) Close() {
	s.closeOnce.Do(func() {
		s.mu.Lock()
		for _, c := range s.clients {
			s.sendLocked(c, proto.TKicked, mustJSON(proto.Kicked{Reason: "The room owner closed the room"}))
		}
		s.mu.Unlock()
		close(s.done)
		s.conn.Close()
		s.wg.Wait()
	})
}

func (s *Server) setSecretLocked(secret []byte) error {
	k, err := proto.NewKey(proto.AuthKey(secret))
	if err != nil {
		return err
	}
	s.authKey = k
	s.secret = append([]byte(nil), secret...)
	return nil
}

// SetSecret rotates the invite code. Members already connected stay
// connected; only new joins need the new code.
func (s *Server) SetSecret(secret []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(secret) != proto.SecretLen {
		return errors.New("bad secret")
	}
	s.cfg.Logf("warn", "Invite code changed; old code no longer works for new joins")
	return s.setSecretLocked(secret)
}

// SetLocked blocks (or allows) new joins.
func (s *Server) SetLocked(v bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.locked != v {
		s.locked = v
		s.dirty = true
		if v {
			s.cfg.Logf("info", "Room locked: no new players can join")
		} else {
			s.cfg.Logf("info", "Room unlocked")
		}
	}
}

// Kick removes a member.
func (s *Server) Kick(id uint16, reason string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.clients[id]
	if c == nil {
		return errors.New("no such player")
	}
	if reason == "" {
		reason = "Removed by the room owner"
	}
	s.sendLocked(c, proto.TKicked, mustJSON(proto.Kicked{Reason: reason}))
	s.removeLocked(c, "kicked by the room owner")
	return nil
}

// ClientInfo is the host's view of one member.
type ClientInfo struct {
	ID        uint16   `json:"id"`
	Name      string   `json:"name"`
	Addr      string   `json:"addr"`
	Host      bool     `json:"host"`
	Joined    float64  `json:"joined_ago"`
	LastSeen  float64  `json:"last_seen"`
	Rx        uint64   `json:"rx"`
	Tx        uint64   `json:"tx"`
	Relay     uint64   `json:"relay"`
	RelayKB   uint64   `json:"relay_kb"`
	Dropped   uint64   `json:"dropped"`
	MACs      []string `json:"macs"`
	Conflicts []string `json:"conflicts"`
}

// Info is the host's view of the server.
type Info struct {
	Listen  string       `json:"listen"`
	Locked  bool         `json:"locked"`
	Max     int          `json:"max"`
	Uptime  float64      `json:"uptime"`
	Clients []ClientInfo `json:"clients"`
	// Wrong-code join attempts: total, and in the last 10 minutes.
	BadJoins       uint64 `json:"bad_joins"`
	BadJoinsRecent int    `json:"bad_joins_recent"`
}

// Snapshot returns the host's view.
func (s *Server) Snapshot() Info {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	inf := Info{Listen: s.Addr().String(), Locked: s.locked, Max: s.cfg.MaxPlayers, Uptime: now.Sub(s.start).Seconds()}
	inf.BadJoins = s.badTotal
	for _, t := range s.badJoins {
		if now.Sub(t) < 10*time.Minute {
			inf.BadJoinsRecent++
		}
	}
	for _, c := range s.sortedLocked() {
		ci := ClientInfo{ID: c.id, Name: c.name, Addr: c.addr.String(), Host: c.host,
			Joined: now.Sub(c.joined).Seconds(), LastSeen: now.Sub(c.lastSeen).Seconds(),
			Rx: c.rx, Tx: c.tx, Relay: c.relay, RelayKB: c.relayB / 1024, Dropped: c.dropped,
			Conflicts: c.conflicts}
		for _, m := range c.macs {
			ci.MACs = append(ci.MACs, m.String())
		}
		inf.Clients = append(inf.Clients, ci)
	}
	return inf
}

func (s *Server) sortedLocked() []*client {
	out := make([]*client, 0, len(s.clients))
	for _, c := range s.clients {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].id < out[j].id })
	return out
}

// ---- loops ----

func (s *Server) readLoop() {
	defer s.wg.Done()
	buf := make([]byte, proto.MaxDatagram+1)
	for {
		n, addr, err := s.conn.ReadFromUDP(buf)
		if err != nil {
			select {
			case <-s.done:
				return
			default:
			}
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				continue
			}
			// Windows reports ICMP port-unreachable as a read error; ignore.
			continue
		}
		if n > proto.MaxDatagram {
			continue
		}
		s.handle(buf[:n], addr)
	}
}

func (s *Server) tickLoop() {
	defer s.wg.Done()
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-s.done:
			return
		case now := <-t.C:
			s.tick(now)
		}
	}
}

func (s *Server) tick(now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.clients {
		if now.Sub(c.lastSeen) > clientTimeout {
			s.removeLocked(c, "timed out (no packets for 20s)")
		}
	}
	s.reasm.Expire(now)
	for n, t := range s.helloNonces {
		if now.Sub(t) > 2*helloMaxSkew {
			delete(s.helloNonces, n)
		}
	}
	for ip, t := range s.failRL {
		if now.Sub(t) > time.Minute {
			delete(s.failRL, ip)
		}
	}
	if len(s.helloRL) > 1024 {
		s.helloRL = map[string]*bucket{}
	}
	if s.dirty || now.Sub(s.lastRoster) >= rosterInterval {
		s.broadcastRosterLocked()
	}
	if now.Sub(s.lastStats) >= statsInterval {
		s.lastStats = now
		st := proto.ServerStats{Version: proto.AppVersion, Uptime: now.Sub(s.start).Seconds()}
		for _, c := range s.sortedLocked() {
			st.Clients = append(st.Clients, proto.ClientStat{ID: c.id, LastSeen: now.Sub(c.lastSeen).Seconds(),
				RxPkts: c.rx, TxPkts: c.tx, RelayPkts: c.relay, RelayKB: c.relayB / 1024, Dropped: c.dropped})
		}
		b := mustJSON(st)
		for _, c := range s.clients {
			s.sendLocked(c, proto.TServerStats, b)
		}
	}
}

// ---- packet handling ----

func (s *Server) handle(b []byte, addr *net.UDPAddr) {
	defer func() {
		if r := recover(); r != nil {
			s.cfg.Logf("error", fmt.Sprintf("recovered from panic handling packet from %s: %v", addr, r))
		}
	}()
	h, err := proto.ParseHeader(b)
	if err == proto.ErrVersion && h.Type == proto.THello {
		s.mu.Lock()
		s.authFailLocked(addr, proto.AuthFailVersion, len(b))
		s.mu.Unlock()
		return
	}
	if err != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case h.Type == proto.THello:
		s.handleHelloLocked(b, addr)
	case proto.IsSessionType(h.Type):
		c := s.clients[h.From]
		if c == nil || h.To != proto.ServerID {
			return
		}
		o, err := c.key.Open(b)
		if err != nil {
			c.dropped++
			return
		}
		if o.Counter == 0 || !c.win.Accept(o.Counter) {
			c.dropped++
			return
		}
		if !sameAddr(c.addr, addr) {
			s.cfg.Logf("info", fmt.Sprintf("%s moved from %s to %s", c.name, c.addr, addr))
			c.addr = addr
			c.host = s.cfg.IsHost(addr)
			s.dirty = true
		}
		c.lastSeen = time.Now()
		c.rx++
		if h.Type == proto.TRelay {
			s.relayLocked(c, o.Plain)
			return
		}
		msg, ok := s.reasm.Add(o)
		if !ok {
			return
		}
		s.dispatchLocked(c, h.Type, msg)
	}
}

func (s *Server) authFailLocked(addr *net.UDPAddr, reason byte, reqLen int) {
	if reqLen < 64 {
		return // never answer tiny packets (amplification guard)
	}
	ip := addr.IP.String()
	if t, ok := s.failRL[ip]; ok && time.Since(t) < 3*time.Second {
		return
	}
	s.failRL[ip] = time.Now()
	s.conn.WriteToUDP(proto.AuthFail(reason), addr)
	why := "wrong invite code"
	if reason == proto.AuthFailVersion {
		why = "incompatible xChaos version"
	}
	s.cfg.Logf("warn", fmt.Sprintf("Rejected join attempt from %s (%s)", ip, why))
}

func (s *Server) handleHelloLocked(b []byte, addr *net.UDPAddr) {
	ip := addr.IP.String()
	bk := s.helloRL[ip]
	if bk == nil {
		bk = &bucket{}
		s.helloRL[ip] = bk
	}
	if !bk.allow(5, 10) {
		return
	}
	o, err := s.authKey.Open(b)
	if err != nil {
		s.badTotal++
		s.badJoins = append(s.badJoins, time.Now())
		if len(s.badJoins) > 512 {
			s.badJoins = s.badJoins[len(s.badJoins)-256:]
		}
		s.authFailLocked(addr, proto.AuthFailBadCode, len(b))
		return
	}
	if _, seen := s.helloNonces[o.Nonce]; seen {
		return // replayed HELLO
	}
	var hello proto.Hello
	if json.Unmarshal(o.Plain, &hello) != nil || len(hello.Pub) != 32 {
		return
	}
	s.helloNonces[o.Nonce] = time.Now()

	if c := s.byPub[string(hello.Pub)]; c != nil {
		// Lost WELCOME: resend it, but only to the same address (a replayed
		// HELLO from elsewhere must not hijack the member's session).
		if sameAddr(c.addr, addr) && c.welcome != nil {
			s.conn.WriteToUDP(c.welcome, addr)
		}
		return
	}
	reject := func(msg string) {
		w := proto.Welcome{Error: msg, ClientPub: hello.Pub, Server: proto.AppVersion}
		if dg, err := s.authKey.SealRandom(proto.TWelcome, proto.ServerID, proto.AnonID, mustJSON(w)); err == nil {
			s.conn.WriteToUDP(dg, addr)
		}
		s.cfg.Logf("warn", fmt.Sprintf("Refused %q from %s: %s", proto.CleanName(hello.Name), ip, msg))
	}
	skew := time.Duration(proto.NowMS()-hello.TS) * time.Millisecond
	if skew > helloMaxSkew || skew < -helloMaxSkew {
		reject("Your computer's clock is off by more than 10 minutes. Fix the date/time and try again.")
		return
	}
	if hello.Proto != proto.Version {
		reject("Incompatible xChaos version")
		return
	}
	if s.locked {
		reject("The room owner has locked this room")
		return
	}
	if len(s.clients) >= s.cfg.MaxPlayers {
		reject(fmt.Sprintf("The room is full (%d players)", s.cfg.MaxPlayers))
		return
	}
	id, ok := s.allocIDLocked()
	if !ok {
		reject("Server out of player IDs")
		return
	}
	priv, err := proto.NewKeypair()
	if err != nil {
		return
	}
	shared, err := proto.DH(priv, hello.Pub)
	if err != nil {
		return
	}
	spub := priv.PublicKey().Bytes()
	key, err := proto.NewKey(proto.SessionKey(s.secret, shared, hello.Pub, spub))
	if err != nil {
		return
	}
	now := time.Now()
	c := &client{
		id: id, name: s.uniqueNameLocked(proto.CleanName(hello.Name)), pub: append([]byte(nil), hello.Pub...),
		addr: addr, key: key, joined: now, lastSeen: now, relayOnly: hello.RelayOnly,
		host: s.cfg.IsHost(addr), os: proto.CleanText(hello.OS, 24), app: proto.CleanText(hello.App, 16),
		locals: cleanLocals(hello.Locals),
	}
	w := proto.Welcome{ID: id, Pub: spub, ClientPub: hello.Pub, Session: s.session, Salt: s.salt,
		YourAddr: addr.String(), Host: c.host, Server: proto.AppVersion}
	dg, err := s.authKey.SealRandom(proto.TWelcome, proto.ServerID, id, mustJSON(w))
	if err != nil {
		return
	}
	c.welcome = dg
	s.clients[id] = c
	s.byPub[string(c.pub)] = c
	s.conn.WriteToUDP(dg, addr)
	s.dirty = true
	where := addr.String()
	if c.host {
		where = "this PC"
	}
	s.cfg.Logf("info", fmt.Sprintf("%s joined from %s (%s, xChaos %s)", c.name, where, c.os, c.app))
}

func (s *Server) allocIDLocked() (uint16, bool) {
	for i := 0; i < 65533; i++ {
		id := s.nextID
		s.nextID++
		if s.nextID == 0 || s.nextID == proto.AnonID {
			s.nextID = 1
		}
		if id != proto.ServerID && id != proto.AnonID && s.clients[id] == nil {
			return id, true
		}
	}
	return 0, false
}

func (s *Server) uniqueNameLocked(name string) string {
	taken := func(n string) bool {
		for _, c := range s.clients {
			if c.name == n {
				return true
			}
		}
		return false
	}
	if !taken(name) {
		return name
	}
	for i := 2; ; i++ {
		n := fmt.Sprintf("%s (%d)", name, i)
		if !taken(n) {
			return n
		}
	}
}

func (s *Server) dispatchLocked(c *client, typ byte, msg []byte) {
	switch typ {
	case proto.TKeepalive:
		if len(msg) <= 64 {
			s.sendLocked(c, proto.TKeepaliveAck, msg)
		}
	case proto.TReport:
		var r proto.Report
		if json.Unmarshal(msg, &r) != nil {
			return
		}
		proto.SanitizeReport(&r)
		s.bindMACsLocked(c, &r)
		c.report = mustJSON(r)
		out := make([]byte, 2+len(c.report))
		binary.BigEndian.PutUint16(out, c.id)
		copy(out[2:], c.report)
		for _, o := range s.clients {
			if o.id != c.id {
				s.sendLocked(o, proto.TPeerReport, out)
			}
		}
	case proto.TBye:
		s.removeLocked(c, "left")
	case proto.TAdmin:
		var a proto.Admin
		res := proto.AdminResult{OK: true}
		if json.Unmarshal(msg, &a) != nil || s.cfg.AdminKey == "" ||
			subtle.ConstantTimeCompare([]byte(a.Key), []byte(s.cfg.AdminKey)) != 1 {
			res = proto.AdminResult{Error: "not authorized"}
			s.cfg.Logf("warn", fmt.Sprintf("%s sent an admin command with a wrong admin key", c.name))
		} else {
			switch a.Action {
			case "lock", "unlock":
				s.locked = a.Action == "lock"
				s.dirty = true
			case "kick":
				if t := s.clients[a.ID]; t != nil && t != c {
					s.sendLocked(t, proto.TKicked, mustJSON(proto.Kicked{Reason: "Removed by the room owner"}))
					s.removeLocked(t, "kicked by "+c.name)
				} else {
					res = proto.AdminResult{Error: "no such player"}
				}
			default:
				res = proto.AdminResult{Error: "unknown action"}
			}
		}
		s.sendLocked(c, proto.TAdminResult, mustJSON(res))
	}
}

// bindMACsLocked binds the Xbox MACs a member reports to that member. A MAC
// already bound to someone else is refused and flagged as a conflict, so no
// member can claim another member's console.
func (s *Server) bindMACsLocked(c *client, r *proto.Report) {
	var macs []frame.MAC
	var conflicts []string
	for _, x := range r.Xboxes {
		m, err := frame.ParseMAC(x.MAC)
		if err != nil || !m.IsUnicastHost() {
			continue
		}
		if owner, ok := s.macOwner[m]; ok && owner != c.id {
			conflicts = append(conflicts, m.String())
			continue
		}
		macs = append(macs, m)
	}
	changed := len(macs) != len(c.macs) || len(conflicts) != len(c.conflicts)
	if !changed {
		for i := range macs {
			if macs[i] != c.macs[i] {
				changed = true
				break
			}
		}
	}
	if !changed {
		return
	}
	for _, old := range c.macs {
		if s.macOwner[old] == c.id {
			delete(s.macOwner, old)
		}
	}
	for _, m := range macs {
		s.macOwner[m] = c.id
	}
	for _, m := range conflicts {
		s.cfg.Logf("error", fmt.Sprintf("%s reported Xbox %s, which is already registered to another player (duplicate MAC)", c.name, m))
	}
	c.macs, c.conflicts = macs, conflicts
	s.broadcastRosterLocked() // let peers accept the new console right away
}

func (s *Server) relayLocked(c *client, inner []byte) {
	ih, err := proto.ParseHeader(inner)
	if err != nil || !proto.IsPeerType(ih.Type) || ih.From != c.id {
		c.dropped++
		return
	}
	t := s.clients[ih.To]
	if t == nil || t == c {
		return
	}
	if !c.bucket.allow(relayPPS, relayBurst) {
		c.dropped++
		return
	}
	c.relay++
	c.relayB += uint64(len(inner))
	dgs, err := t.key.Seal(proto.TRelayed, proto.ServerID, t.id, &s.ctr, inner, false)
	if err != nil {
		return
	}
	for _, d := range dgs {
		s.conn.WriteToUDP(d, t.addr)
		t.tx++
	}
}

func (s *Server) removeLocked(c *client, why string) {
	if s.clients[c.id] != c {
		return
	}
	delete(s.clients, c.id)
	delete(s.byPub, string(c.pub))
	for _, m := range c.macs {
		if s.macOwner[m] == c.id {
			delete(s.macOwner, m)
		}
	}
	s.dirty = true
	s.cfg.Logf("info", fmt.Sprintf("%s %s", c.name, why))
}

func (s *Server) broadcastRosterLocked() {
	s.dirty = false
	s.lastRoster = time.Now()
	ids := proto.RosterIDs{Session: s.session, Locked: s.locked, Max: s.cfg.MaxPlayers}
	var players [][]byte
	for _, c := range s.sortedLocked() {
		ids.IDs = append(ids.IDs, c.id)
		p := proto.Player{ID: c.id, Name: c.name, Pub: c.pub, Locals: c.locals, Host: c.host,
			RelayOnly: c.relayOnly, OS: c.os, App: c.app, Joined: c.joined.Unix(), Conflicts: c.conflicts}
		if !c.relayOnly && !c.host {
			p.Addr = c.addr.String()
		}
		for _, m := range c.macs {
			p.MACs = append(p.MACs, m.String())
		}
		players = append(players, mustJSON(p))
	}
	idb := mustJSON(ids)
	for _, c := range s.clients {
		s.sendLocked(c, proto.TRosterIDs, idb)
		for _, p := range players {
			s.sendLocked(c, proto.TPlayer, p)
		}
		// Replay the latest reports so new members see the mesh at once.
	}
}

func (s *Server) sendLocked(c *client, typ byte, payload []byte) {
	dgs, err := c.key.Seal(typ, proto.ServerID, c.id, &s.ctr, payload, true)
	if err != nil {
		return
	}
	for _, d := range dgs {
		s.conn.WriteToUDP(d, c.addr)
		c.tx++
	}
}

// ---- helpers ----

func sameAddr(a, b *net.UDPAddr) bool {
	return a != nil && b != nil && a.Port == b.Port && a.IP.Equal(b.IP)
}

// cleanLocals keeps only private IPv4 ip:port candidates.
func cleanLocals(in []string) []string {
	var out []string
	for _, l := range in {
		if len(out) >= 4 {
			break
		}
		host, ps, err := net.SplitHostPort(l)
		if err != nil {
			continue
		}
		ip := net.ParseIP(host).To4()
		p, err := strconv.Atoi(ps)
		if ip == nil || err != nil || p < 1 || p > 65535 || !isPrivate(ip) {
			continue
		}
		out = append(out, net.JoinHostPort(ip.String(), strconv.Itoa(p)))
	}
	return out
}

func isPrivate(ip net.IP) bool {
	return ip[0] == 10 || (ip[0] == 172 && ip[1]&0xf0 == 16) || (ip[0] == 192 && ip[1] == 168)
}

func mustJSON(v interface{}) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

// bucket is a token-bucket rate limiter.
type bucket struct {
	tokens float64
	last   time.Time
}

func (b *bucket) allow(rate, burst float64) bool {
	now := time.Now()
	if b.last.IsZero() {
		b.tokens = burst
	} else {
		b.tokens += now.Sub(b.last).Seconds() * rate
		if b.tokens > burst {
			b.tokens = burst
		}
	}
	b.last = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}
