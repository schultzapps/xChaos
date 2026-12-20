package frame

import "testing"

var (
	myXbox    = MAC{0x00, 0x50, 0xf2, 0x11, 0x11, 0x11}
	myPC      = MAC{0xa4, 0x83, 0xe7, 0x00, 0x00, 0x01}
	myRouter  = MAC{0x10, 0x20, 0x30, 0x40, 0x50, 0x60}
	theirXbox = MAC{0x7c, 0xed, 0x8d, 0x22, 0x22, 0x22}
	otherPeer = MAC{0x7c, 0xed, 0x8d, 0x33, 0x33, 0x33}
	sl        = SystemLinkIP
	bcastIP   = [4]byte{255, 255, 255, 255}
)

func ctx() IngressCtx {
	return IngressCtx{
		SenderOwns:  func(m MAC) bool { return m == theirXbox },
		IsLocalXbox: func(m MAC) bool { return m == myXbox },
		IsLocalDev:  func(m MAC) bool { return m == myPC || m == myRouter },
	}
}

func parse(t *testing.T, b []byte) *Frame {
	f, ok := Parse(b)
	if !ok {
		t.Fatal("parse failed")
	}
	return &f
}

func TestIngressAllowsSystemLink(t *testing.T) {
	p := DefaultPolicy()
	disc := BuildUDP(Broadcast, theirXbox, sl, bcastIP, 3074, 3074, make([]byte, 100))
	if r := p.Ingress(parse(t, disc), ctx()); r != OK {
		t.Fatalf("discovery broadcast rejected: %s", r)
	}
	uni := BuildUDP(myXbox, theirXbox, sl, sl, 3074, 3074, make([]byte, 300))
	if r := p.Ingress(parse(t, uni), ctx()); r != OK {
		t.Fatalf("unicast to my xbox rejected: %s", r)
	}
}

func TestIngressBlocksAttacks(t *testing.T) {
	p := DefaultPolicy()
	cases := []struct {
		name string
		b    []byte
		want Reason
	}{
		{"frame to my PC", BuildUDP(myPC, theirXbox, sl, sl, 3074, 3074, make([]byte, 50)), RDstNotXbox},
		{"frame to my router", BuildUDP(myRouter, theirXbox, sl, sl, 3074, 3074, make([]byte, 50)), RDstNotXbox},
		{"impersonate my router", BuildUDP(Broadcast, myRouter, sl, bcastIP, 3074, 3074, make([]byte, 50)), RSrcLocal},
		{"impersonate my xbox", BuildUDP(Broadcast, myXbox, sl, bcastIP, 3074, 3074, make([]byte, 50)), RSrcLocal},
		{"impersonate another player", BuildUDP(Broadcast, otherPeer, sl, bcastIP, 3074, 3074, make([]byte, 50)), RSrcNotBound},
		{"broadcast src", BuildUDP(Broadcast, Broadcast, sl, bcastIP, 3074, 3074, make([]byte, 50)), RSrcInvalid},
		{"ARP spoof gateway", BuildARP(Broadcast, theirXbox, 2, [4]byte{192, 168, 1, 1}, [4]byte{192, 168, 1, 1}), RARP},
		{"DHCP offer", BuildUDP(Broadcast, theirXbox, [4]byte{192, 168, 1, 1}, bcastIP, 67, 68, make([]byte, 300)), RPort},
		{"broadcast to other port from 3074", BuildUDP(Broadcast, theirXbox, sl, bcastIP, 3074, 137, make([]byte, 50)), RPort},
		{"unicast other port", BuildUDP(myXbox, theirXbox, sl, sl, 5000, 5001, make([]byte, 50)), RPort},
	}
	for _, c := range cases {
		if r := p.Ingress(parse(t, c.b), ctx()); r != c.want {
			t.Errorf("%s: got %q want %q", c.name, r, c.want)
		}
	}
	// IPv6 to my xbox
	v6 := BuildUDP(myXbox, theirXbox, sl, sl, 3074, 3074, make([]byte, 50))
	v6[12], v6[13] = 0x86, 0xdd
	f, _ := Parse(v6)
	if r := p.Ingress(&f, ctx()); r != RProtocol {
		t.Errorf("ipv6: %q", r)
	}
	// multicast destination (mDNS-like)
	mc := BuildUDP(MAC{0x01, 0x00, 0x5e, 0, 0, 0xfb}, theirXbox, sl, sl, 3074, 3074, make([]byte, 50))
	if r := p.Ingress(parse(t, mc), ctx()); r != RDstNotXbox {
		t.Errorf("multicast: %q", r)
	}
}

func TestEgress(t *testing.T) {
	p := DefaultPolicy()
	owner := func(m MAC) (uint16, bool) {
		if m == theirXbox {
			return 9, true
		}
		return 0, false
	}
	disc := BuildUDP(Broadcast, myXbox, sl, bcastIP, 3074, 3074, make([]byte, 100))
	if tgt, _, r := p.Egress(parse(t, disc), owner); tgt != ToAll || r != OK {
		t.Fatalf("discovery: %v %s", tgt, r)
	}
	uni := BuildUDP(theirXbox, myXbox, sl, sl, 3074, 3074, make([]byte, 100))
	if tgt, id, _ := p.Egress(parse(t, uni), owner); tgt != ToOne || id != 9 {
		t.Fatalf("unicast: %v %d", tgt, id)
	}
	// Xbox Live traffic to the router must stay home.
	live := BuildUDP(myRouter, myXbox, [4]byte{192, 168, 1, 50}, [4]byte{40, 1, 2, 3}, 3074, 3074, make([]byte, 100))
	if tgt, _, r := p.Egress(parse(t, live), owner); tgt != ToNobody || r != RUnknownDst {
		t.Fatalf("xbox live leaked: %v %s", tgt, r)
	}
	dhcp := BuildUDP(Broadcast, myXbox, [4]byte{}, bcastIP, 68, 67, make([]byte, 300))
	if tgt, _, _ := p.Egress(parse(t, dhcp), owner); tgt != ToNobody {
		t.Fatal("dhcp leaked")
	}
	arp := BuildARP(Broadcast, myXbox, 1, [4]byte{192, 168, 1, 50}, [4]byte{192, 168, 1, 1})
	if tgt, _, _ := p.Egress(parse(t, arp), owner); tgt != ToNobody {
		t.Fatal("arp leaked")
	}
}

func TestParseRobust(t *testing.T) {
	good := BuildUDP(Broadcast, myXbox, sl, bcastIP, 3074, 3074, make([]byte, 100))
	for i := 0; i <= len(good); i++ {
		Parse(good[:i]) // must not panic
	}
	f, ok := Parse(good)
	if !ok || !LooksLikeSystemLink(&f) || f.SrcPort != 3074 || IPString(f.SrcIP) != "0.0.0.1" {
		t.Fatalf("parse: %+v", f)
	}
	m, err := ParseMAC("00-50-F2-AA-bb-cc")
	if err != nil || m.String() != "00:50:f2:aa:bb:cc" {
		t.Fatal("ParseMAC", err)
	}
}

func FuzzParse(f *testing.F) {
	f.Add(BuildUDP(Broadcast, myXbox, sl, bcastIP, 3074, 3074, []byte("x")))
	f.Add(BuildARP(Broadcast, myXbox, 1, sl, sl))
	f.Fuzz(func(t *testing.T, b []byte) {
		fr, ok := Parse(b)
		if ok {
			p := DefaultPolicy()
			p.Ingress(&fr, ctx())
			p.Egress(&fr, func(MAC) (uint16, bool) { return 0, false })
			_ = fr.Summary()
		}
	})
}
