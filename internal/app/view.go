package app

import (
	"fmt"
	"sort"
	"strings"

	"xchaos/internal/capture"
	"xchaos/internal/client"
	"xchaos/internal/frame"
	"xchaos/internal/proto"
	"xchaos/internal/server"
)

// View is everything the console renders.
type View struct {
	App      AppInfo            `json:"app"`
	Running  bool               `json:"running"`
	Status   Status             `json:"status"`
	Config   Config             `json:"config"`
	Invite   string             `json:"invite"`
	JoinCode string             `json:"join_code"`
	CodeWhy  string             `json:"join_code_why,omitempty"` // why there's no join code yet
	Reach    Reach              `json:"reach"`
	Players  []PlayerRow        `json:"players"`
	Matrix   Matrix             `json:"matrix"`
	Alerts   []Alert            `json:"alerts"`
	Peers    []client.PeerView  `json:"peers"`
	Xboxes   []proto.XboxReport `json:"xboxes"`
	Iface    capture.Iface      `json:"iface"`
	Capture  proto.CaptureState `json:"capture"`
	Counters client.Counters    `json:"counters"`
	Drops    proto.DropReport   `json:"drops"`
	Policy   frame.Policy       `json:"policy"`
	LocalDev int                `json:"local_devices"`
	Host     *server.Info       `json:"host,omitempty"`
	Events   []client.Event     `json:"events"`
	TraceOn  bool               `json:"trace_on"`
	Trace    []client.TraceItem `json:"trace,omitempty"`
}

// AppInfo identifies the build.
type AppInfo struct {
	Version   string `json:"version"`
	OS        string `json:"os"`
	Demo      bool   `json:"demo"`
	CanFixCap bool   `json:"can_fix_capture"`
	CfgPath   string `json:"config_path"`
	NeedNpcap bool   `json:"need_npcap,omitempty"` // Windows without Npcap: offer to install it
	NpcapStep string `json:"npcap_state,omitempty"`
	NpcapMsg  string `json:"npcap_msg,omitempty"`
	Installed bool   `json:"just_installed,omitempty"` // Windows: first run after installing
	CanUninst bool   `json:"can_uninstall,omitempty"`
}

// Status is the headline state shown in the status bar.
type Status struct {
	State      string  `json:"state"` // stopped, starting, joining, connected, reconnecting, rejected, kicked, error
	Message    string  `json:"message"`
	Mode       string  `json:"mode"`
	Server     string  `json:"server"`
	ServerRTT  float64 `json:"server_rtt"`
	ServerLoss float64 `json:"server_loss"`
	PublicAddr string  `json:"public_addr"`
	LocalPort  int     `json:"local_port"`
	// ConnectedFor is the time since the client last connected to the room
	// (a reconnect starts it again), in seconds.
	ConnectedFor float64 `json:"connected_for"`
	Players      int     `json:"players"`
	MaxPlayers   int     `json:"max_players"`
	Locked       bool    `json:"locked"`
	MyID         uint16  `json:"my_id"`
	Gamertag     string  `json:"gamertag"`
	IsHost       bool    `json:"is_host"`
	CanAdmin     bool    `json:"can_admin"`
}

// PlayerRow is one line of the player list.
type PlayerRow struct {
	ID        uint16   `json:"id"`
	Name      string   `json:"name"`
	Me        bool     `json:"me"`
	Host      bool     `json:"host"`
	Online    bool     `json:"online"`
	State     string   `json:"state"`
	OS        string   `json:"os"`
	App       string   `json:"app"`
	PCIP      string   `json:"pc_ip"`
	Adapter   string   `json:"adapter"`
	Wired     bool     `json:"wired"`
	Capture   string   `json:"capture"`
	CaptureEr string   `json:"capture_err"`
	XboxMACs  []string `json:"xbox_macs"`
	XboxIPs   []string `json:"xbox_ips"`
	SLIPs     []string `json:"sl_ips"`
	Vendor    string   `json:"vendor"`
	XboxSeen  float64  `json:"xbox_seen"`
	Path      string   `json:"path"`
	RTT       float64  `json:"rtt"`
	Loss      float64  `json:"loss"`
	SrvRTT    float64  `json:"srv_rtt"`
	IPClash   []string `json:"ip_clash"`  // conflicting IPs
	MACClash  []string `json:"mac_clash"` // conflicting MACs
	RelayOnly bool     `json:"relay_only"`
}

