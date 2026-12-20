package frame

// The security filter.
//
// EGRESS (your LAN -> tunnel). A frame leaves your house only if:
//   - its source MAC is one of YOUR Xboxes (pinned or auto-detected), and
//   - it is System Link traffic (UDP, or TCP if enabled, on an allowed port;
//     ARP only if explicitly enabled), and
//   - it is a broadcast, addressed to a known remote Xbox, or is System Link
//     addressed traffic (IP 0.0.0.1). Unicast to anything else (for example
//     your router, which is how Xbox Live traffic looks) never leaves.
//
// INGRESS (tunnel -> your LAN). A frame from player P is injected only if:
//   - its source MAC is a unicast MAC the server has bound to P (P cannot
//     impersonate another player's Xbox), and it is NOT a MAC that exists on
//     your own network (your Xbox, PC, router or any device seen locally).
//     This blocks switch-table poisoning and router impersonation.
//   - its destination is broadcast or YOUR Xbox. Frames aimed at your PC,
//     router, NAS or any other device are dropped.
//   - it is IPv4 System Link traffic on an allowed port. Broadcasts must be
//     UDP to an allowed destination port. No IPv6, no DHCP, no ARP (unless
//     enabled), no VLAN tags, no other EtherTypes.
//   - the sender stays under a packet-rate and bandwidth limit.

// Policy is the configurable part of the filter.
type Policy struct {
	Ports    []uint16 `json:"ports"`
	AllowTCP bool     `json:"allow_tcp"`
	AllowARP bool     `json:"allow_arp"`
}

// DefaultPolicy allows System Link (UDP/TCP 3074) only.
func DefaultPolicy() Policy {
	return Policy{Ports: []uint16{SystemLinkPort}, AllowTCP: true}
}

func (p Policy) portOK(port uint16) bool {
	for _, x := range p.Ports {
		if x == port {
			return true
		}
	}
	return false
}

// Reason explains a filter decision.
type Reason string

// Filter reasons. Spoof reasons indicate a peer sending frames it should not.
const (
	OK              Reason = ""
	RMalformed      Reason = "malformed"
	RVLAN           Reason = "vlan-tagged"
	RProtocol       Reason = "not-system-link"
	RPort           Reason = "port-not-allowed"
	RARP            Reason = "arp-disabled"
	RBroadcastProto Reason = "broadcast-not-udp"
	RDstNotXbox     Reason = "dst-not-your-xbox"
	RSrcInvalid     Reason = "src-invalid"
	RSrcNotBound    Reason = "src-not-their-xbox"
	RSrcLocal       Reason = "src-is-local-device"
	RRate           Reason = "rate-limit"
	RUnknownDst     Reason = "unknown-destination"
	RNoCapture      Reason = "capture-not-running"
)

// IsSpoof reports reasons that suggest impersonation.
func (r Reason) IsSpoof() bool {
	return r == RSrcInvalid || r == RSrcNotBound || r == RSrcLocal
}

// protoCheck applies the System Link protocol rules shared by both
// directions. unicastToXbox relaxes the port rule to "either port" and
// allows TCP and non-first fragments.
func (p Policy) protoCheck(f *Frame, broadcast bool) Reason {
	if f.VLAN {
		return RVLAN
	}
	if f.IsARP {
		if !p.AllowARP {
			return RARP
		}
		if f.ARPSenderMAC != f.Src {
			return RSrcInvalid
		}
		return OK
	}
	if !f.IsIPv4 {
		return RProtocol
	}
	switch f.Proto {
	case ProtoUDP:
	case ProtoTCP:
		if !p.AllowTCP {
			return RProtocol
		}
		if broadcast {
			return RBroadcastProto
		}
	default:
		return RProtocol
	}
	if !f.FirstFrag {
		// Later fragments carry no ports. Only allowed unicast.
		if broadcast {
			return RBroadcastProto
		}
		return OK
	}
	if !f.HasPorts {
		return RMalformed
	}
	if broadcast {
		if !p.portOK(f.DstPort) {
			return RPort
		}
		return OK
	}
	if !p.portOK(f.DstPort) && !p.portOK(f.SrcPort) {
		return RPort
	}
	return OK
}

// EgressTarget says where an outgoing frame goes.
type EgressTarget int

// Egress targets.
const (
	ToNobody EgressTarget = iota
	ToAll
	ToOne
)

// Egress decides whether a frame from a local Xbox leaves the house.
// remoteOwner returns the player owning a remote MAC (0, false if unknown).
func (p Policy) Egress(f *Frame, remoteOwner func(MAC) (uint16, bool)) (EgressTarget, uint16, Reason) {
	bcast := f.Dst.IsBroadcast()
	if f.Dst.IsMulticast() && !bcast {
		return ToNobody, 0, RProtocol // mDNS, SSDP, IPv6 ND...
	}
	if r := p.protoCheck(f, bcast); r != OK {
		return ToNobody, 0, r
	}
	if bcast {
		return ToAll, 0, OK
	}
	if id, ok := remoteOwner(f.Dst); ok {
		return ToOne, id, OK
	}
	// Unknown unicast. Flood only if it is System Link addressed; anything
	// else (e.g. Xbox Live traffic to your router) stays home.
	if f.IsIPv4 && (f.DstIP == SystemLinkIP || f.SrcIP == SystemLinkIP) {
		return ToAll, 0, OK
	}
	return ToNobody, 0, RUnknownDst
}

// IngressCtx is what the ingress filter needs to know about your LAN and
// the sending player.
type IngressCtx struct {
	SenderOwns  func(MAC) bool // MAC is bound to the sending player
	IsLocalXbox func(MAC) bool
	IsLocalDev  func(MAC) bool // any MAC seen natively on your LAN
}

// Ingress decides whether a frame from a remote player may be injected.
func (p Policy) Ingress(f *Frame, c IngressCtx) Reason {
	if len(f.Raw) < 42 || len(f.Raw) > 1514 {
		return RMalformed
	}
	if !f.Src.IsUnicastHost() {
		return RSrcInvalid
	}
	if c.IsLocalXbox(f.Src) || c.IsLocalDev(f.Src) {
		return RSrcLocal
	}
	if !c.SenderOwns(f.Src) {
		return RSrcNotBound
	}
	bcast := f.Dst.IsBroadcast()
	if !bcast && !c.IsLocalXbox(f.Dst) {
		return RDstNotXbox
	}
	return p.protoCheck(f, bcast)
}
