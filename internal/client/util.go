package client

import (
	"net"
	"sort"
	"time"

	"xchaos/internal/frame"
)

// Event is a console log line.
type Event struct {
	T   int64  `json:"t"` // unix ms
	Sev string `json:"sev"`
	Msg string `json:"msg"`
}

// TraceItem is one forwarded or dropped frame in the packet trace.
type TraceItem struct {
	T       int64  `json:"t"`
	Dir     string `json:"dir"` // out, in
	Action  string `json:"action"`
	Peer    string `json:"peer"`
	Src     string `json:"src"`
	Dst     string `json:"dst"`
	Len     int    `json:"len"`
	Summary string `json:"summary"`
}

type ring[T any] struct {
	items []T
	next  int
	full  bool
}

func newRing[T any](n int) *ring[T] { return &ring[T]{items: make([]T, n)} }

func (r *ring[T]) add(v T) {
	r.items[r.next] = v
	r.next++
	if r.next == len(r.items) {
		r.next, r.full = 0, true
	}
}

// last returns up to n most recent items, oldest first.
func (r *ring[T]) last(n int) []T {
	var all []T
	if r.full {
		all = append(all, r.items[r.next:]...)
	}
	all = append(all, r.items[:r.next]...)
	if len(all) > n {
		all = all[len(all)-n:]
	}
	return all
}

func (r *ring[T]) clear() { r.next, r.full = 0, false }

// macSet is a bounded set of recently seen MACs.
type macSet struct {
	m   map[frame.MAC]time.Time
	max int
}

func newMACSet(max int) *macSet { return &macSet{m: map[frame.MAC]time.Time{}, max: max} }

func (s *macSet) add(m frame.MAC) {
	if _, ok := s.m[m]; !ok && len(s.m) >= s.max {
		var oldest frame.MAC
		var ot time.Time
		for k, t := range s.m {
			if ot.IsZero() || t.Before(ot) {
				oldest, ot = k, t
			}
		}
		delete(s.m, oldest)
	}
	s.m[m] = time.Now()
}

func (s *macSet) has(m frame.MAC) bool { _, ok := s.m[m]; return ok }

func (s *macSet) remove(m frame.MAC) { delete(s.m, m) }

// hashSet remembers frame hashes for a short time.
type hashSet struct{ m map[uint64]time.Time }

func (h *hashSet) add(x uint64) {
	if h.m == nil {
		h.m = map[uint64]time.Time{}
	}
	h.m[x] = time.Now()
}

func (h *hashSet) has(x uint64) bool { _, ok := h.m[x]; return ok }

func (h *hashSet) expire(now time.Time, ttl time.Duration) {
	for k, t := range h.m {
		if now.Sub(t) > ttl {
			delete(h.m, k)
		}
	}
}

// bucket is a token-bucket rate limiter.
type bucket struct {
	tokens float64
	last   time.Time
}

func (b *bucket) allow(n, rate, burst float64) bool {
	now := time.Now()
	if b.last.IsZero() {
		b.tokens = burst
	} else {
		b.tokens += now.Sub(b.last).Seconds() * rate
		if b.tokens > burst {
			b.tokens = burst
		}
	}
	b.last = now
	if b.tokens < n {
		return false
	}
	b.tokens -= n
	return true
}

// pathStats tracks ping results on one path to a peer.
type pathStats struct {
	pending  map[uint32]time.Time
	results  [30]bool
	nres     int
	ires     int
	rtt      float64 // ms, smoothed
	last     float64
	jitter   float64
	has      bool
	lastPong time.Time
	hist     []float64
}

func newPathStats() *pathStats { return &pathStats{pending: map[uint32]time.Time{}} }

func (s *pathStats) sent(seq uint32, t time.Time) { s.pending[seq] = t }

func (s *pathStats) record(ok bool) {
	s.results[s.ires] = ok
	s.ires = (s.ires + 1) % len(s.results)
	if s.nres < len(s.results) {
		s.nres++
	}
}

// got records a pong. It returns false for unknown or duplicate sequence
// numbers.
func (s *pathStats) got(seq uint32, rtt time.Duration, now time.Time) bool {
	if _, ok := s.pending[seq]; !ok {
		return false
	}
	delete(s.pending, seq)
	s.record(true)
	ms := float64(rtt) / float64(time.Millisecond)
	if !s.has {
		s.rtt, s.last, s.has = ms, ms, true
	} else {
		d := ms - s.last
		if d < 0 {
			d = -d
		}
		s.jitter += (d - s.jitter) / 8 // RFC 3550 style
		s.rtt += (ms - s.rtt) / 4
		s.last = ms
	}
	s.lastPong = now
	s.hist = append(s.hist, ms)
	if len(s.hist) > 60 {
		s.hist = s.hist[len(s.hist)-60:]
	}
	return true
}

func (s *pathStats) expire(now time.Time) {
	for seq, t := range s.pending {
		if now.Sub(t) > 3*time.Second {
			delete(s.pending, seq)
			s.record(false)
		}
	}
}

func (s *pathStats) loss() float64 {
	if s.nres == 0 {
		return 0
	}
	lost := 0
	for i := 0; i < s.nres; i++ {
		if !s.results[i] {
			lost++
		}
	}
	return float64(lost) / float64(s.nres) * 100
}

func (s *pathStats) alive(now time.Time, within time.Duration) bool {
	return !s.lastPong.IsZero() && now.Sub(s.lastPong) < within
}

func (s *pathStats) reset() {
	*s = *newPathStats()
}

func isPrivateIP(ip net.IP) bool {
	v4 := ip.To4()
	if v4 == nil {
		return false
	}
	return v4[0] == 10 || (v4[0] == 172 && v4[1]&0xf0 == 16) || (v4[0] == 192 && v4[1] == 168)
}

func sameAddr(a, b *net.UDPAddr) bool {
	return a != nil && b != nil && a.Port == b.Port && a.IP.Equal(b.IP)
}

// localCandidates returns this PC's private IPv4 addresses with our port.
func localCandidates(port int) []string {
	var out []string
	ifs, _ := net.Interfaces()
	for _, ni := range ifs {
		if ni.Flags&net.FlagUp == 0 || ni.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := ni.Addrs()
		for _, a := range addrs {
			if ipn, ok := a.(*net.IPNet); ok && isPrivateIP(ipn.IP) {
				out = append(out, (&net.UDPAddr{IP: ipn.IP.To4(), Port: port}).String())
			}
		}
	}
	sort.Strings(out)
	if len(out) > 4 {
		out = out[:4]
	}
	return out
}
