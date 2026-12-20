package proto

import "time"

// Reassembler rebuilds fragmented messages. Fragments are authenticated
// before they get here, so only session members can consume its (bounded)
// memory.
type Reassembler struct {
	parts map[reKey]*partial
}

type reKey struct {
	from uint16
	typ  byte
	id   uint16
}

type partial struct {
	got     int
	size    int
	chunks  [][]byte
	created time.Time
}

const (
	maxPartials   = 64
	reassemblyTTL = 2 * time.Second
)

// NewReassembler returns an empty reassembler.
func NewReassembler() *Reassembler { return &Reassembler{parts: map[reKey]*partial{}} }

// Add adds an opened datagram. It returns the full message when complete.
func (r *Reassembler) Add(o Opened) ([]byte, bool) {
	if o.FragCnt <= 1 {
		return o.Plain, true
	}
	k := reKey{o.From, o.Type, o.FragID}
	p := r.parts[k]
	if p == nil {
		if len(r.parts) >= maxPartials {
			r.Expire(time.Now())
			if len(r.parts) >= maxPartials {
				return nil, false
			}
		}
		p = &partial{chunks: make([][]byte, o.FragCnt), created: time.Now()}
		r.parts[k] = p
	}
	if int(o.FragCnt) != len(p.chunks) || p.chunks[o.FragIdx] != nil {
		return nil, false
	}
	if p.size+len(o.Plain) > MaxMessage {
		delete(r.parts, k)
		return nil, false
	}
	p.chunks[o.FragIdx] = o.Plain
	p.got++
	p.size += len(o.Plain)
	if p.got < len(p.chunks) {
		return nil, false
	}
	delete(r.parts, k)
	out := make([]byte, 0, p.size)
	for _, c := range p.chunks {
		out = append(out, c...)
	}
	return out, true
}

// Expire drops stale partial messages.
func (r *Reassembler) Expire(now time.Time) {
	for k, p := range r.parts {
		if now.Sub(p.created) > reassemblyTTL {
			delete(r.parts, k)
		}
	}
}
