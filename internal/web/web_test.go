package web

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"xchaos/internal/app"
)

func newTestServer(t *testing.T) *Server {
	t.Helper()
	cfg := app.DefaultConfig()
	cfg.Gamertag = "Tester"
	a := app.New(app.Options{Config: &cfg, Starter: func(*app.App, app.Config) (*app.Session, error) {
		return nil, errTest
	}})
	s, err := Listen(a, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

type testErr string

func (e testErr) Error() string { return string(e) }

const errTest = testErr("no session in tests")

func do(s *Server, method, path, host string, hdr map[string]string, cookie bool) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader("{}"))
	r.Host = host
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	if cookie {
		r.AddCookie(&http.Cookie{Name: cookieName, Value: s.token})
	}
	w := httptest.NewRecorder()
	s.handler().ServeHTTP(w, r)
	return w
}

func TestConsoleSecurity(t *testing.T) {
	s := newTestServer(t)
	good := "127.0.0.1:" + strconv.Itoa(s.port)
	post := map[string]string{"X-xChaos": "1", "Origin": "http://" + good}

	cases := []struct {
		name   string
		method string
		path   string
		host   string
		hdr    map[string]string
		cookie bool
		want   int
	}{
		{"state with token", "GET", "/api/state", good, nil, true, 200},
		{"state without token", "GET", "/api/state", good, nil, false, 401},
		{"DNS rebinding host", "GET", "/api/state", "evil.example:" + strconv.Itoa(s.port), nil, true, 403},
		{"wrong port in host", "GET", "/api/state", "127.0.0.1:1", nil, true, 403},
		{"stop: proper POST", "POST", "/api/stop", good, post, true, 200},
		{"stop: GET refused", "GET", "/api/stop", good, nil, true, 405},
		{"stop: no custom header", "POST", "/api/stop", good, map[string]string{"Origin": "http://" + good}, true, 403},
		{"stop: cross-site origin", "POST", "/api/stop", good, map[string]string{"X-xChaos": "1", "Origin": "https://evil.example"}, true, 403},
		{"stop: no cookie", "POST", "/api/stop", good, post, false, 401},
		{"npcap install: GET refused", "GET", "/api/npcap/install", good, nil, true, 405},
		{"npcap install: cross-site origin", "POST", "/api/npcap/install", good, map[string]string{"X-xChaos": "1", "Origin": "https://evil.example"}, true, 403},
		{"npcap install: no cookie", "POST", "/api/npcap/install", good, post, false, 401},
		{"uninstall: GET refused", "GET", "/api/uninstall", good, nil, true, 405},
		{"uninstall: no custom header", "POST", "/api/uninstall", good, map[string]string{"Origin": "http://" + good}, true, 403},
		{"uninstall: cross-site origin", "POST", "/api/uninstall", good, map[string]string{"X-xChaos": "1", "Origin": "https://evil.example"}, true, 403},
		{"uninstall: no cookie", "POST", "/api/uninstall", good, post, false, 401},
		{"index locked without token", "GET", "/", good, nil, false, 401},
		{"bad token in URL gives no cookie", "GET", "/?t=nope", good, nil, false, 303},
	}
	for _, c := range cases {
		w := do(s, c.method, c.path, c.host, c.hdr, c.cookie)
		if w.Code != c.want {
			t.Errorf("%s: got %d, want %d", c.name, w.Code, c.want)
		}
		if c.name == "bad token in URL gives no cookie" && len(w.Result().Cookies()) != 0 {
			t.Errorf("bad token was given a session cookie")
		}
	}

	// The right token sets an HttpOnly, SameSite=Strict cookie and
	// redirects so the token leaves the address bar.
	w := do(s, "GET", "/?t="+s.token, good, nil, false)
	if w.Code != 303 {
		t.Fatalf("login redirect: %d", w.Code)
	}
	ck := w.Result().Cookies()
	if len(ck) != 1 || !ck[0].HttpOnly || ck[0].SameSite != http.SameSiteStrictMode || ck[0].Value != s.token {
		t.Fatalf("bad cookie: %+v", ck)
	}

	// Security headers on every response.
	w = do(s, "GET", "/api/state", good, nil, true)
	csp := w.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "frame-ancestors 'none'") || !strings.Contains(csp, "script-src 'self'") {
		t.Errorf("CSP missing: %q", csp)
	}
	if w.Header().Get("X-Frame-Options") != "DENY" {
		t.Error("X-Frame-Options missing")
	}

	// Diagnostics never contain the invite secret.
	w = do(s, "GET", "/api/diagnostics", good, nil, true)
	if strings.Contains(w.Body.String(), `"code": "`) && !strings.Contains(w.Body.String(), `"code": "(hidden)"`) {
		t.Error("diagnostics leaked the invite code")
	}
}

func TestStaticHasNoInnerHTML(t *testing.T) {
	b, err := staticFS.ReadFile("static/app.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"innerHTML", "outerHTML", "insertAdjacentHTML", "document.write", "eval("} {
		if strings.Contains(string(b), bad+" =") || strings.Contains(string(b), bad+"(") || (bad == "eval(" && strings.Contains(string(b), bad)) {
			t.Errorf("app.js uses %s", bad)
		}
	}
}

// "Got it" on the installed banner hides it in every console window, and
// on later visits, until xChaos is next installed.
func TestInstalledBannerDismissal(t *testing.T) {
	cfg := app.DefaultConfig()
	cfg.Gamertag = "Tester"
	a := app.New(app.Options{Config: &cfg, JustInstalled: true, Starter: func(*app.App, app.Config) (*app.Session, error) {
		return nil, errTest
	}})
	s, err := Listen(a, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	good := "127.0.0.1:" + strconv.Itoa(s.port)
	shown := func() bool {
		return strings.Contains(do(s, "GET", "/api/state", good, nil, true).Body.String(), `"just_installed":true`)
	}
	if !shown() {
		t.Fatal("banner not shown on the first run after installing")
	}
	if w := do(s, "GET", "/api/installed-ok", good, nil, true); w.Code != 405 {
		t.Errorf("GET installed-ok: %d, want 405", w.Code)
	}
	if w := do(s, "POST", "/api/installed-ok", good, map[string]string{"X-xChaos": "1", "Origin": "http://" + good}, true); w.Code != 200 {
		t.Fatalf("installed-ok: %d", w.Code)
	}
	if shown() {
		t.Fatal("banner still shown after Got it")
	}
}
