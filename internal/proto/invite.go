package proto

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"errors"
	"net"
	"strconv"
	"strings"
)

// DefaultPort is the default UDP port for a xChaos server.
const DefaultPort = 34500

// SecretLen is the session secret size: 128 bits, always random (full
// invite links) or derived from a random join-code key with PBKDF2 (see
// joincode.go). xChaos never accepts human-chosen passwords.
const SecretLen = 16

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// NewSecret returns a fresh random invite secret.
func NewSecret() ([]byte, error) {
	s := make([]byte, SecretLen)
	_, err := rand.Read(s)
	return s, err
}

func checkChar(secret []byte) byte {
	sum := sha256.Sum256(append([]byte("xchaos-check"), secret...))
	return "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567"[sum[0]%32]
}

// FormatCode renders a secret as a grouped code like ABCD-EFGH-...-XYZ1.
// The last character is a checksum so typos are caught before connecting.
func FormatCode(secret []byte) string {
	s := b32.EncodeToString(secret) + string(checkChar(secret))
	var parts []string
	for len(s) > 4 {
		parts = append(parts, s[:4])
		s = s[4:]
	}
	parts = append(parts, s)
	return strings.Join(parts, "-")
}

// ErrCodeTypo means the invite code's checksum does not match.
var ErrCodeTypo = errors.New("invite code has a typo (checksum mismatch)")

// ParseCode parses a grouped invite code.
func ParseCode(code string) ([]byte, error) {
	c := strings.ToUpper(strings.TrimSpace(code))
	c = strings.NewReplacer("-", "", " ", "", "_", "").Replace(c)
	// Common confusions in hand-typed codes.
	c = strings.NewReplacer("0", "O", "1", "I", "8", "B").Replace(c)
	if len(c) != 27 {
		return nil, errors.New("invite code should be 27 characters")
	}
	secret, err := b32.DecodeString(c[:26])
	if err != nil || len(secret) != SecretLen {
		return nil, errors.New("invite code contains invalid characters")
	}
	if checkChar(secret) != c[26] {
		return nil, ErrCodeTypo
	}
	return secret, nil
}

// Invite is a parsed invite link.
type Invite struct {
	Host   string // host or IP
	Port   int
	Secret []byte
}

// Addr returns host:port.
func (i Invite) Addr() string { return net.JoinHostPort(i.Host, strconv.Itoa(i.Port)) }

// Link renders the shareable invite link.
func (i Invite) Link() string {
	return "xchaos://" + i.Addr() + "/" + FormatCode(i.Secret)
}

// ParseInvite accepts "xchaos://host:port/CODE", "host:port/CODE" or
// "host CODE".
func ParseInvite(s string) (Invite, error) {
	var inv Invite
	s = strings.TrimSpace(s)
	if s == "" {
		return inv, errors.New("enter the join code the room owner sent you")
	}
	if LooksLikeJoinCode(s) {
		return ParseJoinCode(s)
	}
	s = strings.TrimPrefix(s, "xchaos://")
	var hostport, code string
	if i := strings.LastIndex(s, "/"); i >= 0 {
		hostport, code = s[:i], s[i+1:]
	} else if f := strings.Fields(s); len(f) == 2 {
		hostport, code = f[0], f[1]
	} else {
		return inv, errors.New("enter a join code like KQM4-XPA9-FDRW-T3HX, or a full link like xchaos://host:port/CODE")
	}
	host, port, err := SplitHostPortDefault(hostport, DefaultPort)
	if err != nil {
		return inv, err
	}
	secret, err := ParseCode(code)
	if err != nil {
		return inv, err
	}
	return Invite{Host: host, Port: port, Secret: secret}, nil
}

// SplitHostPortDefault splits host[:port], applying a default port.
func SplitHostPortDefault(hp string, def int) (string, int, error) {
	hp = strings.TrimSpace(hp)
	if hp == "" {
		return "", 0, errors.New("missing server address")
	}
	host, ps, err := net.SplitHostPort(hp)
	if err != nil {
		// no port given
		host, ps = strings.Trim(hp, "[]"), strconv.Itoa(def)
	}
	p, err := strconv.Atoi(ps)
	if err != nil || p < 1 || p > 65535 {
		return "", 0, errors.New("invalid port " + ps)
	}
	if host == "" || strings.ContainsAny(host, " /\\") {
		return "", 0, errors.New("invalid host")
	}
	return host, p, nil
}
