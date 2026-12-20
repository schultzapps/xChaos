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

// LAN is a simulated network segment, like a home switch. It implements
// capture.Device: frames the consoles send are returned by ReadFrame (the
// PC sees them, as a capture would); frames injected with WriteFrame are
// delivered to the consoles, which answer like a game would. Consoles on the
// same LAN also reach each other directly, without the PC.
type LAN struct {
	consoles []*console
	out      chan []byte
	stop     chan struct{}
	once     sync.Once
	closed   atomic.Bool
	mu       sync.Mutex

	// Frames injected by xChaos (WriteFrame), by kind.
	RxBroadcast atomic.Uint64
	RxUnicast   atomic.Uint64
	RxOther     atomic.Uint64
}

type console struct {
	x       Xbox
	remotes map[frame.MAC]time.Time // consoles this one has heard from
}

var _ capture.Device = (*LAN)(nil)

// New starts a simulated LAN with one or more consoles on it.
func New(xs ...Xbox) *LAN {
	l := &LAN{out: make(chan []byte, 1024), stop: make(chan struct{})}
	for _, x := range xs {
		l.consoles = append(l.consoles, &console{x: x, remotes: map[frame.MAC]time.Time{}})
	}
	go l.run()
	return l
}

// send puts a frame from a console on the wire: the other consoles get it
// and the PC's capture sees it.
func (l *LAN) send(b []byte) {
	l.deliver(b, false)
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
		var frames [][]byte
		l.mu.Lock()
		for i, c := range l.consoles {
			x := c.x
			if (n+i)%10 == 1 { // System Link discovery broadcast, 1/s
				frames = append(frames, frame.BuildUDP(frame.Broadcast, x.MAC, x.SLIP, bcastIP, 3074, 3074, []byte("SYSLINK-DISCOVER")))
			}
			// In-game traffic to every console we've heard from: 10 pps each.
			for m, seen := range c.remotes {
				if time.Since(seen) > 5*time.Second {
					delete(c.remotes, m)
					continue
				}
				frames = append(frames, frame.BuildUDP(m, x.MAC, x.SLIP, x.SLIP, 3074, 3074, make([]byte, 180)))
			}
			if n%50 == 3 { // console ARPs its router (reveals its LAN IP; stays home)
				frames = append(frames, frame.BuildARP(frame.Broadcast, x.MAC, 1, x.LanIP, x.GwIP))
			}
			if n%50 == 7 { // router ARP broadcast (not an Xbox: ignored, learned as local)
				frames = append(frames, frame.BuildARP(frame.Broadcast, x.Router, 1, x.GwIP, x.LanIP))
			}
			if n%70 == 11 { // Xbox Live traffic to the router: must never leave the house
				frames = append(frames, frame.BuildUDP(x.Router, x.MAC, x.LanIP, [4]byte{52, 1, 2, 3}, 3074, 3074, make([]byte, 120)))
			}
			if n%90 == 13 { // SSDP multicast from the console: stays home
				frames = append(frames, frame.BuildUDP(frame.MAC{0x01, 0x00, 0x5e, 0x7f, 0xff, 0xfa}, x.MAC, x.LanIP, [4]byte{239, 255, 255, 250}, 1900, 1900, make([]byte, 90)))
			}
		}
		l.mu.Unlock()
		for _, b := range frames {
			l.send(b)
		}
	}
}

// deliver hands a frame to the consoles it is addressed to. fromPC marks
// frames injected by xChaos, which are counted.
func (l *LAN) deliver(b []byte, fromPC bool) {
	f, ok := frame.Parse(b)
	if !ok {
		if fromPC {
			l.RxOther.Add(1)
		}
		return
	}
	isSL := f.IsIPv4 && f.HasPorts && f.DstPort == 3074
	var replies [][]byte
	hit := false
	l.mu.Lock()
	for _, c := range l.consoles {
		if c.x.MAC == f.Src {
			continue
		}
		switch {
		case f.Dst.IsBroadcast() && isSL:
			hit = true
			if _, known := c.remotes[f.Src]; !known { // answer a new console's discovery
				replies = append(replies, frame.BuildUDP(f.Src, c.x.MAC, c.x.SLIP, c.x.SLIP, 3074, 3074, []byte("SYSLINK-HELLO")))
			}
			c.remotes[f.Src] = time.Now()
		case f.Dst == c.x.MAC && isSL:
			hit = true
			c.remotes[f.Src] = time.Now()
		}
	}
	l.mu.Unlock()
	if fromPC {
		switch {
		case hit && f.Dst.IsBroadcast():
			l.RxBroadcast.Add(1)
		case hit:
			l.RxUnicast.Add(1)
		default:
			l.RxOther.Add(1)
		}
	}
	for _, r := range replies {
		l.send(r)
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
	l.deliver(b, true)
	return nil
}

// Remotes returns how many consoles the first console currently sees.
func (l *LAN) Remotes() int { return l.RemotesOf(0) }

// RemotesOf returns how many consoles console i currently sees, on this LAN
// or through xChaos.
func (l *LAN) RemotesOf(i int) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.consoles[i].remotes)
}

// Sees reports whether console i currently hears from the console with MAC m.
func (l *LAN) Sees(i int, m frame.MAC) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	_, ok := l.consoles[i].remotes[m]
	return ok
}

// Close implements capture.Device.
func (l *LAN) Close() error {
	l.once.Do(func() {
		l.closed.Store(true)
		close(l.stop)
	})
	return nil
}
