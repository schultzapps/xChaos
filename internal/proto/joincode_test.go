package proto

import (
	"bytes"
	"encoding/hex"
	"errors"
	"net"
	"strings"
	"testing"
	"time"
)

func TestPBKDF2Vectors(t *testing.T) {
	// Reference values from Python's hashlib.pbkdf2_hmac('sha256', ...).
	for _, v := range []struct {
		p, s string
		c    int
		want string
	}{
		{"password", "salt", 1, "120fb6cffcf8b32c43e7225256c4f837a86548c92ccc35480805987cb70be17b"},
		{"password", "salt", 2, "ae4d0c95af6b46d32d0adff928f06dd02a303f8ef3c251dfd6e2d85a95474c43"},
		{"password", "salt", 4096, "c5e478d59288c841aa530db6845c4c8d962893a001ce4e11a4963873aa98134a"},
		{"passwd", "salt", 1, "55ac046e56e3089fec1691c22544b605f94185216dde0465e68b9d57c20dacbc"},
	} {
		got := hex.EncodeToString(pbkdf2SHA256([]byte(v.p), []byte(v.s), v.c, 32))
		if got != v.want {
			t.Errorf("pbkdf2(%s,%s,%d) = %s", v.p, v.s, v.c, got)
		}
	}
}

func TestJoinCodeRoundTrip(t *testing.T) {
	for i := 0; i < 50; i++ {
		k, err := NewJoinKey()
		if err != nil {
			t.Fatal(err)
		}
		if k>>KeyBits != 0 {
			t.Fatal("key too big")
		}
		k2, err := ParseJoinKey(k.String())
		if err != nil || k2 != k {
			t.Fatalf("stored key round trip: %v %v", k2, err)
		}
		ip := net.IPv4(203, 0, 113, byte(i+1))
		for _, port := range []int{DefaultPort, 40000} {
			code, err := JoinCode(ip, port, k)
			if err != nil {
				t.Fatal(err)
			}
			if len(strings.Split(code, ":")[0]) != 19 {
				t.Fatalf("code %q should be 4 groups of 4", code)
			}
			inv, err := ParseInvite(code)
			if err != nil {
				t.Fatalf("%s: %v", code, err)
			}
			if inv.Host != ip.String() || inv.Port != port || !bytes.Equal(inv.Secret, k.Secret()) {
				t.Fatalf("%s parsed to %+v", code, inv)
			}
		}
	}
}

func TestJoinCodeTyping(t *testing.T) {
	k, _ := NewJoinKey()
	code, _ := JoinCode(net.IPv4(198, 51, 100, 7), DefaultPort, k)
	want, _ := ParseJoinCode(code)

	// How people actually type codes from a text message.
	sloppy := []string{
		strings.ToLower(code),
		strings.ReplaceAll(code, "-", ""),
		strings.ReplaceAll(code, "-", " "),
		"  " + code + "\n",
		strings.NewReplacer("0", "O", "1", "I").Replace(code),
		strings.NewReplacer("1", "l").Replace(strings.ToLower(code)),
	}
	for _, s := range sloppy {
		got, err := ParseInvite(s)
		if err != nil || got.Host != want.Host || !bytes.Equal(got.Secret, want.Secret) {
			t.Errorf("%q: %v", s, err)
		}
	}

	// A single wrong character is caught by the check bits almost always.
	caught, total := 0, 0
	raw := strings.ReplaceAll(code, "-", "")
	for i := 0; i < len(raw); i++ {
		for _, r := range crockford {
			if byte(r) == raw[i] {
				continue
			}
			typo := raw[:i] + string(r) + raw[i+1:]
			total++
			if _, err := ParseJoinCode(typo); errors.Is(err, ErrJoinTypo) || err != nil {
				caught++
			}
		}
	}
	if float64(caught)/float64(total) < 0.9 {
		t.Errorf("only %d/%d single-character typos caught", caught, total)
	}
	t.Logf("%d/%d single-character typos caught before connecting", caught, total)

	// Wrong lengths and junk give clear messages, not panics.
	for _, bad := range []string{"KQM4-XPA9", "KQM4-XPA9-FDRW-T3HX-ZZZZ", "KQM4-XPA9-FDRW-T3H!", code + ":99999", code + ":abc"} {
		if _, err := ParseJoinCode(bad); err == nil {
			t.Errorf("%q should fail", bad)
		}
	}
}

func TestFullLinkStillWorks(t *testing.T) {
	k, _ := NewJoinKey()
	link := Invite{Host: "myhouse.duckdns.org", Port: DefaultPort, Secret: k.Secret()}.Link()
	inv, err := ParseInvite(link)
	if err != nil || inv.Host != "myhouse.duckdns.org" || !bytes.Equal(inv.Secret, k.Secret()) {
		t.Fatalf("%s: %+v %v", link, inv, err)
	}
}

func TestKDFCost(t *testing.T) {
	k, _ := NewJoinKey()
	start := time.Now()
	k.Secret()
	d := time.Since(start)
	t.Logf("deriving a join secret took %v (once per join; also the cost of each guess)", d)
	start = time.Now()
	k.Secret()
	if time.Since(start) > 5*time.Millisecond {
		t.Error("second derivation should be cached")
	}
}

func FuzzParseJoinCode(f *testing.F) {
	f.Add("KQM4-XPA9-FDRW-T3HX")
	f.Add("kqm4xpa9fdrwt3hx:40000")
	f.Add("::::")
	f.Fuzz(func(t *testing.T, s string) {
		ParseInvite(s)
	})
}
