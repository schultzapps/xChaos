// Package proto defines xChaos's wire format and cryptography.
//
// Security model (see SECURITY.md for the full threat model):
//
//   - Every datagram except the plaintext AUTH_FAIL notice is sealed with
//     AES-256-GCM. The 12-byte header is authenticated as associated data.
//   - Joining requires the session's invite secret (128 random bits). HELLO
//     and WELCOME are sealed with a key derived from it.
//   - Client<->server traffic uses a per-client key from an X25519 exchange
//     mixed with the invite secret, so knowing the invite code alone is not
//     enough to read or forge another member's server traffic.
//   - Peer<->peer traffic uses a per-pair key from X25519 between the two
//     peers. A third member cannot read or forge frames between two others.
//   - Counter nonces plus a sliding replay window reject replayed packets.
//
// Only the Go standard library is used (no third-party crypto).
package proto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"sync/atomic"
)

// Wire constants.
const (
	Magic0  = 'X'
	Magic1  = 'C'
	Version = 1

	HeaderLen = 12
	NonceLen  = 12
	TagLen    = 16
	Overhead  = HeaderLen + NonceLen + TagLen

	// MaxChunk is the largest plaintext carried in one datagram. Larger
	// messages are fragmented. 1180 keeps datagrams under ~1250 bytes, which
	// survives PPPoE, VPNs and most odd MTUs without IP fragmentation.
	MaxChunk = 1180
	// MaxMessage bounds a reassembled message.
	MaxMessage = 16 * 1024
	// MaxFrags bounds the fragments per message.
	MaxFrags = 16
	// MaxDatagram is the largest datagram we accept.
	MaxDatagram = 2048
)

// Packet types.
const (
	TAuthFail byte = 0x01 // plaintext: server rejected a HELLO it could not open
	THello    byte = 0x10 // client->server, sealed with the invite key
	TWelcome  byte = 0x11 // server->client, sealed with the invite key

	TKeepalive    byte = 0x20
	TKeepaliveAck byte = 0x21
	TRosterIDs    byte = 0x22
	TPlayer       byte = 0x23
	TReport       byte = 0x24
	TPeerReport   byte = 0x25
	TRelay        byte = 0x26
	TRelayed      byte = 0x27
	TBye          byte = 0x28
	TKicked       byte = 0x29
	TServerStats  byte = 0x2A
	TAdmin        byte = 0x2B
	TAdminResult  byte = 0x2C

	TPing  byte = 0x40
	TPong  byte = 0x41
	TFrame byte = 0x42
)

// IsSessionType reports whether t travels on the client<->server key.
func IsSessionType(t byte) bool { return t >= 0x20 && t < 0x40 }

// IsPeerType reports whether t travels on a peer<->peer key.
func IsPeerType(t byte) bool { return t >= 0x40 && t < 0x50 }

// Reserved IDs.
const (
	ServerID uint16 = 0
	AnonID   uint16 = 0xFFFF
)

// Errors.
var (
	ErrShort    = errors.New("packet too short")
	ErrMagic    = errors.New("not a xchaos packet")
	ErrVersion  = errors.New("protocol version mismatch")
	ErrAuth     = errors.New("authentication failed")
	ErrNonce    = errors.New("bad nonce")
	ErrTooLarge = errors.New("message too large")
)

// Header is the authenticated cleartext header of every datagram.
type Header struct {
	Version byte
	Type    byte
	From    uint16
	To      uint16
	FragID  uint16
	FragIdx uint8
	FragCnt uint8
}

func (h Header) put(b []byte) {
	b[0], b[1], b[2], b[3] = Magic0, Magic1, Version, h.Type
	binary.BigEndian.PutUint16(b[4:], h.From)
	binary.BigEndian.PutUint16(b[6:], h.To)
	binary.BigEndian.PutUint16(b[8:], h.FragID)
	b[10], b[11] = h.FragIdx, h.FragCnt
}

// ParseHeader parses the cleartext header. It does not authenticate.
func ParseHeader(b []byte) (Header, error) {
	if len(b) < HeaderLen {
		return Header{}, ErrShort
	}
	if b[0] != Magic0 || b[1] != Magic1 {
		return Header{}, ErrMagic
	}
	h := Header{
		Version: b[2],
		Type:    b[3],
		From:    binary.BigEndian.Uint16(b[4:]),
		To:      binary.BigEndian.Uint16(b[6:]),
		FragID:  binary.BigEndian.Uint16(b[8:]),
		FragIdx: b[10],
		FragCnt: b[11],
	}
	if h.Version != Version {
		return h, ErrVersion
	}
	return h, nil
}

