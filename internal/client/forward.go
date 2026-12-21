package client

import (
	"fmt"
	"time"

	"xchaos/internal/capture"
	"xchaos/internal/frame"
	"xchaos/internal/proto"
)

func (e *Engine) captureLoop() {
	defer e.wg.Done()
	errs := 0
	for {
		b, err := e.opts.Device.ReadFrame()
		if err == capture.ErrClosed {
			return
		}
		select {
		case <-e.stop:
			return
		default:
		}
		if err != nil {
			errs++
			e.mu.Lock()
			e.cnt.CaptureErrs++
			if errs == 1 || errs%100 == 0 {
				e.logLocked("error", "Packet capture error: "+err.Error())
			}
			if errs > 20 {
				e.opts.Capture = proto.CaptureState{State: "error", Err: err.Error(), Lib: e.opts.Capture.Lib}
			}
			e.mu.Unlock()
			time.Sleep(200 * time.Millisecond)
			continue
		}
		errs = 0
		if b != nil {
			e.onLocalFrame(b)
		}
	}
}

// seedLoop marks devices from the PC's ARP table (router, NAS, ...) as
// local, so a remote player can never impersonate them.
func (e *Engine) seedLoop() {
	defer e.wg.Done()
	t := time.NewTicker(60 * time.Second)
	defer t.Stop()
	for {
		macs := e.opts.SeedLocal()
		e.mu.Lock()
		for _, m := range macs {
			if _, isXbox := e.xboxes[m]; !isXbox && m.IsUnicastHost() {
				e.localDev.add(m)
			}
		}
		e.mu.Unlock()
		select {
		case <-e.stop:
			return
		case <-t.C:
		}
	}
}

