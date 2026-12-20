package proto

// Short join codes, made to be texted and typed by hand:
//
//	KQM4-XPA9-FDRW-T3HX        (host on the default port)
//	KQM4-XPA9-FDRW-T3HX:40000  (custom port)
//
// 16 Crockford base32 characters = 80 bits:
//
//	[ host IPv4: 32 ][ key: 43 ][ check: 5 ]
//
// The key is a random 43-bit secret. Because that is far smaller than the
// 128-bit secrets in full invite links, it is stretched with
// PBKDF2-HMAC-SHA256 (200,000 rounds) into the 128-bit session secret, so
// each guess costs an attacker the same work it costs a player to join
// once. Combined with the server's per-address join rate limit, online
// guessing is hopeless; offline guessing needs a captured join packet and
// years of GPU time. Hosts who want more can still share the full link.
//
// The check bits catch almost all typos before any network traffic. Input
// is case-insensitive, dashes/spaces are optional, and O/I/L/U are read as
// 0/1/1/V.

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"math/big"
	"net"
	"strconv"
	"strings"
	"sync"
)

const crockford = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

// KeyBits is the size of a join-code key.
const KeyBits = 43

// KDFRounds is the PBKDF2 work factor for join-code keys.
const KDFRounds = 200000

// JoinKey is the secret part of a join code.
type JoinKey uint64

// NewJoinKey returns a random key.
func NewJoinKey() (JoinKey, error) {
	n, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), KeyBits))
	if err != nil {
		return 0, err
	}
	return JoinKey(n.Uint64()), nil
}

// String is the stored form: 9 base32 characters.
func (k JoinKey) String() string { return encode32(uint64(k), 9) }

// ParseJoinKey reads the stored form.
func ParseJoinKey(s string) (JoinKey, error) {
	c := normalize(s)
	if len(c) != 9 {
		return 0, errors.New("join key should be 9 characters")
	}
	v, ok := decode32(c)
	if !ok || v>>KeyBits != 0 {
		return 0, errors.New("invalid join key")
	}
	return JoinKey(v), nil
}

var secretCache sync.Map // JoinKey -> []byte

// Secret derives the 128-bit session secret (cached: PBKDF2 is slow on
// purpose).
func (k JoinKey) Secret() []byte {
	if v, ok := secretCache.Load(k); ok {
		return append([]byte(nil), v.([]byte)...)
	}
	pw := make([]byte, 8)
	binary.BigEndian.PutUint64(pw, uint64(k))
	s := pbkdf2SHA256(append([]byte("xchaos/join/v1:"), pw...), []byte("xchaos-join-salt-v1"), KDFRounds, SecretLen)
	secretCache.Store(k, s)
	return append([]byte(nil), s...)
}

// JoinCode renders the code friends type. ip must be IPv4.
func JoinCode(ip net.IP, port int, k JoinKey) (string, error) {
	ip4 := ip.To4()
	if ip4 == nil {
		return "", errors.New("join codes need an IPv4 address")
	}
	v := new(big.Int).SetBytes(ip4)
	v.Lsh(v, KeyBits).Or(v, new(big.Int).SetUint64(uint64(k)))
	v.Lsh(v, 5).Or(v, big.NewInt(int64(joinCheck(ip4, k))))
	s := encode32Big(v, 16)
	code := s[0:4] + "-" + s[4:8] + "-" + s[8:12] + "-" + s[12:16]
	if port != DefaultPort {
		code += ":" + strconv.Itoa(port)
	}
	return code, nil
}

// LooksLikeJoinCode reports whether s is shaped like a join code (vs a
// link), so the right error message can be shown.
func LooksLikeJoinCode(s string) bool {
	s = strings.TrimSpace(s)
	if strings.Contains(s, "://") || strings.Contains(s, "/") || strings.Contains(s, ".") {
		return false
	}
	if i := strings.LastIndexByte(s, ':'); i >= 0 {
		s = s[:i]
	}
	n := len(normalize(s))
	return n >= 12 && n <= 20
}

// ErrJoinTypo means the code's check bits don't match.
var ErrJoinTypo = errors.New("that join code has a typo: check it against the text you were sent")

