// Package frame parses Ethernet frames and implements xChaos's security
// filter: what may leave your LAN (egress) and what may be put onto it
// (ingress).
package frame

import (
	"encoding/binary"
	"errors"
	"fmt"
	"hash/fnv"
	"strconv"
	"strings"
)

// MAC is an Ethernet address.
type MAC [6]byte

// Broadcast is ff:ff:ff:ff:ff:ff.
var Broadcast = MAC{0xff, 0xff, 0xff, 0xff, 0xff, 0xff}

func (m MAC) String() string {
	return fmt.Sprintf("%02x:%02x:%02x:%02x:%02x:%02x", m[0], m[1], m[2], m[3], m[4], m[5])
}

// IsBroadcast reports ff:ff:ff:ff:ff:ff.
func (m MAC) IsBroadcast() bool { return m == Broadcast }

// IsMulticast reports a group address (includes broadcast).
func (m MAC) IsMulticast() bool { return m[0]&1 == 1 }

// IsZero reports 00:00:00:00:00:00.
func (m MAC) IsZero() bool { return m == MAC{} }

// IsUnicastHost reports a usable unicast host address.
func (m MAC) IsUnicastHost() bool { return !m.IsMulticast() && !m.IsZero() }

// ParseMAC parses aa:bb:cc:dd:ee:ff, aa-bb-..., or aabbccddeeff.
func ParseMAC(s string) (MAC, error) {
	var m MAC
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.NewReplacer(":", "", "-", "", ".", "", " ", "").Replace(s)
	if len(s) != 12 {
		return m, errors.New("MAC address should have 12 hex digits")
	}
	for i := 0; i < 6; i++ {
		v, err := strconv.ParseUint(s[i*2:i*2+2], 16, 8)
		if err != nil {
			return m, errors.New("MAC address has invalid hex digits")
		}
		m[i] = byte(v)
	}
	return m, nil
}

// EtherTypes.
const (
	EtherIPv4 = 0x0800
	EtherARP  = 0x0806
	EtherVLAN = 0x8100
	EtherIPv6 = 0x86DD
)

// IP protocols.
const (
	ProtoTCP = 6
	ProtoUDP = 17
)

// SystemLinkPort is the UDP port Xbox System Link uses.
const SystemLinkPort = 3074

// Frame is a parsed Ethernet frame. Only fields xChaos needs are decoded.
type Frame struct {
	Raw       []byte
	Dst, Src  MAC
	EtherType uint16
	VLAN      bool

	IsIPv4    bool
	SrcIP     [4]byte
	DstIP     [4]byte
	Proto     byte
	Fragment  bool // part of a fragmented datagram
	FirstFrag bool // offset 0 (carries the transport header)
	HasPorts  bool
	SrcPort   uint16
	DstPort   uint16

	IsARP        bool
	ARPOp        uint16
	ARPSenderMAC MAC
	ARPSenderIP  [4]byte
	ARPTargetIP  [4]byte
}

// Frame size limits (without FCS; with one VLAN tag).
const (
	MinFrame = 14
	MaxFrame = 1518
)

// Parse decodes b. It never panics on malformed input.
func Parse(b []byte) (Frame, bool) {
	f := Frame{Raw: b}
	if len(b) < MinFrame || len(b) > MaxFrame {
		return f, false
	}
	copy(f.Dst[:], b[0:6])
	copy(f.Src[:], b[6:12])
	off := 12
	et := binary.BigEndian.Uint16(b[off:])
	off += 2
	if et == EtherVLAN {
		if len(b) < off+4 {
			return f, false
		}
		f.VLAN = true
		et = binary.BigEndian.Uint16(b[off+2:])
		off += 4
	}
	f.EtherType = et
	p := b[off:]
	switch et {
	case EtherIPv4:
		if len(p) < 20 || p[0]>>4 != 4 {
			return f, false
		}
		ihl := int(p[0]&0x0f) * 4
		total := int(binary.BigEndian.Uint16(p[2:]))
		if ihl < 20 || total < ihl || len(p) < ihl {
			return f, false
		}
		if total < len(p) {
			p = p[:total] // drop Ethernet padding
		}
		f.IsIPv4 = true
		ff := binary.BigEndian.Uint16(p[6:])
		mf := ff&0x2000 != 0
		fragOff := ff & 0x1fff
		f.Fragment = mf || fragOff != 0
		f.FirstFrag = fragOff == 0
		f.Proto = p[9]
		copy(f.SrcIP[:], p[12:16])
		copy(f.DstIP[:], p[16:20])
		t := p[ihl:]
		if f.FirstFrag && (f.Proto == ProtoUDP || f.Proto == ProtoTCP) && len(t) >= 4 {
			f.HasPorts = true
			f.SrcPort = binary.BigEndian.Uint16(t[0:])
			f.DstPort = binary.BigEndian.Uint16(t[2:])
		}
	case EtherARP:
		if len(p) < 28 {
			return f, false
		}
		// Ethernet/IPv4 ARP only.
		if binary.BigEndian.Uint16(p[0:]) != 1 || binary.BigEndian.Uint16(p[2:]) != EtherIPv4 || p[4] != 6 || p[5] != 4 {
			return f, false
		}
		f.IsARP = true
		f.ARPOp = binary.BigEndian.Uint16(p[6:])
		copy(f.ARPSenderMAC[:], p[8:14])
		copy(f.ARPSenderIP[:], p[14:18])
		copy(f.ARPTargetIP[:], p[24:28])
	}
	return f, true
}

// IPString formats an IPv4 address.
func IPString(ip [4]byte) string {
	return fmt.Sprintf("%d.%d.%d.%d", ip[0], ip[1], ip[2], ip[3])
}

// SystemLinkIP is 0.0.0.1, the source address original Xbox and Xbox 360
// System Link packets carry.
var SystemLinkIP = [4]byte{0, 0, 0, 1}

// LooksLikeSystemLink reports a System Link discovery broadcast, which is how
// xChaos auto-detects the local console.
func LooksLikeSystemLink(f *Frame) bool {
	return f.Dst.IsBroadcast() && f.IsIPv4 && f.Proto == ProtoUDP && f.HasPorts &&
		(f.DstPort == SystemLinkPort || f.SrcPort == SystemLinkPort)
}

// Summary is a one-line description for the packet trace.
func (f *Frame) Summary() string {
	switch {
	case f.IsARP:
		op := "who-has"
		if f.ARPOp == 2 {
			op = "is-at"
		}
		return fmt.Sprintf("ARP %s %s (from %s)", op, IPString(f.ARPTargetIP), IPString(f.ARPSenderIP))
	case f.IsIPv4:
		proto := strconv.Itoa(int(f.Proto))
		switch f.Proto {
		case ProtoUDP:
			proto = "UDP"
		case ProtoTCP:
			proto = "TCP"
		}
		s := fmt.Sprintf("%s %s", proto, IPString(f.SrcIP))
		if f.HasPorts {
			s += ":" + strconv.Itoa(int(f.SrcPort))
		}
		s += " > " + IPString(f.DstIP)
		if f.HasPorts {
			s += ":" + strconv.Itoa(int(f.DstPort))
		}
		if f.Fragment {
			s += " (fragment)"
		}
		return s
	case f.EtherType == EtherIPv6:
		return "IPv6"
	default:
		return fmt.Sprintf("ethertype 0x%04x", f.EtherType)
	}
}

// Hash identifies a frame's exact bytes (used to recognise our own
// injected frames if the capture driver loops them back).
func Hash(b []byte) uint64 {
	h := fnv.New64a()
	h.Write(b)
	return h.Sum64()
}