// onLocalFrame handles a frame captured on the LAN (egress path).
func (e *Engine) onLocalFrame(b []byte) {
	f, ok := frame.Parse(b)
	if !ok {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.injected.has(frame.Hash(b)) {
		return // our own injected frame looped back by the driver
	}
	if owner, ok := e.remoteMACs[f.Src]; ok {
		e.noteSameLANLocked(owner, f.Src)
		return
	}
	x := e.xboxes[f.Src]
	if x == nil {
		// A device first seen sending something else (an Xbox ARPs and talks
		// to Xbox Live before anyone opens System Link) is promoted as soon as
		// it sends a System Link broadcast. Only devices on this LAN can do
		// that: frames from other players never reach this point.
		if e.opts.AutoDetect && !e.ignored[f.Src] && len(e.xboxes) < proto.MaxXboxes &&
			frame.LooksLikeSystemLink(&f) && f.Src != e.pcMAC {
			e.localDev.remove(f.Src)
			x = newXbox(f.Src, true)
			e.xboxes[f.Src] = x
			v := frame.Vendor(f.Src)
			if v == "" {
				v = "unknown maker"
			}
			e.logLocked("info", fmt.Sprintf("Detected an Xbox on your network: %s (%s), from its System Link broadcast", f.Src, v))
			e.reportSoon = true
		} else {
			e.localDev.add(f.Src)
			return
		}
	}
	x.observe(&f)
	if e.state != StateConnected {
		return
	}
	if !e.myMACs[f.Src] {
		// Other players accept this Xbox only once the server has told them
		// it is ours. Until our own roster entry lists it, they would block
		// its frames as spoofed, so wait: it rebroadcasts within moments.
		e.reportSoon = true
		return
	}
	tgt, id, reason := e.opts.Policy.Egress(&f, func(m frame.MAC) (uint16, bool) {
		o, ok := e.remoteMACs[m]
		return o, ok
	})
	if reason != frame.OK {
		x.dropOut++
		if reason != frame.RUnknownDst {
			e.drops.EgressPolicy++
		}
		e.traceLocked("out", "kept home: "+string(reason), "", &f)
		return
	}
	now := time.Now()
	var targets []*Peer
	switch tgt {
	case frame.ToAll:
		targets = e.sortedPeersLocked()
	case frame.ToOne:
		if p := e.peers[id]; p != nil {
			targets = []*Peer{p}
		}
	}
	if len(targets) == 0 {
		return
	}
	x.out++
	for _, p := range targets {
		e.sendPeerLocked(p, proto.TFrame, b, e.dataPathLocked(p, now))
		p.txFrames++
		p.txBytes += uint64(len(b))
		e.cnt.FramesOut++
		e.cnt.BytesOut += uint64(len(b))
	}
	peer := "all players"
	if len(targets) == 1 {
		peer = targets[0].Name
	}
	e.traceLocked("out", "sent", peer, &f)
}

// ingressLocked validates a frame from a remote player and injects it.
func (e *Engine) ingressLocked(p *Peer, b []byte, direct bool) {
	f, ok := frame.Parse(b)
	var r frame.Reason
	switch {
	case !ok:
		r = frame.RMalformed
	case !p.pkts.allow(1, ingressPPS, ingressBurst) || !p.bytesB.allow(float64(len(b)), ingressBPS, ingressBPS/4):
		r = frame.RRate
	default:
		r = e.opts.Policy.Ingress(&f, frame.IngressCtx{
			SenderOwns: func(m frame.MAC) bool { return p.macs[m] },
			IsLocalXbox: func(m frame.MAC) bool {
				_, ok := e.xboxes[m]
				return ok
			},
			IsLocalDev: func(m frame.MAC) bool { return m == e.pcMAC || e.localDev.has(m) },
		})
	}
	if r == frame.OK && e.opts.Device == nil {
		r = frame.RNoCapture
	}
	if r != frame.OK {
		switch {
		case r.IsSpoof():
			p.dropSpoof++
			e.drops.IngressSpoof++
		case r == frame.RRate:
			p.dropRate++
			e.drops.IngressRate++
		default:
			p.dropPolicy++
			e.drops.IngressPolicy++
		}
		p.lastDrop = string(r)
		if r != frame.RNoCapture && time.Since(p.lastDropLog) > 30*time.Second {
			p.lastDropLog = time.Now()
			sev := "warn"
			if r.IsSpoof() {
				sev = "error"
			}
			desc := "malformed frame"
			if ok {
				desc = fmt.Sprintf("%s → %s, %s", f.Src, f.Dst, f.Summary())
			}
			e.logLocked(sev, fmt.Sprintf("Security filter blocked a frame from %s (%s): %s", p.Name, r, desc))
		}
		if ok {
			e.traceLocked("in", "blocked: "+string(r), p.Name, &f)
		}
		return
	}
	e.injected.add(frame.Hash(b))
	if err := e.opts.Device.WriteFrame(b); err != nil {
		e.cnt.InjectErrors++
		if e.cnt.InjectErrors == 1 || e.cnt.InjectErrors%500 == 0 {
			e.logLocked("error", "Could not put a frame onto your network: "+err.Error())
		}
		return
	}
	p.rxFrames++
	p.rxBytes += uint64(len(b))
	e.cnt.FramesIn++
	e.cnt.BytesIn += uint64(len(b))
	if f.Dst.IsBroadcast() {
		for _, x := range e.xboxes {
			x.in++
		}
	} else if x := e.xboxes[f.Dst]; x != nil {
		x.in++
	}
	e.traceLocked("in", "delivered", p.Name, &f)
}

// noteSameLANLocked fires when a MAC registered to a remote player is seen
// natively on our LAN: either we share a network with them, or two players
// report the same MAC.
func (e *Engine) noteSameLANLocked(owner uint16, m frame.MAC) {
	if t, ok := e.sameLAN[owner]; ok && time.Since(t) < 60*time.Second {
		e.sameLAN[owner] = time.Now()
		return
	}
	e.sameLAN[owner] = time.Now()
	name := fmt.Sprint("player #", owner)
	if p := e.peers[owner]; p != nil {
		name = p.Name
	}
	e.logLocked("warn", fmt.Sprintf("%s's Xbox (%s) is visible directly on your local network. "+
		"You are on the same LAN as %s — only one of you should run xChaos there.", name, m, name))
}

func (x *xbox) observe(f *frame.Frame) {
	now := time.Now()
	x.lastSeen = now
	switch {
	case f.IsARP:
		if ip := f.ARPSenderIP; ip != ([4]byte{}) {
			x.addIP(frame.IPString(ip), now)
		}
	case f.IsIPv4:
		if f.HasPorts && (f.SrcPort == frame.SystemLinkPort || f.DstPort == frame.SystemLinkPort) && f.Dst.IsBroadcast() {
			x.slip = frame.IPString(f.SrcIP)
		}
		if f.SrcIP != ([4]byte{}) && f.SrcIP != frame.SystemLinkIP {
			x.addIP(frame.IPString(f.SrcIP), now)
		}
	}
}

func (x *xbox) addIP(ip string, now time.Time) {
	if _, ok := x.ips[ip]; !ok && len(x.ips) >= 8 {
		for k, t := range x.ips {
			if now.Sub(t) > 15*time.Minute {
				delete(x.ips, k)
			}
		}
		if len(x.ips) >= 8 {
			return
		}
	}
	x.ips[ip] = now
}

func (e *Engine) traceLocked(dir, action, peer string, f *frame.Frame) {
	if !e.traceOn {
		return
	}
	e.trace.add(TraceItem{T: proto.NowMS(), Dir: dir, Action: action, Peer: peer,
		Src: f.Src.String(), Dst: f.Dst.String(), Len: len(f.Raw), Summary: f.Summary()})
}

// InjectTestFrame sends a raw frame to a peer, bypassing this client's
// egress filter. It exists so the demo and tests can show that the
// RECEIVER's ingress filter blocks malicious frames. It is never called by
// the real app.
func (e *Engine) InjectTestFrame(peerID uint16, b []byte) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if p := e.peers[peerID]; p != nil {
		e.sendPeerLocked(p, proto.TFrame, b, e.dataPathLocked(p, time.Now()))
	}
}