// Key is an AEAD key.
type Key struct{ aead cipher.AEAD }

// NewKey builds an AES-256-GCM key from 32 bytes.
func NewKey(k []byte) (*Key, error) {
	if len(k) != 32 {
		return nil, errors.New("key must be 32 bytes")
	}
	blk, err := aes.NewCipher(k)
	if err != nil {
		return nil, err
	}
	a, err := cipher.NewGCM(blk)
	if err != nil {
		return nil, err
	}
	return &Key{aead: a}, nil
}

// Counter produces unique counter nonces and fragment IDs for one sender.
// A sender uses one Counter for every key it holds; uniqueness per key
// follows because the counter never repeats within a process lifetime and
// keys are regenerated on every join.
type Counter struct {
	n    atomic.Uint64
	frag atomic.Uint32
}

func (c *Counter) next() uint64 { return c.n.Add(1) }

func counterNonce(from uint16, ctr uint64) [NonceLen]byte {
	var n [NonceLen]byte
	binary.BigEndian.PutUint16(n[0:], from)
	n[2], n[3] = 0x00, 0x01 // marks a counter nonce
	binary.BigEndian.PutUint64(n[4:], ctr)
	return n
}

func (k *Key) sealOne(h Header, nonce [NonceLen]byte, plain []byte) []byte {
	out := make([]byte, HeaderLen+NonceLen, HeaderLen+NonceLen+len(plain)+TagLen)
	h.put(out)
	copy(out[HeaderLen:], nonce[:])
	return k.aead.Seal(out, nonce[:], plain, out[:HeaderLen])
}

// Seal seals a message with counter nonces, fragmenting if needed.
// If allowFrag is false and the payload exceeds MaxChunk, it is still sent
// as one datagram (used for relay envelopes, which carry one datagram each).
func (k *Key) Seal(typ byte, from, to uint16, ctr *Counter, payload []byte, allowFrag bool) ([][]byte, error) {
	if len(payload) > MaxMessage {
		return nil, ErrTooLarge
	}
	if !allowFrag || len(payload) <= MaxChunk {
		h := Header{Type: typ, From: from, To: to, FragCnt: 1}
		return [][]byte{k.sealOne(h, counterNonce(from, ctr.next()), payload)}, nil
	}
	cnt := (len(payload) + MaxChunk - 1) / MaxChunk
	if cnt > MaxFrags {
		return nil, ErrTooLarge
	}
	fid := uint16(ctr.frag.Add(1))
	out := make([][]byte, 0, cnt)
	for i := 0; i < cnt; i++ {
		lo := i * MaxChunk
		hi := lo + MaxChunk
		if hi > len(payload) {
			hi = len(payload)
		}
		h := Header{Type: typ, From: from, To: to, FragID: fid, FragIdx: uint8(i), FragCnt: uint8(cnt)}
		out = append(out, k.sealOne(h, counterNonce(from, ctr.next()), payload[lo:hi]))
	}
	return out, nil
}

// SealRandom seals a single datagram with a random nonce. Used for HELLO and
// WELCOME, which are sent before a session (and its counters) exist.
func (k *Key) SealRandom(typ byte, from, to uint16, payload []byte) ([]byte, error) {
	if len(payload) > MaxChunk {
		return nil, ErrTooLarge
	}
	var n [NonceLen]byte
	if _, err := rand.Read(n[:]); err != nil {
		return nil, err
	}
	n[3] |= 0x80 // never collides with the counter-nonce marker
	return k.sealOne(Header{Type: typ, From: from, To: to, FragCnt: 1}, n, payload), nil
}

// Opened is a successfully authenticated datagram.
type Opened struct {
	Header
	Counter uint64         // 0 for random-nonce datagrams
	Nonce   [NonceLen]byte // raw nonce (used for HELLO replay cache)
	Plain   []byte
}