// Matrix is the everyone-to-everyone link grid.
type Matrix struct {
	IDs   []uint16         `json:"ids"`
	Names []string         `json:"names"`
	Cells map[string]*Cell `json:"cells"` // "from-to"
	// Hosts ranks every player as a candidate to host the match on their
	// Xbox, by how far the farthest other player would be from them.
	Hosts []HostPick `json:"hosts"`
}

// HostPick is one player's suitability as the in-game match host.
type HostPick struct {
	ID       uint16  `json:"id"`
	Name     string  `json:"name"`
	Worst    float64 `json:"worst"` // ms to the farthest player
	Avg      float64 `json:"avg"`
	Complete bool    `json:"complete"` // has a working link to everyone
}

// Cell is one player's view of a link to another.
type Cell struct {
	Path   string  `json:"path"`
	RTT    float64 `json:"rtt"`
	Jitter float64 `json:"jitter"`
	Loss   float64 `json:"loss"`
	Up     bool    `json:"up"`
}

// Alert is a detected problem with a suggested fix.
type Alert struct {
	Sev    string `json:"sev"` // error, warn, info
	Code   string `json:"code"`
	Title  string `json:"title"`
	Detail string `json:"detail"`
	Fix    string `json:"fix,omitempty"`
}

// View builds the console state.
func (a *App) View(withTrace bool) (v View) {
	defer a.npcapView(&v)
	cfg := a.Config()
	v = View{App: AppInfo{Version: proto.AppVersion, OS: OSName(), Demo: a.demo, CanFixCap: capture.CanFixPermissions(), CfgPath: a.cfgPath},
		Config: cfg, Invite: a.InviteLink(), Reach: a.Reach()}
	v.JoinCode, v.CodeWhy = a.JoinCode()
	v.Config.AdminKey = maskSecret(v.Config.AdminKey)
	a.mu.Lock()
	sess, lastErr := a.sess, a.lastErr
	appEvents := append([]client.Event(nil), a.events...)
	busy := a.busy
	a.mu.Unlock()

	v.Status = Status{State: "stopped", Message: "Client is stopped. Press Start to connect.", Mode: cfg.Mode, Gamertag: cfg.Gamertag}
	if busy {
		v.Status.State, v.Status.Message = "starting", "Starting..."
	}
	if lastErr != "" && sess == nil {
		v.Status.State, v.Status.Message = "error", lastErr
	}
	if sess == nil {
		v.Events = appEvents
		v.Alerts = a.stoppedAlerts(cfg)
		return v
	}
	v.Running = true
	s := sess.Engine.Snapshot(withTrace)
	v.Status = Status{State: s.State, Message: s.Message, Mode: cfg.Mode, Server: s.Server, ServerRTT: s.ServerRTT,
		ServerLoss: s.ServerLoss, PublicAddr: s.PublicAddr, LocalPort: s.LocalPort, ConnectedFor: s.ConnectedS,
		Players: len(s.Peers) + 1, MaxPlayers: s.MaxPlayers, Locked: s.Locked, MyID: s.MyID, Gamertag: s.Name,
		IsHost: sess.Server != nil, CanAdmin: sess.Server != nil || cfg.AdminKey != ""}
	if s.State != client.StateConnected {
		v.Status.Players = 0
	}
	v.Peers, v.Xboxes, v.Iface, v.Capture = s.Peers, s.Xboxes, s.Iface, s.Capture
	v.Counters, v.Drops, v.Policy, v.LocalDev = s.Counters, s.Drops, s.Policy, s.LocalDevs
	v.TraceOn, v.Trace = s.TraceOn, s.Trace
	if sess.Server != nil {
		inf := sess.Server.Snapshot()
		v.Host = &inf
	}
	v.Events = mergeEvents(appEvents, s.Events)
	v.Players = buildPlayers(&s)
	v.Matrix = buildMatrix(&s)
	v.Alerts = buildAlerts(&s, v.Players, sess.Server != nil, cfg)
	if v.Host != nil {
		for _, c := range v.Host.Clients {
			if !c.Host && isInternetAddr(c.Addr) {
				v.Reach.Outside = c.Name
				break
			}
		}
		v.Alerts = append(v.Alerts, hostAlerts(&s, cfg, v.Reach, v.Host, v.JoinCode, v.CodeWhy)...)
		sort.SliceStable(v.Alerts, func(i, j int) bool { return sevRank(v.Alerts[i].Sev) < sevRank(v.Alerts[j].Sev) })
	}
	return v
}

