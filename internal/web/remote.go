package web

// "Open on my phone": the full console, served a second time on this PC's
// private home-network address so a phone on the same Wi-Fi can use it.
//   - Off until the player turns it on in Settings › Phone. It stays on,
//     with the same link, across launches until they turn it off; turning
//     it on again makes a new key, so old links stop working.
//   - Listens only on a private address (see homeAddr), with its own random
//     key that the QR link hands to the phone as a cookie, like the PC's.
//   - Same Host check, headers and Content-Security-Policy as the console.
//   - A few PC-only actions (uninstall, installing drivers, turning this
//     on or off) stay on the PC.
//   - Plain http, on the home network only: see SECURITY.md.

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"xchaos/internal/app"
	"xchaos/internal/qr"
)

type remoteConsole struct {
	mu    sync.Mutex
	srv   *http.Server
	host  string // ip:port the phone uses
	token string
}

// remotePCOnly are the actions a phone can't take.
var remotePCOnly = map[string]bool{
	"/api/remote": true, "/api/uninstall": true, "/api/npcap/install": true,
	"/api/fix-capture": true, "/api/phone": true,
}

// isRemote reports whether a request came in through the phone address.
func (s *Server) isRemote(host string) bool {
	s.remote.mu.Lock()
	defer s.remote.mu.Unlock()
	return s.remote.srv != nil && host == s.remote.host
}

// tokenFor is the key a request must carry for the address it used.
func (s *Server) tokenFor(host string) string {
	s.remote.mu.Lock()
	defer s.remote.mu.Unlock()
	if s.remote.srv != nil && host == s.remote.host {
		return s.remote.token
	}
	return s.token
}

type remoteStatus struct {
	On      bool     `json:"on"`
	URL     string   `json:"url,omitempty"`
	QR      []string `json:"qr,omitempty"`
	Network string   `json:"network,omitempty"`
}

func (s *Server) remoteStatusLocked() remoteStatus {
	r := &s.remote
	st := remoteStatus{On: r.srv != nil}
	if r.srv != nil {
		st.Network = r.host
		st.URL = "http://" + r.host + "/?t=" + r.token
		if c, err := qr.Encode(st.URL); err == nil {
			st.QR = qrRows(c)
		}
	}
	return st
}

// startRemote opens the phone console, reusing the saved key and port so a
// phone's saved link still works, and remembers it as on.
func (s *Server) startRemote() (remoteStatus, error) {
	r := &s.remote
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.srv != nil {
		return s.remoteStatusLocked(), nil
	}
	ip, err := homeAddr()
	if err != nil {
		return remoteStatus{}, err
	}
	saved := s.app.Config().Phone
	var ln net.Listener
	if saved.Port > 0 {
		ln, _ = net.Listen("tcp4", net.JoinHostPort(ip.String(), strconv.Itoa(saved.Port)))
	}
	if ln == nil { // first time, or the saved port is taken now
		if ln, err = net.Listen("tcp4", net.JoinHostPort(ip.String(), "0")); err != nil {
			return remoteStatus{}, fmt.Errorf("couldn't open the console for your phone: %v", err)
		}
	}
	key := saved.Key
	if len(key) != 48 {
		k := make([]byte, 24)
		if _, err := rand.Read(k); err != nil {
			ln.Close()
			return remoteStatus{}, err
		}
		key = hex.EncodeToString(k)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	r.token = key
	r.host = net.JoinHostPort(ip.String(), strconv.Itoa(port))
	r.srv = &http.Server{Handler: s.handler(), ReadHeaderTimeout: 5 * time.Second}
	go r.srv.Serve(ln)
	s.savePhone(app.PhoneConfig{On: true, Key: key, Port: port})
	return s.remoteStatusLocked(), nil
}

// stopRemote closes the phone console. With forget, it stays off at the
// next launch and its key is dropped, so saved links stop working.
func (s *Server) stopRemote(forget bool) {
	r := &s.remote
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.srv != nil {
		r.srv.Close()
		r.srv = nil
	}
	r.token, r.host = "", ""
	if forget {
		s.savePhone(app.PhoneConfig{})
	}
}

func (s *Server) savePhone(p app.PhoneConfig) {
	if s.app.IsDemo() {
		return
	}
	c := s.app.Config()
	if c.Phone == p {
		return
	}
	c.Phone = p
	if err := s.app.SetConfig(c); err != nil {
		s.app.Logf("warn", "Couldn't save the phone setting: "+err.Error())
	}
}

// ResumeRemote reopens the phone console at launch if it was left on.
func (s *Server) ResumeRemote() {
	if !s.app.Config().Phone.On {
		return
	}
	if st, err := s.startRemote(); err != nil {
		s.app.Logf("warn", "Couldn't reopen the console for your phone: "+err.Error())
	} else {
		s.app.Logf("info", "Your phone can use the console at http://"+st.Network+" (Settings › Phone)")
	}
}

func (s *Server) remoteAPI(w http.ResponseWriter, r *http.Request, body []byte) {
	var req struct {
		On bool `json:"on"`
	}
	json.Unmarshal(body, &req)
	if !req.On {
		s.stopRemote(true)
		ok(w)
		return
	}
	st, err := s.startRemote()
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, st)
}

func (s *Server) remoteState(w http.ResponseWriter, r *http.Request) {
	s.remote.mu.Lock()
	st := s.remoteStatusLocked()
	s.remote.mu.Unlock()
	writeJSON(w, st)
}