// Open authenticates and decrypts a datagram. For counter nonces it checks
// the nonce belongs to the header's sender; replay checks are the caller's
// job (via ReplayWindow) so a forged packet can never advance the window.
func (k *Key) Open(b []byte) (Opened, error) {
	var o Opened
	if len(b) > MaxDatagram {
		return o, ErrTooLarge
	}
	h, err := ParseHeader(b)
	if err != nil {
		return o, err
	}
	if len(b) < Overhead {
		return o, ErrShort
	}
	if h.FragCnt == 0 || h.FragCnt > MaxFrags || h.FragIdx >= h.FragCnt {
		return o, ErrShort
	}
	copy(o.Nonce[:], b[HeaderLen:HeaderLen+NonceLen])
	plain, err := k.aead.Open(nil, o.Nonce[:], b[HeaderLen+NonceLen:], b[:HeaderLen])
	if err != nil {
		return o, ErrAuth
	}
	o.Header = h
	o.Plain = plain
	if o.Nonce[2] == 0x00 && o.Nonce[3] == 0x01 {
		if binary.BigEndian.Uint16(o.Nonce[0:]) != h.From {
			return o, ErrNonce
		}
		o.Counter = binary.BigEndian.Uint64(o.Nonce[4:])
		if o.Counter == 0 {
			return o, ErrNonce
		}
	}
	return o, nil
}

// AuthFail builds the plaintext rejection notice. It is deliberately tiny
// (smaller than any HELLO) so it cannot be used for traffic amplification.
func AuthFail(reason byte) []byte {
	return []byte{Magic0, Magic1, Version, TAuthFail, reason}
}

// AuthFail reasons.
const (
	AuthFailBadCode byte = 1
	AuthFailVersion byte = 2
)

// ---- key derivation ----

func hkdf(secret, salt []byte, info ...[]byte) []byte {
	ext := hmac.New(sha256.New, salt)
	ext.Write(secret)
	prk := ext.Sum(nil)
	exp := hmac.New(sha256.New, prk)
	for _, i := range info {
		exp.Write(i)
	}
	exp.Write([]byte{1})
	return exp.Sum(nil)
}

var saltV1 = []byte("xchaos/v1")

// AuthKey derives the join key from the invite secret.
func AuthKey(secret []byte) []byte {
	return hkdf(secret, saltV1, []byte("join"))
}

// SessionKey derives a client<->server key.
func SessionKey(secret, shared, clientPub, serverPub []byte) []byte {
	return hkdf(shared, secret, []byte("client-server"), clientPub, serverPub)
}

// PeerKey derives the key shared by two peers. sessionSalt comes from the
// server's WELCOME so peer keys survive an invite-code rotation.
func PeerKey(sessionSalt, shared, pubA, pubB []byte) []byte {
	if string(pubA) > string(pubB) {
		pubA, pubB = pubB, pubA
	}
	return hkdf(shared, sessionSalt, []byte("peer"), pubA, pubB)
}

// NewKeypair returns a fresh X25519 key pair.
func NewKeypair() (*ecdh.PrivateKey, error) {
	return ecdh.X25519().GenerateKey(rand.Reader)
}

// DH computes the X25519 shared secret with a peer's public key.
func DH(priv *ecdh.PrivateKey, peerPub []byte) ([]byte, error) {
	pub, err := ecdh.X25519().NewPublicKey(peerPub)
	if err != nil {
		return nil, err
	}
	return priv.ECDH(pub) // rejects low-order points (all-zero output)
}

// ---- replay protection ----

const (
	replayWords = 32
	// ReplayWindowSize is how far behind the newest counter a packet may
	// arrive (reordering tolerance) before it is rejected.
	ReplayWindowSize = (replayWords - 1) * 64
)

// ReplayWindow is a sliding bitmap of seen counters (RFC 6479 style).
type ReplayWindow struct {
	max  uint64
	bits [replayWords]uint64
}

// Accept reports whether ctr is new, and records it. Call only after the
// packet authenticated.
func (w *ReplayWindow) Accept(ctr uint64) bool {
	if ctr == 0 {
		return false
	}
	if w.max >= ReplayWindowSize && ctr <= w.max-ReplayWindowSize {
		return false
	}
	idx := ctr / 64
	if ctr > w.max {
		cur := w.max / 64
		diff := idx - cur
		if diff > replayWords {
			diff = replayWords
		}
		for i := uint64(1); i <= diff; i++ {
			w.bits[(cur+i)%replayWords] = 0
		}
		w.max = ctr
	}
	bit := uint64(1) << (ctr % 64)
	word := &w.bits[idx%replayWords]
	if *word&bit != 0 {
		return false
	}
	*word |= bit
	return true
}