// npcapView adds the "Install Npcap" offer, which replaces the generic
// packet-capture alert while Npcap is missing.
func (a *App) npcapView(v *View) {
	a.mu.Lock()
	st := a.npcap
	v.App.Installed = a.inst.JustInstalled
	a.mu.Unlock()
	v.App.NpcapStep, v.App.NpcapMsg = st.State, st.Msg
	v.App.CanUninst = a.inst.CanUninstall
	if !a.NeedNpcap() {
		return
	}
	v.App.NeedNpcap = true
	kept := v.Alerts[:0]
	for _, al := range v.Alerts {
		if al.Code != "capture" {
			kept = append(kept, al)
		}
	}
	v.Alerts = append([]Alert{{Sev: "error", Code: "no-npcap", Title: "Install Npcap so xChaos can reach your Xbox",
		Detail: "On Windows, xChaos needs Npcap, the free packet driver Wireshark also uses. Its license doesn't allow bundling it with xChaos.",
		Fix:    "Click Install Npcap. xChaos downloads it from npcap.com, checks that Nmap Software signed it, and opens its installer. Click Yes if Windows asks, keep the default options and click Install."}},
		kept...)
}

// hostAlerts covers "can my friends reach me?" for the hosting player.
func hostAlerts(s *client.Snapshot, cfg Config, r Reach, inf *server.Info, code, codeWhy string) []Alert {
	al := []Alert{} // never nil: the console reads it as a list, and nil encodes as null
	add := func(sev, codeID, title, detail, fix string) {
		al = append(al, Alert{Sev: sev, Code: codeID, Title: title, Detail: detail, Fix: fix})
	}
	reached := r.Outside != ""
	if code == "" && codeWhy != "" {
		add("warn", "no-code", "Your join code isn't ready", codeWhy, "")
	}
	if !reached {
		switch {
		case r.NAT == "cgnat":
			add("error", "cgnat", "Friends probably can't connect to your room",
				"Your internet provider shares one internet address ("+r.External+") between several customers (this is called CGNAT), so connections from outside can't reach your PC.",
				"Easiest: let a friend create the room instead. Otherwise, ask your provider for a public IP address.")
		case r.NAT == "double-nat":
			add("warn", "double-nat", "There's a second router between you and the internet",
				"Your router's internet side has the address "+r.External+", which belongs to another router or modem, so the port has to be opened on that one too.",
				"Open the setup guide on the Room tab: it shows how to handle two routers.")
		case r.State == "failed":
			add("warn", "portmap-failed", "Your router didn't open the port automatically",
				r.Err, "Follow the step-by-step guide on the Room tab (about 5 minutes), or let a friend with an easier router create the room.")
		}
	}
	if len(s.Peers) == 0 && s.ConnectedS > 60 {
		add("info", "waiting", "Waiting for players to join",
			"Nobody has joined yet.",
			"Text your join code to your friends. If they're stuck on \"Connecting…\", open the setup guide on the Room tab.")
	}
	if inf != nil {
		switch n := inf.BadJoinsRecent; {
		case n >= 20:
			add("error", "guessing", "Someone may be guessing your join code",
				fmt.Sprintf("%d join attempts with a wrong code in the last 10 minutes.", n),
				"Lock the room on Overview › Players once everyone has joined, or press New join code on the Room tab and text the new one to your friends.")
		case n >= 3:
			add("info", "bad-joins", fmt.Sprintf("%d join attempts with a wrong code", n),
				"Probably a friend mistyped the join code.", "Ask them to check it against your text.")
		}
	}
	return al
}

