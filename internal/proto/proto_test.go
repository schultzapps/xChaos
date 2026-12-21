package proto

import (
	"bytes"
	"crypto/rand"
	"strings"
	"testing"
)

func testKey(t *testing.T) *Key {
	b := make([]byte, 32)
	rand.Read(b)
	k, err := NewKey(b)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func TestSealOpenRoundTrip(t *testing.T) {
	k := testKey(t)
	var c Counter
	msg := []byte("hello system link")
	dgs, err := k.Seal(TFrame, 3, 7, &c, msg, true)
	if err != nil || len(dgs) != 1 {
		t.Fatalf("seal: %v %d", err, len(dgs))
	}
	o, err := k.Open(dgs[0])
	if err != nil {
		t.Fatal(err)
	}
	if o.From != 3 || o.To != 7 || o.Type != TFrame || !bytes.Equal(o.Plain, msg) || o.Counter != 1 {
		t.Fatalf("bad open: %+v", o)
	}
}

func TestTamperDetected(t *testing.T) {
	k := testKey(t)
	var c Counter
	dgs, _ := k.Seal(TFrame, 3, 7, &c, []byte("payload"), true)
	for i := range dgs[0] {
		b := append([]byte(nil), dgs[0]...)
		b[i] ^= 0x01
		if _, err := k.Open(b); err == nil {
			t.Fatalf("tamper at byte %d not detected", i)
		}
	}
	// Wrong key.
	if _, err := testKey(t).Open(dgs[0]); err == nil {
		t.Fatal("opened with wrong key")
	}
}

func TestNonceMustMatchSender(t *testing.T) {
	k := testKey(t)
	var c Counter
	dgs, _ := k.Seal(TFrame, 3, 7, &c, []byte("x"), true)
	// Re-sealing with a forged header is impossible without the key; a
	// header edit alone breaks the tag, covered above. Check the explicit
	// prefix check by building a datagram whose nonce names another sender.
	h := Header{Type: TFrame, From: 4, To: 7, FragCnt: 1}
	b := k.sealOne(h, counterNonce(3, 99), []byte("x"))
	if _, err := k.Open(b); err != ErrNonce {
		t.Fatalf("expected ErrNonce, got %v", err)
	}
	_ = dgs
}

func TestFragmentation(t *testing.T) {
	k := testKey(t)
	var c Counter
	msg := make([]byte, 5000)
	rand.Read(msg)
	dgs, err := k.Seal(TReport, 1, 0, &c, msg, true)
	if err != nil || len(dgs) != 5 {
		t.Fatalf("frag: %v %d", err, len(dgs))
	}
	r := NewReassembler()
	var out []byte
	// deliver out of order
	order := []int{4, 2, 0, 3, 1}
	for _, i := range order {
		if len(dgs[i]) > MaxChunk+Overhead {
			t.Fatalf("datagram too big: %d", len(dgs[i]))
		}
		o, err := k.Open(dgs[i])
		if err != nil {
			t.Fatal(err)
		}
		if m, ok := r.Add(o); ok {
			out = m
		}
	}
	if !bytes.Equal(out, msg) {
		t.Fatal("reassembly mismatch")
	}
}

func TestReplayWindow(t *testing.T) {
	var w ReplayWindow
	if w.Accept(0) {
		t.Fatal("accepted zero")
	}
	for i := uint64(1); i <= 100; i++ {
		if !w.Accept(i) {
			t.Fatalf("rejected fresh %d", i)
		}
	}
	if w.Accept(50) {
		t.Fatal("accepted replay")
	}
	// reordering within window
	if !w.Accept(200) || !w.Accept(150) || w.Accept(150) {
		t.Fatal("reorder handling")
	}
	// big jump clears, old packets rejected
	if !w.Accept(100000) {
		t.Fatal("jump")
	}
	if w.Accept(200) {
		t.Fatal("accepted too-old packet")
	}
	if !w.Accept(100000 - 100) {
		t.Fatal("rejected in-window packet after jump")
	}
}

func TestInviteCode(t *testing.T) {
	s, _ := NewSecret()
	code := FormatCode(s)
	got, err := ParseCode(code)
	if err != nil || !bytes.Equal(got, s) {
		t.Fatalf("parse %q: %v", code, err)
	}
	// lowercase, no dashes
	got, err = ParseCode(stringsLowerNoDash(code))
	if err != nil || !bytes.Equal(got, s) {
		t.Fatalf("relaxed parse: %v", err)
	}
	// Typos. The check character catches 31 in 32 of them, so test a fixed
	// code (a random one made this test fail 1 run in 32), and that typos
	// in general are caught at about that rate.
	fixed := FormatCode(bytes.Repeat([]byte{0x5a}, SecretLen))
	bad := []byte(fixed)
	bad[0] = 'A'
	if _, err := ParseCode(string(bad)); err != ErrCodeTypo {
		t.Fatalf("typo %s not detected: %v", bad, err)
	}
	missed, tries := 0, 0
	for i := 0; i < 26; i++ {
		for _, ch := range "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567" {
			typo := []byte(strings.ReplaceAll(fixed, "-", ""))
			if typo[i] == byte(ch) {
				continue
			}
			typo[i] = byte(ch)
			tries++
			if _, err := ParseCode(string(typo)); err == nil {
				missed++
			}
		}
	}
	if missed*10 > tries { // expected about 1 in 32
		t.Fatalf("%d of %d one-character typos went undetected", missed, tries)
	}
	inv, err := ParseInvite("xchaos://203.0.113.5:4000/" + code)
	if err != nil || inv.Host != "203.0.113.5" || inv.Port != 4000 {
		t.Fatalf("invite: %+v %v", inv, err)
	}
	inv, err = ParseInvite("example.com/" + code)
	if err != nil || inv.Port != DefaultPort {
		t.Fatalf("default port: %+v %v", inv, err)
	}
	if inv.Link() != "xchaos://example.com:34500/"+code {
		t.Fatalf("link: %s", inv.Link())
	}
}

func stringsLowerNoDash(s string) string {
	b := []byte{}
	for _, c := range []byte(s) {
		if c == '-' {
			continue
		}
		if c >= 'A' && c <= 'Z' {
			c += 32
		}
		b = append(b, c)
	}
	return string(b)
}

func TestKeyAgreement(t *testing.T) {
	a, _ := NewKeypair()
	b, _ := NewKeypair()
	salt := []byte("salt")
	sa, err := DH(a, b.PublicKey().Bytes())
	if err != nil {
		t.Fatal(err)
	}
	sb, _ := DH(b, a.PublicKey().Bytes())
	ka := PeerKey(salt, sa, a.PublicKey().Bytes(), b.PublicKey().Bytes())
	kb := PeerKey(salt, sb, b.PublicKey().Bytes(), a.PublicKey().Bytes())
	if !bytes.Equal(ka, kb) {
		t.Fatal("peer keys differ")
	}
	if _, err := DH(a, make([]byte, 32)); err == nil {
		t.Fatal("accepted low-order point")
	}
}

func TestCleanName(t *testing.T) {
	if got := CleanName(`<img src=x onerror="alert(1)">`); bytes.ContainsAny([]byte(got), `<>"'`) {
		t.Fatalf("unsafe name: %q", got)
	}
	if got := CleanName("   "); got != "Player" {
		t.Fatalf("empty name: %q", got)
	}
	if got := CleanName("ThisGamertagIsWayTooLongForXbox"); len([]rune(got)) > MaxNameLen {
		t.Fatalf("long name: %q", got)
	}
}

func FuzzOpen(f *testing.F) {
	k, _ := NewKey(make([]byte, 32))
	var c Counter
	dgs, _ := k.Seal(TFrame, 1, 2, &c, []byte("seed"), true)
	f.Add(dgs[0])
	f.Fuzz(func(t *testing.T, b []byte) {
		k.Open(b)
		ParseHeader(b)
	})
}
