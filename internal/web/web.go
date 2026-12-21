// Package web serves the xChaos console on 127.0.0.1.
//
// Hardening, because any web page open in your browser can try to talk to
// localhost:
//   - Listens on 127.0.0.1 only.
//   - Rejects requests whose Host header isn't 127.0.0.1/localhost:<port>
//     (defeats DNS rebinding).
//   - Every API call needs a random per-launch token, held in an HttpOnly,
//     SameSite=Strict cookie that cross-site requests never carry. The app
//     hands the token to the browser once, in the URL it opens.
//   - State-changing calls also need a custom header and a same-origin
//     Origin, which cross-site pages cannot send without a CORS preflight
//     that we never approve.
//   - Strict Content-Security-Policy, no framing, no external resources.
//   - The UI renders every remote-supplied string (gamertags etc.) as text,
//     never as HTML.
package web

import (
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"xchaos/internal/app"
	"xchaos/internal/capture"
	"xchaos/internal/frame"
	"xchaos/internal/proto"
)

//go:embed static
var staticFS embed.FS

const cookieName = "xchaos_session"

// Server is the console HTTP server.
type Server struct {
	app    *app.App
	token  string
	port   int
	ln     net.Listener
	srv    *http.Server
	phone  phoneHandoff  // the QR-code page for phones (phone.go)
	remote remoteConsole // the console on the home network (remote.go)
}

// Listen binds 127.0.0.1:port (0 = any free port).
func Listen(a *app.App, port int) (*Server, error) {
	ln, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return nil, err
	}
	tok := make([]byte, 24)
	if _, err := rand.Read(tok); err != nil {
		ln.Close()
		return nil, err
	}
	s := &Server{app: a, token: hex.EncodeToString(tok), port: ln.Addr().(*net.TCPAddr).Port, ln: ln}
	s.srv = &http.Server{Handler: s.handler(), ReadHeaderTimeout: 5 * time.Second}
	return s, nil
}

// Port is the bound port.
func (s *Server) Port() int { return s.port }

// Token is the session token.
func (s *Server) Token() string { return s.token }

// URL is the address that logs the browser in.
func (s *Server) URL() string {
	return fmt.Sprintf("http://127.0.0.1:%d/?t=%s", s.port, s.token)
}

// Serve blocks serving requests.
func (s *Server) Serve() error { return s.srv.Serve(s.ln) }

// Close stops the server.
func (s *Server) Close() error {
	s.stopPhone(nil)
	s.stopRemote(false) // quitting keeps it on for next launch
	return s.srv.Close()
}

func (s *Server) handler() http.Handler {
	sub, _ := fs.Sub(staticFS, "static")
	files := http.FileServer(http.FS(sub))
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.index)
	mux.Handle("/app.js", files)
	mux.Handle("/style.css", files)
	mux.Handle("/icon.svg", files)
	mux.Handle("/guide.js", files)
	mux.HandleFunc("/guide", s.authed(s.guide))
	api := map[string]func(http.ResponseWriter, *http.Request){
		"/api/ping":          s.ping,
		"/api/state":         s.state,
		"/api/stream":        s.stream,
		"/api/interfaces":    s.interfaces,
		"/api/diagnostics":   s.diagnostics,
		"/api/start":         s.post(s.start),
		"/api/stop":          s.post(s.stop),
		"/api/restart":       s.post(s.restart),
		"/api/config":        s.post(s.setConfig),
		"/api/reset":         s.post(s.reset),
		"/api/check-invite":  s.post(s.checkInvite),
		"/api/host":          s.post(s.host),
		"/api/new-code":      s.post(s.newCode),
		"/api/detect-ip":     s.post(s.detectIP),
		"/api/check-update":  s.post(s.checkUpdate),
		"/api/portmap":       s.post(s.retryPortMap),
		"/api/trace":         s.post(s.trace),
		"/api/xbox/forget":   s.post(s.forgetXbox),
		"/api/fix-capture":   s.post(s.fixCapture),
		"/api/npcap/install": s.post(s.installNpcap),
		"/api/uninstall":     s.post(s.uninstall),
		"/api/installed-ok":  s.post(s.installedOK),
		"/api/quit":          s.post(s.quit),
		"/api/phone":         s.post(s.phoneAPI),
		"/api/phone-state":   s.phoneState,
		"/api/qr":            s.qrCode,
		"/api/remote":        s.post(s.remoteAPI),
		"/api/remote-state":  s.remoteState,
	}
	for path, h := range api {
		path, h := path, h
		mux.HandleFunc(path, s.authed(func(w http.ResponseWriter, r *http.Request) {
			if remotePCOnly[path] && s.isRemote(r.Host) {
				http.Error(w, "this can only be done on the PC", http.StatusForbidden)
				return
			}
			h(w, r)
		}))
	}
	return s.secure(mux)
}

