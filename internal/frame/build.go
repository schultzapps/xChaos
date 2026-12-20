package frame

import "encoding/binary"

// BuildUDP builds an Ethernet/IPv4/UDP frame. Used by the simulator and
// tests; the real tunnel never builds frames, it only forwards them.
func BuildUDP(dst, src MAC, srcIP, dstIP [4]byte, sport, dport uint16, payload []byte) []byte {
	ipLen := 20 + 8 + len(payload)
	b := make([]byte, 14+ipLen)
	copy(b[0:], dst[:])
	copy(b[6:], src[:])
	binary.BigEndian.PutUint16(b[12:], EtherIPv4)
	ip := b[14:]
	ip[0] = 0x45
	binary.BigEndian.PutUint16(ip[2:], uint16(ipLen))
	ip[8] = 64
	ip[9] = ProtoUDP
	copy(ip[12:], srcIP[:])
	copy(ip[16:], dstIP[:])
	binary.BigEndian.PutUint16(ip[10:], ipChecksum(ip[:20]))
	u := ip[20:]
	binary.BigEndian.PutUint16(u[0:], sport)
	binary.BigEndian.PutUint16(u[2:], dport)
	binary.BigEndian.PutUint16(u[4:], uint16(8+len(payload)))
	copy(u[8:], payload)
	return b
}

// BuildARP builds an Ethernet ARP frame.
func BuildARP(dst, src MAC, op uint16, senderIP, targetIP [4]byte) []byte {
	b := make([]byte, 42)
	copy(b[0:], dst[:])
	copy(b[6:], src[:])
	binary.BigEndian.PutUint16(b[12:], EtherARP)
	a := b[14:]
	binary.BigEndian.PutUint16(a[0:], 1)
	binary.BigEndian.PutUint16(a[2:], EtherIPv4)
	a[4], a[5] = 6, 4
	binary.BigEndian.PutUint16(a[6:], op)
	copy(a[8:], src[:])
	copy(a[14:], senderIP[:])
	copy(a[24:], targetIP[:])
	return b
}

func ipChecksum(h []byte) uint16 {
	var s uint32
	for i := 0; i+1 < len(h); i += 2 {
		if i == 10 {
			continue
		}
		s += uint32(binary.BigEndian.Uint16(h[i:]))
	}
	for s>>16 != 0 {
		s = (s & 0xffff) + s>>16
	}
	return ^uint16(s)
}

// Vendor returns a hint about who made a device, from its MAC prefix.
// It is only a hint shown in the console; nothing is allowed or blocked
// based on it.
func Vendor(m MAC) string {
	switch [3]byte{m[0], m[1], m[2]} {
	case [3]byte{0x00, 0x50, 0xf2}:
		return "Original Xbox"
	case [3]byte{0x00, 0x15, 0x5d}:
		return "Hyper-V virtual adapter"
	}
	if m[0]&0x02 != 0 {
		return "Randomized/locally administered"
	}
	if _, ok := microsoftOUIs[[3]byte{m[0], m[1], m[2]}]; ok {
		return "Microsoft (Xbox)"
	}
	return ""
}

// A few Microsoft prefixes seen on Xbox 360 / One / Series consoles. Not
// exhaustive: an unknown prefix does not mean it isn't an Xbox.
var microsoftOUIs = map[[3]byte]struct{}{
	{0x00, 0x0d, 0x3a}: {}, {0x00, 0x12, 0x5a}: {}, {0x00, 0x17, 0xfa}: {},
	{0x00, 0x1d, 0xd8}: {}, {0x00, 0x22, 0x48}: {}, {0x00, 0x25, 0xae}: {},
	{0x28, 0x18, 0x78}: {}, {0x30, 0x59, 0xb7}: {}, {0x60, 0x45, 0xbd}: {},
	{0x7c, 0xed, 0x8d}: {}, {0x98, 0x5f, 0xd3}: {},
}