func maskSecret(s string) string {
	if s == "" {
		return ""
	}
	return "••••••"
}

func mergeEvents(a, b []client.Event) []client.Event {
	out := append(append([]client.Event(nil), a...), b...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].T < out[j].T })
	if len(out) > 300 {
		out = out[len(out)-300:]
	}
	return out
}

func (a *App) stoppedAlerts(cfg Config) []Alert {
	al := []Alert{} // never nil: the console reads it as a list, and nil encodes as null
	if cfg.Gamertag == "" {
		al = append(al, Alert{Sev: "warn", Code: "no-gamertag", Title: "Set your gamertag",
			Detail: "Other players see this name in their player list.", Fix: "Open Settings and enter a gamertag."})
	}
	if cfg.Mode == "join" && cfg.Invite == "" {
		al = append(al, Alert{Sev: "info", Code: "no-invite", Title: "Enter a join code to join",
			Detail: "Ask the room owner to text you their join code and type it on the Room tab, or choose Create a room there."})
	}
	return al
}

func buildPlayers(s *client.Snapshot) []PlayerRow {
	me := PlayerRow{ID: s.MyID, Name: s.Name, Me: true, Host: s.IsHost, Online: s.State == client.StateConnected,
		State: s.State, OS: OSName(), App: proto.AppVersion, RelayOnly: s.RelayOnly, SrvRTT: s.ServerRTT, Path: "you"}
	fillFromReport(&me, &s.MyReport)
	rows := []PlayerRow{me}
	for _, p := range s.Peers {
		r := PlayerRow{ID: p.ID, Name: p.Name, Host: p.Host, OS: p.OS, App: p.App, Path: p.Path,
			RTT: p.RTT, Loss: p.Loss, RelayOnly: p.RelayOnly, XboxMACs: p.MACs, MACClash: p.Conflicts}
		r.Online = p.Report != nil && p.ReportAge < 10
		if p.Report != nil {
			macs := r.XboxMACs
			fillFromReport(&r, p.Report)
			if len(macs) > 0 {
				r.XboxMACs = macs // server-bound MACs are authoritative
			}
			r.SrvRTT = p.Report.SrvRTT
			r.State = p.Report.State
		}
		rows = append(rows, r)
	}
	// IP conflicts: the same Xbox IP used by two different players' consoles.
	// (0.0.0.1 is the shared System Link address of original Xbox games and
	// is expected to repeat.)
	byIP := map[string]map[int]bool{}
	note := func(ip string, row int) {
		if ip == "" || ip == "0.0.0.1" || ip == "0.0.0.0" {
			return
		}
		if byIP[ip] == nil {
			byIP[ip] = map[int]bool{}
		}
		byIP[ip][row] = true
	}
	for i, r := range rows {
		for _, ip := range r.XboxIPs {
			note(ip, i)
		}
		for _, ip := range r.SLIPs {
			note(ip, i)
		}
	}
	for ip, players := range byIP {
		if len(players) > 1 {
			for i := range players {
				rows[i].IPClash = append(rows[i].IPClash, ip)
			}
		}
	}
	// Duplicate MACs across players (beyond what the server already refused).
	byMAC := map[string]map[int]bool{}
	for i, r := range rows {
		for _, m := range r.XboxMACs {
			if byMAC[m] == nil {
				byMAC[m] = map[int]bool{}
			}
			byMAC[m][i] = true
		}
	}
	for m, ps := range byMAC {
		if len(ps) > 1 {
			for i := range ps {
				if !contains(rows[i].MACClash, m) {
					rows[i].MACClash = append(rows[i].MACClash, m)
				}
			}
		}
	}
	return rows
}

