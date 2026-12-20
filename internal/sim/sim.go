// Package sim simulates a home LAN with an Xbox doing System Link, so the
// tunnel and console can be exercised without consoles (demo mode, tests).
package sim

import (
	"sync"
	"sync/atomic"
	"time"

	"xchaos/internal/capture"
	"xchaos/internal/frame"
)

// Xbox describes a simulated console.
type Xbox struct {
	MAC    frame.MAC
	SLIP   [4]byte // source IP in System Link packets (0.0.0.1 on original Xbox)
	LanIP  [4]byte // IP the router gave the console
	Router frame.MAC
	GwIP   [4]byte
}

// LAN is a simulated network segment. It implements capture.Device: frames
// the "Xbox" sends are returned by ReadFrame; frames injected with
// WriteFrame are delivered to the "Xbox", which answers like a game would.
type LAN struct {
	x       Xbox
	out     chan []byte
	stop    chan struct{}
	once    sync.Once
	closed  atomic.Bool
	mu      sync.Mutex
	remotes map[frame.MAC]time.Time

	RxBroadcast atomic.Uint64
	RxUnicast   atomic.Uint64
	RxOther     atomic.Uint64
}

var _ capture.Device = (*LAN)(nil)

// New starts a simulated LAN.
func New(x Xbox) *LAN {
	l := &LAN{x: x, out: make(chan []byte, 1024), stop: make(chan struct{}), remotes: map[frame.MAC]time.Time{}}
	go l.run()
	return l
}

func (l *LAN) emit(b []byte) {
	select {
	case l.out <- b:
	default:
	}
}

var bcastIP = [4]byte{255, 255, 255, 255}

func (l *LAN) run() {
	t := time.NewTicker(100 * time.Millisecond)
	defer t.Stop()
	n := 0
	for {
		select {
		case <-l.stop:
			return
		case <-t.C:
		}
		n++
		x := l.x
		if n%10 == 1 { // System Link discovery broadcast, 1/s
			l.emit(frame.BuildUDP(frame.Broadcast, x.MAC, x.SLIP, bcastIP, 3074, 3074, []byte("SYSLINK-DISCOVER")))
		}
		// In-game traffic to every console we've heard from: 10 pps each.
		l.mu.Lock()
		for m, seen := range l.remotes {
			if time.Since(seen) > 5*time.Second {
				delete(l.remotes, m)
				continue
			}
			l.emit(frame.BuildUDP(m, x.MAC, x.SLIP, x.SLIP, 3074, 3074, make([]byte, 180)))
		}
		l.mu.Unlock()
		if n%50 == 3 { // console ARPs its router (reveals its LAN IP; stays home)
			l.emit(frame.BuildARP(frame.Broadcast, x.MAC, 1, x.LanIP, x.GwIP))
		}
		if n%50 == 7 { // router ARP broadcast (not an Xbox: ignored, learned as local)
			l.emit(frame.BuildARP(frame.Broadcast, x.Router, 1, x.GwIP, x.LanIP))
		}
		if n%70 == 11 { // Xbox Live traffic to the router: must never leave the house
			l.emit(frame.BuildUDP(x.Router, x.MAC, x.LanIP, [4]byte{52, 1, 2, 3}, 3074, 3074, make([]byte, 120)))
		}
		if n%90 == 13 { // SSDP multicast from the console: stays home
			l.emit(frame.BuildUDP(frame.MAC{0x01, 0x00, 0x5e, 0x7f, 0xff, 0xfa}, x.MAC, x.LanIP, [4]byte{239, 255, 255, 250}, 1900, 1900, make([]byte, 90)))
		}
	}
}

// ReadFrame implements capture.Device.
func (l *LAN) ReadFrame() ([]byte, error) {
	if l.closed.Load() {
		return nil, capture.ErrClosed
	}
	select {
	case b := <-l.out:
		return b, nil
	case <-l.stop:
		return nil, capture.ErrClosed
	case <-time.After(250 * time.Millisecond):
		return nil, nil
	}
}

// WriteFrame implements capture.Device: the frame lands on the simulated LAN.
func (l *LAN) WriteFrame(b []byte) error {
	if l.closed.Load() {
		return capture.ErrClosed
	}
	f, ok := frame.Parse(b)
	if !ok {
		l.RxOther.Add(1)
		return nil
	}
	isSL := f.IsIPv4 && f.HasPorts && f.DstPort == 3074
	switch {
	case f.Dst.IsBroadcast() && isSL:
		l.RxBroadcast.Add(1)
		l.mu.Lock()
		_, known := l.remotes[f.Src]
		l.remotes[f.Src] = time.Now()
		l.mu.Unlock()
		if !known { // answer a new console's discovery
			l.emit(frame.BuildUDP(f.Src, l.x.MAC, l.x.SLIP, l.x.SLIP, 3074, 3074, []byte("SYSLINK-HELLO")))
		}
	case f.Dst == l.x.MAC && isSL:
		l.RxUnicast.Add(1)
		l.mu.Lock()
		l.remotes[f.Src] = time.Now()
		l.mu.Unlock()
	default:
		l.RxOther.Add(1)
	}
	return nil
}

// Remotes returns consoles this Xbox currently sees.
func (l *LAN) Remotes() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.remotes)
}

// Close implements capture.Device.
func (l *LAN) Close() error {
	l.once.Do(func() {
		l.closed.Store(true)
		close(l.stop)
	})
	return nil
}