// secure applies headers and the Host check to every request.
func (s *Server) secure(next http.Handler) http.Handler {
	allowed := map[string]bool{
		"127.0.0.1:" + strconv.Itoa(s.port): true,
		"localhost:" + strconv.Itoa(s.port): true,
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; "+
			"connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'; object-src 'none'")
		h.Set("X-Frame-Options", "DENY")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Cache-Control", "no-store")
		if !allowed[r.Host] && !s.isRemote(r.Host) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) tokenOK(r *http.Request) bool {
	c, err := r.Cookie(cookieName)
	return err == nil && subtle.ConstantTimeCompare([]byte(c.Value), []byte(s.tokenFor(r.Host))) == 1
}

func (s *Server) authed(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.tokenOK(r) {
			http.Error(w, "not signed in: open xChaos from its app icon", http.StatusUnauthorized)
			return
		}
		h(w, r)
	}
}

// post wraps state-changing endpoints: POST only, custom header, same
// origin, small JSON body.
func (s *Server) post(h func(http.ResponseWriter, *http.Request, []byte)) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		if r.Header.Get("X-xChaos") != "1" {
			http.Error(w, "missing header", http.StatusForbidden)
			return
		}
		if o := r.Header.Get("Origin"); o != "" && o != "http://"+r.Host {
			http.Error(w, "cross-origin request refused", http.StatusForbidden)
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
		if err != nil {
			http.Error(w, "bad body", http.StatusBadRequest)
			return
		}
		h(w, r, body)
	}
}

func (s *Server) index(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	if t := r.URL.Query().Get("t"); t != "" {
		if tok := s.tokenFor(r.Host); subtle.ConstantTimeCompare([]byte(t), []byte(tok)) == 1 {
			http.SetCookie(w, &http.Cookie{Name: cookieName, Value: tok, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
		}
		http.Redirect(w, r, "/", http.StatusSeeOther) // drop the token from the address bar
		return
	}
	if !s.tokenOK(r) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusUnauthorized)
		io.WriteString(w, lockedPage)
		return
	}
	b, _ := staticFS.ReadFile("static/index.html")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write(b)
}

const lockedPage = `<!DOCTYPE html><html><head><meta charset="utf-8"><title>xChaos</title>
<link rel="stylesheet" href="/style.css"></head><body class="locked"><main class="locked-box">
<h1>xChaos</h1><p>This console only opens from the xChaos app, so other websites can't control it.</p>
<p>Open xChaos from its app icon (or run it again) and it will bring you back here.</p></main></body></html>`

// ---- JSON helpers ----

func writeJSON(w http.ResponseWriter, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, err error) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusBadRequest)
	json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
}

func ok(w http.ResponseWriter) { writeJSON(w, map[string]bool{"ok": true}) }

// ---- handlers ----

func (s *Server) ping(w http.ResponseWriter, r *http.Request) { ok(w) }

func (s *Server) state(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.app.View(r.URL.Query().Get("trace") == "1"))
}

// stream pushes the state once a second (Server-Sent Events).
func (s *Server) stream(w http.ResponseWriter, r *http.Request) {
	fl, okf := w.(http.Flusher)
	if !okf {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Connection", "keep-alive")
	trace := r.URL.Query().Get("trace") == "1"
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		b, err := json.Marshal(s.app.View(trace))
		if err != nil {
			return
		}
		if _, err := fmt.Fprintf(w, "data: %s\n\n", b); err != nil {
			return
		}
		fl.Flush()
		select {
		case <-r.Context().Done():
			return
		case <-s.app.Quit():
			return
		case <-t.C:
		}
	}
}

func (s *Server) interfaces(w http.ResponseWriter, r *http.Request) {
	list, err := capture.List()
	resp := map[string]interface{}{"interfaces": list, "lib": capture.LibVersion()}
	if err != nil {
		resp["error"] = err.Error()
	}
	if p, okp := capture.Pick(list); okp {
		resp["auto"] = p.ID
	}
	writeJSON(w, resp)
}

func (s *Server) diagnostics(w http.ResponseWriter, r *http.Request) {
	v := s.app.View(true)
	v.Config.Host.Code = "(hidden)"
	v.Config.Phone.Key = ""
	v.Config.Invite = redactInvite(v.Config.Invite)
	v.Invite = redactInvite(v.Invite)
	if v.JoinCode != "" {
		v.JoinCode = "(hidden)"
	}
	list, _ := capture.List()
	w.Header().Set("Content-Disposition", `attachment; filename="xchaos-diagnostics-`+time.Now().Format("20060102-150405")+`.json"`)
	b, _ := json.MarshalIndent(map[string]interface{}{"generated": time.Now().Format(time.RFC3339), "state": v, "interfaces": list}, "", "  ")
	w.Header().Set("Content-Type", "application/json")
	w.Write(b)
}

func redactInvite(s string) string {
	if i := strings.LastIndex(s, "/"); i >= 0 && s != "" {
		return s[:i+1] + "(code hidden)"
	}
	return s
}

func (s *Server) start(w http.ResponseWriter, r *http.Request, _ []byte) {
	if err := s.app.Start(); err != nil {
		writeErr(w, err)
		return
	}
	ok(w)
}

func (s *Server) stop(w http.ResponseWriter, r *http.Request, _ []byte) {
	s.app.Stop()
	ok(w)
}