func fillFromReport(r *PlayerRow, rep *proto.Report) {
	r.PCIP, r.Adapter, r.Wired = rep.Iface.IP, rep.Iface.Desc, rep.Iface.Wired
	r.Capture, r.CaptureEr = rep.Capture.State, rep.Capture.Err
	r.XboxSeen = -1
	for _, x := range rep.Xboxes {
		r.XboxMACs = append(r.XboxMACs, x.MAC)
		for _, ip := range x.IPs {
			if !contains(r.XboxIPs, ip) {
				r.XboxIPs = append(r.XboxIPs, ip)
			}
		}
		if x.SLIP != "" && !contains(r.SLIPs, x.SLIP) {
			r.SLIPs = append(r.SLIPs, x.SLIP)
		}
		if r.Vendor == "" {
			r.Vendor = x.Vendor
		}
		if x.SeenAgo >= 0 && (r.XboxSeen < 0 || x.SeenAgo < r.XboxSeen) {
			r.XboxSeen = x.SeenAgo
		}
	}
}

func buildMatrix(s *client.Snapshot) Matrix {
	m := Matrix{Cells: map[string]*Cell{}}
	m.IDs = append(m.IDs, s.MyID)
	m.Names = append(m.Names, s.Name)
	for _, p := range s.Peers {
		m.IDs = append(m.IDs, p.ID)
		m.Names = append(m.Names, p.Name)
	}
	put := func(from uint16, l proto.LinkReport) {
		m.Cells[fmt.Sprintf("%d-%d", from, l.ID)] = &Cell{Path: l.Path, RTT: l.RTT, Jitter: l.Jitter, Loss: l.Loss, Up: l.Up}
	}
	for _, l := range s.MyReport.Links {
		put(s.MyID, l)
	}
	for _, p := range s.Peers {
		if p.Report != nil {
			for _, l := range p.Report.Links {
				put(p.ID, l)
			}
		}
	}
	m.Hosts = rankHosts(m)
	return m
}

// rankHosts scores each player as the match host. The game's host has no
// lag to itself; everyone else plays at their ping to the host, so the
// fairest host is the one whose farthest player is closest.
func rankHosts(m Matrix) []HostPick {
	if len(m.IDs) < 2 {
		return nil
	}
	rtt := func(a, b uint16) (float64, bool) {
		var sum float64
		n := 0
		for _, k := range []string{fmt.Sprintf("%d-%d", a, b), fmt.Sprintf("%d-%d", b, a)} {
			if c := m.Cells[k]; c != nil && c.Up && c.RTT > 0 {
				sum += c.RTT
				n++
			}
		}
		if n == 0 {
			return 0, false
		}
		return sum / float64(n), true
	}
	var out []HostPick
	for i, h := range m.IDs {
		pk := HostPick{ID: h, Name: m.Names[i], Complete: true}
		var sum float64
		n := 0
		for _, o := range m.IDs {
			if o == h {
				continue
			}
			r, ok := rtt(h, o)
			if !ok {
				pk.Complete = false
				continue
			}
			sum += r
			n++
			if r > pk.Worst {
				pk.Worst = r
			}
		}
		if n > 0 {
			pk.Avg = sum / float64(n)
		}
		out = append(out, pk)
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Complete != b.Complete {
			return a.Complete
		}
		if a.Worst != b.Worst {
			return a.Worst < b.Worst
		}
		return a.Avg < b.Avg
	})
	return out
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