// ParseJoinCode reads a join code (with optional :port).
func ParseJoinCode(s string) (Invite, error) {
	s = strings.TrimSpace(s)
	port := DefaultPort
	if i := strings.LastIndexByte(s, ':'); i >= 0 {
		p, err := strconv.Atoi(strings.TrimSpace(s[i+1:]))
		if err != nil || p < 1 || p > 65535 {
			return Invite{}, errors.New("the number after ':' should be a port, like :40000")
		}
		port, s = p, s[:i]
	}
	c := normalize(s)
	if len(c) != 16 {
		return Invite{}, errors.New("a join code is 16 letters and numbers, like KQM4-XPA9-FDRW-T3HX (you entered " + strconv.Itoa(len(c)) + ")")
	}
	v, ok := decode32Big(c)
	if !ok {
		return Invite{}, errors.New("that join code contains characters that can't be in a code")
	}
	check := int(new(big.Int).And(v, big.NewInt(31)).Int64())
	v.Rsh(v, 5)
	k := JoinKey(new(big.Int).And(v, new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), KeyBits), big.NewInt(1))).Uint64())
	v.Rsh(v, KeyBits)
	ipb := v.FillBytes(make([]byte, 4))
	if joinCheck(ipb, k) != check {
		return Invite{}, ErrJoinTypo
	}
	ip := net.IP(ipb)
	if ip.IsUnspecified() || ip.IsLoopback() || ip.IsMulticast() {
		return Invite{}, errors.New("that join code doesn't contain a usable address")
	}
	return Invite{Host: ip.String(), Port: port, Secret: k.Secret()}, nil
}

func joinCheck(ip4 []byte, k JoinKey) int {
	b := make([]byte, 0, 32)
	b = append(b, "xchaos-join-check"...)
	b = append(b, ip4...)
	b = binary.BigEndian.AppendUint64(b, uint64(k))
	sum := sha256.Sum256(b)
	return int(sum[0] >> 3)
}

// normalize uppercases, drops separators and maps look-alike letters.
func normalize(s string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(s) {
		switch r {
		case '-', ' ', '_', '.', '\t':
			continue
		case 'O':
			r = '0'
		case 'I', 'L':
			r = '1'
		case 'U':
			r = 'V'
		}
		b.WriteRune(r)
	}
	return b.String()
}

func encode32(v uint64, n int) string {
	out := make([]byte, n)
	for i := n - 1; i >= 0; i-- {
		out[i] = crockford[v&31]
		v >>= 5
	}
	return string(out)
}

func decode32(s string) (uint64, bool) {
	var v uint64
	for i := 0; i < len(s); i++ {
		d := strings.IndexByte(crockford, s[i])
		if d < 0 {
			return 0, false
		}
		v = v<<5 | uint64(d)
	}
	return v, true
}

func encode32Big(v *big.Int, n int) string {
	v = new(big.Int).Set(v)
	out := make([]byte, n)
	m := big.NewInt(31)
	for i := n - 1; i >= 0; i-- {
		out[i] = crockford[new(big.Int).And(v, m).Int64()]
		v.Rsh(v, 5)
	}
	return string(out)
}

func decode32Big(s string) (*big.Int, bool) {
	v := new(big.Int)
	for i := 0; i < len(s); i++ {
		d := strings.IndexByte(crockford, s[i])
		if d < 0 {
			return nil, false
		}
		v.Lsh(v, 5).Or(v, big.NewInt(int64(d)))
	}
	return v, true
}

// pbkdf2SHA256 is PBKDF2 (RFC 8018) with HMAC-SHA256, for keyLen <= 32.
// (crypto/pbkdf2 needs Go 1.24; the legacy Windows build uses Go 1.20.)
func pbkdf2SHA256(password, salt []byte, rounds, keyLen int) []byte {
	prf := hmac.New(sha256.New, password)
	prf.Write(salt)
	prf.Write([]byte{0, 0, 0, 1})
	u := prf.Sum(nil)
	t := append([]byte(nil), u...)
	for i := 1; i < rounds; i++ {
		prf.Reset()
		prf.Write(u)
		u = prf.Sum(u[:0])
		for j := range t {
			t[j] ^= u[j]
		}
	}
	return t[:keyLen]
}
