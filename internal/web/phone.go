package web

// Phone handoff: the Room tab shows a QR code, the player scans it, and
// their phone opens a one-box page served by this PC over the home Wi-Fi.
// They paste the join code their friend texted, and this PC joins.
//
// It is a separate little server, apart from the console, so a phone can
// only ever hand over a join code: it can't reach settings, kick players or
// anything else.
//   - On only while the console shows "Join a room", and off again after a
//     join, after 10 minutes, or when the player leaves that page. If the
//     page is still showing, the console asks for a new one (new key).
//   - Listens only on the PC's private home-network address (192.168.x.x,
//     10.x.x.x, 172.16-31.x.x), never on a public one.
//   - Every request needs a fresh random key. The QR link carries it after
//     the #, which browsers never send to a server; the page passes it back
//     in a header.
//   - The same Host check, headers and Content-Security-Policy as the
//     console. Too many wrong keys and it shuts.
//   - Plain http, on the home network only: see SECURITY.md.

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"xchaos/internal/proto"
	"xchaos/internal/qr"
)

const (
	phoneLife    = 10 * time.Minute
	phoneMaxMiss = 20 // wrong keys before the page shuts
)

type phoneHandoff struct {
	mu     sync.Mutex
	srv    *http.Server
	key    string
	url    string
	misses int
	done   string // the join result, once the phone has sent a code
	timer  *time.Timer
}

// phoneStatus is what the console polls while the QR code is open.
type phoneStatus struct {
	On      bool     `json:"on"`
	URL     string   `json:"url,omitempty"`
	QR      []string `json:"qr,omitempty"` // rows of "0"/"1"
	Done    string   `json:"done,omitempty"`
	Network string   `json:"network,omitempty"` // the address phones must reach
}

// homeAddr finds this PC's address on the home network: the one it uses
// to reach the internet, if it's a private one.
func homeAddr() (net.IP, error) {
	c, err := net.Dial("udp4", "192.0.2.1:9") // no packet is sent: this only picks a route
	if err != nil {
		return nil, errors.New("this PC doesn't seem to be on a network")
	}
	defer c.Close()
	ip := c.LocalAddr().(*net.UDPAddr).IP
	if !ip.IsPrivate() {
		return nil, fmt.Errorf("this PC's address (%s) isn't a home-network one, so phones can't be let in safely", ip)
	}
	return ip, nil
}

// startPhone opens the phone page (or returns the one already open).
func (s *Server) startPhone() (phoneStatus, error) {
	p := &s.phone
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.srv != nil && p.done == "" {
		return p.statusLocked(), nil
	}
	p.stopLocked()
	ip, err := homeAddr()
	if err != nil {
		return phoneStatus{}, err
	}
	ln, err := net.Listen("tcp4", net.JoinHostPort(ip.String(), "0"))
	if err != nil {
		return phoneStatus{}, fmt.Errorf("couldn't open the phone page: %v", err)
	}
	k := make([]byte, 16)
	if _, err := rand.Read(k); err != nil {
		ln.Close()
		return phoneStatus{}, err
	}
	host := net.JoinHostPort(ip.String(), strconv.Itoa(ln.Addr().(*net.TCPAddr).Port))
	p.key = hex.EncodeToString(k)
	p.url = "http://" + host + "/#k=" + p.key
	p.misses, p.done = 0, ""
	p.srv = &http.Server{Handler: s.phoneHandler(host), ReadHeaderTimeout: 5 * time.Second}
	srv := p.srv
	go srv.Serve(ln)
	p.timer = time.AfterFunc(phoneLife, func() { s.stopPhone(srv) })
	return p.statusLocked(), nil
}

// stopPhone closes the phone page; with a server given, only if that one
// is still the open one.
func (s *Server) stopPhone(only *http.Server) {
	p := &s.phone
	p.mu.Lock()
	defer p.mu.Unlock()
	if only == nil || p.srv == only {
		p.stopLocked()
	}
}

func (p *phoneHandoff) stopLocked() {
	if p.timer != nil {
		p.timer.Stop()
		p.timer = nil
	}
	if p.srv != nil {
		p.srv.Close()
		p.srv = nil
	}
	p.key = ""
}

func (p *phoneHandoff) statusLocked() phoneStatus {
	st := phoneStatus{On: p.srv != nil, Done: p.done}
	if p.srv != nil {
		st.URL = p.url
		st.Network = strings.TrimPrefix(strings.SplitN(p.url, "/#", 2)[0], "http://")
		if c, err := qr.Encode(p.url); err == nil {
			st.QR = qrRows(c)
		}
	}
	return st
}

// ---- console API ----