func (s *Server) restart(w http.ResponseWriter, r *http.Request, _ []byte) {
	if err := s.app.Restart(); err != nil {
		writeErr(w, err)
		return
	}
	ok(w)
}

func (s *Server) setConfig(w http.ResponseWriter, r *http.Request, body []byte) {
	if s.app.IsDemo() {
		writeErr(w, errors.New("settings are read-only in demo mode"))
		return
	}
	cur := s.app.Config()
	c := cur
	if err := json.Unmarshal(body, &c); err != nil {
		writeErr(w, err)
		return
	}
	// Only Settings › Phone's own button turns the phone console on or off.
	c.Phone = cur.Phone
	// The masked admin key comes back unchanged.
	if strings.Contains(c.AdminKey, "•") {
		c.AdminKey = cur.AdminKey
	}
	if c.Mode == "join" && c.Invite != "" {
		if _, err := proto.ParseInvite(c.Invite); err != nil {
			writeErr(w, fmt.Errorf("invite link: %v", err))
			return
		}
	}
	if err := s.app.SetConfig(c); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, map[string]interface{}{"ok": true, "restart_needed": s.app.Running()})
}

func (s *Server) guide(w http.ResponseWriter, r *http.Request) {
	b, _ := staticFS.ReadFile("static/guide.html")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write(b)
}

// checkInvite validates a join code or link as the user types it.
func (s *Server) checkInvite(w http.ResponseWriter, r *http.Request, body []byte) {
	var req struct {
		Invite string `json:"invite"`
	}
	json.Unmarshal(body, &req)
	inv, err := proto.ParseInvite(req.Invite)
	if err != nil {
		writeJSON(w, map[string]interface{}{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, map[string]interface{}{"ok": true, "host": inv.Host, "port": inv.Port})
}

func (s *Server) reset(w http.ResponseWriter, r *http.Request, body []byte) {
	if s.app.IsDemo() {
		writeErr(w, errors.New("settings are read-only in demo mode"))
		return
	}
	var req struct {
		KeepIdentity bool `json:"keep_identity"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		writeErr(w, err)
		return
	}
	if err := s.app.ResetConfig(req.KeepIdentity); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, map[string]interface{}{"ok": true, "restart_needed": s.app.Running()})
}

func (s *Server) host(w http.ResponseWriter, r *http.Request, body []byte) {
	var req struct {
		Action string `json:"action"`
		ID     uint16 `json:"id"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		writeErr(w, err)
		return
	}
	if err := s.app.HostAction(req.Action, req.ID); err != nil {
		writeErr(w, err)
		return
	}
	ok(w)
}

func (s *Server) newCode(w http.ResponseWriter, r *http.Request, _ []byte) {
	code, err := s.app.NewInviteCode()
	if err != nil {
		writeErr(w, err)
		return
	}
	jc, _ := s.app.JoinCode()
	writeJSON(w, map[string]string{"code": code, "join_code": jc, "invite": s.app.InviteLink()})
}

func (s *Server) retryPortMap(w http.ResponseWriter, r *http.Request, _ []byte) {
	if err := s.app.RetryPortMap(); err != nil {
		writeErr(w, err)
		return
	}
	ok(w)
}

func (s *Server) detectIP(w http.ResponseWriter, r *http.Request, _ []byte) {
	ip, err := app.DetectPublicIP()
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, map[string]string{"ip": ip})
}

func (s *Server) checkUpdate(w http.ResponseWriter, r *http.Request, _ []byte) {
	info, err := app.CheckForUpdate()
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, info)
}

func (s *Server) trace(w http.ResponseWriter, r *http.Request, body []byte) {
	var req struct {
		On bool `json:"on"`
	}
	json.Unmarshal(body, &req)
	s.app.SetTrace(req.On)
	ok(w)
}

func (s *Server) forgetXbox(w http.ResponseWriter, r *http.Request, body []byte) {
	var req struct {
		MAC string `json:"mac"`
	}
	json.Unmarshal(body, &req)
	m, err := frame.ParseMAC(req.MAC)
	if err != nil {
		writeErr(w, err)
		return
	}
	s.app.ForgetXbox(m)
	ok(w)
}

func (s *Server) uninstall(w http.ResponseWriter, r *http.Request, _ []byte) {
	if err := s.app.Uninstall(); err != nil {
		writeErr(w, err)
		return
	}
	ok(w)
}

func (s *Server) installNpcap(w http.ResponseWriter, r *http.Request, _ []byte) {
	if err := s.app.InstallNpcap(); err != nil {
		writeErr(w, err)
		return
	}
	ok(w)
}

func (s *Server) fixCapture(w http.ResponseWriter, r *http.Request, _ []byte) {
	if err := capture.FixPermissions(); err != nil {
		writeErr(w, err)
		return
	}
	ok(w)
}

func (s *Server) installedOK(w http.ResponseWriter, r *http.Request, _ []byte) {
	s.app.InstalledNoticeSeen()
	ok(w)
}

func (s *Server) quit(w http.ResponseWriter, r *http.Request, _ []byte) {
	ok(w)
	go func() {
		time.Sleep(200 * time.Millisecond)
		s.app.RequestQuit()
	}()
}