func buildAlerts(s *client.Snapshot, rows []PlayerRow, hosting bool, cfg Config) []Alert {
	al := []Alert{} // never nil: the console reads it as a list, and nil encodes as null
	add := func(sev, code, title, detail, fix string) {
		al = append(al, Alert{Sev: sev, Code: code, Title: title, Detail: detail, Fix: fix})
	}
	switch s.State {
	case client.StateRejected:
		add("error", "rejected", "The server refused to let you join", s.Message,
			"Check the join code with the room owner. If they made a new one, type the new code on the Room tab and press Save & rejoin.")
	case client.StateKicked:
		add("error", "kicked", "You were removed from the room", s.Message, "Ask the room owner, then press Start to rejoin.")
	case client.StateJoining, client.StateReconnecting:
		if s.Message != "" && strings.Contains(s.Message, "No answer") {
			add("error", "no-server", "Can't reach the room", s.Message,
				"Make sure the room owner has pressed Start with Create a room chosen, that UDP port "+portOf(s.Server)+
					" is forwarded on their router to their PC, and that their join code is current (it changes if their internet address changes).")
		}
	}
	// Local capture.
	if s.Capture.State == "error" {
		add("error", "capture", "Packet capture isn't working on this PC", s.Capture.Err,
			"Without capture your Xbox can't see anyone (but you can still see connection diagnostics).")
	}
	if s.Capture.State == "ok" && !s.Iface.Wired {
		add("warn", "wifi", "Capturing on a "+kindName(s.Iface.Kind)+" adapter",
			"System Link needs your PC and Xbox wired to the same router/switch. Wi-Fi adapters usually can't put another device's packets on the network.",
			"Plug this PC into the router with Ethernet and select that adapter in Settings.")
	}
	connectedFor := s.ConnectedS
	if s.Capture.State == "ok" && len(s.Xboxes) == 0 && connectedFor > 15 {
		add("warn", "no-xbox", "No Xbox detected on your network yet",
			"xChaos detects your console from its System Link broadcasts.",
			"Turn on the Xbox and open the game's System Link screen. Make sure the Xbox and this PC are both wired to the same router or switch. You can also enter the Xbox's MAC address in Settings.")
	}
	for _, x := range s.Xboxes {
		if x.SeenAgo > 120 {
			add("info", "xbox-quiet", "Your Xbox "+x.MAC+" has been quiet for "+fmt.Sprintf("%.0f", x.SeenAgo/60)+" min",
				"That's normal outside the System Link screen.", "")
		}
	}
	// Conflicts (one alert per conflicting address).
	seenIP, seenMAC := map[string]bool{}, map[string]bool{}
	for _, r := range rows {
		for _, ip := range r.IPClash {
			if seenIP[ip] {
				continue
			}
			seenIP[ip] = true
			var who []string
			for _, o := range rows {
				if contains(o.IPClash, ip) {
					who = append(who, o.Name)
				}
			}
			add("error", "ip-conflict", "IP address conflict: "+ip,
				strings.Join(who, " and ")+" have Xboxes using "+ip+". Consoles on the shared System Link network must have different IP addresses.",
				"One of you should change the console's IP: set a DHCP reservation for the Xbox on your router (pick an unused address such as .150–.199), "+
					"or on the Xbox go to Settings › Network › Advanced settings › IP settings › Manual. Then restart the Xbox.")
		}
		for _, mac := range r.MACClash {
			if seenMAC[mac] {
				continue
			}
			seenMAC[mac] = true
			var who []string
			for _, o := range rows {
				if contains(o.MACClash, mac) || contains(o.XboxMACs, mac) {
					who = append(who, o.Name)
				}
			}
			add("error", "mac-conflict", "Duplicate Xbox MAC: "+mac,
				strings.Join(who, " and ")+" both report this console MAC. Only the first player to register it can use it.",
				"Check the Xbox MAC in each player's Settings. People on the same home network should run only one copy of xChaos.")
		}
	}
	for _, p := range s.Peers {
		if p.SameLAN {
			add("warn", "same-lan", "You and "+p.Name+" are on the same local network",
				p.Name+"'s Xbox shows up directly on your network, so its traffic is already shared locally.",
				"Only one person per home network should run xChaos.")
		}
	}
	// Remote players.
	for _, r := range rows {
		if r.Me {
			continue
		}
		if !r.Online {
			add("warn", "silent", r.Name+" isn't reporting", "No diagnostics from "+r.Name+" in the last 10 seconds.", "")
			continue
		}
		if r.Capture == "error" {
			add("error", "peer-capture", r.Name+"'s packet capture isn't working", r.CaptureEr, r.Name+" should check the Status and Settings pages in their xChaos.")
		} else if r.Capture == "ok" && !r.Wired {
			add("warn", "peer-wifi", r.Name+" is capturing on Wi-Fi", "Their Xbox probably won't see anyone.", r.Name+" should use a wired Ethernet adapter.")
		}
		if r.Capture == "ok" && len(r.XboxMACs) == 0 {
			add("warn", "peer-no-xbox", r.Name+": no Xbox detected", "Nothing from "+r.Name+"'s console yet.", r.Name+" should open the System Link screen and check that the Xbox is wired to the same router as their PC.")
		}
		if r.App != "" && r.App != proto.AppVersion {
			add("warn", "version", r.Name+" runs xChaos "+r.App, "You run "+proto.AppVersion+".", "Everyone should use the same version.")
		}
	}
	// Links.
	for _, p := range s.Peers {
		switch p.Path {
		case "down":
			add("error", "link-down", "No connection to "+p.Name, "Neither direct nor relayed pings are getting through.",
				"Check that "+p.Name+" is still running xChaos; a firewall on either PC may be blocking xChaos.")
		case "relay":
			add("info", "relayed", p.Name+": relayed through the room owner",
				fmt.Sprintf("A direct connection couldn't be made (strict NAT or firewall). Relay latency: %.0f ms.", p.RelayRTT),
				"Usually fine. For a direct path, allow xChaos through your firewall, or set a fixed Client UDP port in Settings and forward it on your router.")
		}
		if p.Path != "down" && p.Path != "connecting" {
			if p.RTT > 150 {
				add("warn", "latency", fmt.Sprintf("High ping to %s: %.0f ms", p.Name, p.RTT), "Above ~150 ms System Link games may lag or desync.", "")
			}
			if p.Loss >= 3 {
				add("warn", "loss", fmt.Sprintf("Packet loss to %s: %.0f%%", p.Name, p.Loss), "Lost packets cause rubber-banding and disconnects.",
					"Check for downloads/streaming on either network, and make sure both PCs are wired.")
			}
			if p.Jitter > 30 {
				add("warn", "jitter", fmt.Sprintf("Unstable ping to %s (jitter %.0f ms)", p.Name, p.Jitter), "", "")
			}
		}
		if p.DropSpoof > 0 {
			add("error", "spoof", fmt.Sprintf("Blocked %d spoofed %s from %s", p.DropSpoof, plural(p.DropSpoof, "frame"), p.Name),
				"Frames claimed to come from a device that isn't "+p.Name+"'s Xbox (last: "+p.LastDrop+"). xChaos blocked them; nothing reached your network.",
				"Could be two players with the same console MAC, or a problem on "+p.Name+"'s PC. If it keeps happening, the room owner can kick them and make a new join code.")
		} else if p.DropPolicy > 20 {
			add("info", "policy", fmt.Sprintf("Filtered %d non-System-Link frames from %s", p.DropPolicy, p.Name),
				"Last reason: "+p.LastDrop+". These were not allowed onto your network.", "")
		}
	}
	// Links between other players (from their reports).
	seen := map[string]bool{}
	for _, p := range s.Peers {
		if p.Report == nil {
			continue
		}
		for _, l := range p.Report.Links {
			if l.ID == s.MyID || l.Path != "down" {
				continue
			}
			other := ""
			for _, q := range s.Peers {
				if q.ID == l.ID {
					other = q.Name
				}
			}
			key := fmt.Sprint(minU(p.ID, l.ID), "-", maxU(p.ID, l.ID))
			if other != "" && !seen[key] {
				seen[key] = true
				add("warn", "mesh-down", p.Name+" can't reach "+other, "Those two players' consoles won't see each other.", "")
			}
		}
	}
	sort.SliceStable(al, func(i, j int) bool { return sevRank(al[i].Sev) < sevRank(al[j].Sev) })
	return al
}

func sevRank(s string) int {
	switch s {
	case "error":
		return 0
	case "warn":
		return 1
	}
	return 2
}

func kindName(k string) string {
	switch k {
	case "wifi":
		return "Wi-Fi"
	case "virtual":
		return "virtual"
	}
	return "non-Ethernet"
}

func portOf(hp string) string {
	if i := strings.LastIndex(hp, ":"); i >= 0 {
		return hp[i+1:]
	}
	return fmt.Sprint(proto.DefaultPort)
}

func firstIP(i capture.Iface) string {
	if len(i.IPs) > 0 {
		return i.IPs[0]
	}
	return "this PC"
}

func minU(a, b uint16) uint16 {
	if a < b {
		return a
	}
	return b
}

func maxU(a, b uint16) uint16 {
	if a > b {
		return a
	}
	return b
}

func plural(n uint64, word string) string {
	if n == 1 {
		return word
	}
	return word + "s"
}