func (s *Server) phoneAPI(w http.ResponseWriter, r *http.Request, body []byte) {
	var req struct {
		On bool `json:"on"`
	}
	json.Unmarshal(body, &req)
	if !req.On {
		s.stopPhone(nil)
		ok(w)
		return
	}
	st, err := s.startPhone()
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, st)
}

// qrCode returns a QR code for short text (the join code), as rows of
// "0"/"1", for the console to draw.
func (s *Server) qrCode(w http.ResponseWriter, r *http.Request) {
	c, err := qr.Encode(r.URL.Query().Get("text"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, map[string][]string{"qr": qrRows(c)})
}

func qrRows(c *qr.Code) []string {
	var rows []string
	for _, row := range c.Modules {
		b := make([]byte, len(row))
		for i, d := range row {
			b[i] = '0'
			if d {
				b[i] = '1'
			}
		}
		rows = append(rows, string(b))
	}
	return rows
}

func (s *Server) phoneState(w http.ResponseWriter, r *http.Request) {
	s.phone.mu.Lock()
	st := s.phone.statusLocked()
	s.phone.mu.Unlock()
	st.QR = nil // the console already has it
	writeJSON(w, st)
}

// ---- the phone's side ----

func (s *Server) phoneHandler(host string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		b, _ := staticFS.ReadFile("static/phone.html")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(b)
	})
	for _, f := range []string{"phone.js", "phone.css", "icon.svg"} {
		f := f
		mux.HandleFunc("/"+f, func(w http.ResponseWriter, r *http.Request) {
			b, _ := staticFS.ReadFile("static/" + f)
			ct := "text/css; charset=utf-8"
			switch {
			case strings.HasSuffix(f, ".js"):
				ct = "text/javascript; charset=utf-8"
			case strings.HasSuffix(f, ".svg"):
				ct = "image/svg+xml"
			}
			w.Header().Set("Content-Type", ct)
			w.Write(b)
		})
	}
	mux.HandleFunc("/check", s.phonePost(func(w http.ResponseWriter, code string) {
		inv, err := proto.ParseInvite(code)
		if err != nil {
			writeJSON(w, map[string]interface{}{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, map[string]interface{}{"ok": true, "host": inv.Host})
	}))
	mux.HandleFunc("/join", s.phonePost(s.phoneJoin))
	allowed := map[string]bool{host: true}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self'; "+
			"connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'; object-src 'none'")
		h.Set("X-Frame-Options", "DENY")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-store")
		if !allowed[r.Host] {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

// phonePost checks a phone request: POST, same origin, the right key.
func (s *Server) phonePost(h func(w http.ResponseWriter, code string)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		if o := r.Header.Get("Origin"); o != "" && o != "http://"+r.Host {
			http.Error(w, "cross-origin request refused", http.StatusForbidden)
			return
		}
		p := &s.phone
		p.mu.Lock()
		good := p.key != "" && subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Key")), []byte(p.key)) == 1
		if !good {
			p.misses++
			if p.misses >= phoneMaxMiss {
				go s.stopPhone(p.srv)
			}
		}
		p.mu.Unlock()
		if !good {
			http.Error(w, "This link has expired. Scan the QR code in xChaos again.", http.StatusUnauthorized)
			return
		}
		var req struct {
			Code string `json:"code"`
		}
		body, _ := io.ReadAll(io.LimitReader(r.Body, 4<<10))
		json.Unmarshal(body, &req)
		h(w, strings.TrimSpace(req.Code))
	}
}

// phoneJoin saves the code as the room to join and (re)starts the client.
func (s *Server) phoneJoin(w http.ResponseWriter, code string) {
	fail := func(err error) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
	}
	if _, err := proto.ParseInvite(code); err != nil {
		fail(err)
		return
	}
	if s.app.IsDemo() {
		fail(errors.New("xChaos is in demo mode, which doesn't join real rooms"))
		return
	}
	c := s.app.Config()
	if c.Gamertag == "" {
		fail(errors.New("set your gamertag in xChaos first (Settings › Player)"))
		return
	}
	c.Mode, c.Invite = "join", code
	if err := s.app.SetConfig(c); err != nil {
		fail(err)
		return
	}
	var err error
	if s.app.Running() {
		err = s.app.Restart()
	} else {
		err = s.app.Start()
	}
	result := "joining"
	if err != nil {
		result = "saved, but couldn't start: " + err.Error()
	}
	p := &s.phone
	p.mu.Lock()
	p.done = result
	srv := p.srv
	p.mu.Unlock()
	// One code per QR: close the page once the phone has its answer.
	time.AfterFunc(3*time.Second, func() { s.stopPhone(srv) })
	writeJSON(w, map[string]interface{}{"ok": err == nil, "result": result})
}
