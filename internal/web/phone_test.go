package web

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"xchaos/internal/app"
	"xchaos/internal/proto"
)

const phoneHost = "192.168.1.23:50123"

// phoneTest gives a console server with the phone page "open" on
// phoneHost, without binding a real home-network address.
func phoneTest(t *testing.T, demo bool) (*Server, http.Handler) {
	t.Helper()
	cfg := app.DefaultConfig()
	cfg.Gamertag = "Tester"
	cfg.Mode = "host"
	a := app.New(app.Options{Config: &cfg, Demo: demo, Starter: func(*app.App, app.Config) (*app.Session, error) {
		return nil, errTest
	}})
	s, err := Listen(a, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	s.phone.key = "k3y"
	return s, s.phoneHandler(phoneHost)
}

func phoneDo(h http.Handler, method, path, host, key, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Host = host
	if key != "" {
		r.Header.Set("X-Key", key)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func testCode(t *testing.T) string {
	k, _ := proto.NewJoinKey()
	code, err := proto.JoinCode(net.IPv4(198, 51, 100, 7), proto.DefaultPort, k)
	if err != nil {
		t.Fatal(err)
	}
	return code
}

func TestPhonePageGuards(t *testing.T) {
	s, h := phoneTest(t, false)
	if w := phoneDo(h, "GET", "/", phoneHost, "", ""); w.Code != 200 || !strings.Contains(w.Body.String(), "Join a room") {
		t.Fatalf("page: %d", w.Code)
	}
	if w := phoneDo(h, "GET", "/", "evil.example:50123", "", ""); w.Code != http.StatusForbidden {
		t.Errorf("wrong Host: %d, want 403", w.Code)
	}
	if w := phoneDo(h, "GET", "/join", phoneHost, "k3y", ""); w.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET /join: %d, want 405", w.Code)
	}
	if w := phoneDo(h, "POST", "/check", phoneHost, "", `{"code":"x"}`); w.Code != http.StatusUnauthorized {
		t.Errorf("no key: %d, want 401", w.Code)
	}
	if w := phoneDo(h, "POST", "/check", phoneHost, "wrong", `{"code":"x"}`); w.Code != http.StatusUnauthorized {
		t.Errorf("wrong key: %d, want 401", w.Code)
	}
	// The phone page can't reach the console's API.
	if w := phoneDo(h, "POST", "/api/config", phoneHost, "k3y", `{}`); w.Code != http.StatusNotFound {
		t.Errorf("/api/config on the phone page: %d, want 404", w.Code)
	}
	// Too many wrong keys closes it.
	for i := 0; i < phoneMaxMiss; i++ {
		phoneDo(h, "POST", "/check", phoneHost, "nope", `{}`)
	}
	s.phone.mu.Lock()
	misses := s.phone.misses
	s.phone.mu.Unlock()
	if misses < phoneMaxMiss {
		t.Errorf("misses = %d", misses)
	}
}

func TestPhoneJoin(t *testing.T) {
	s, h := phoneTest(t, false)
	code := testCode(t)

	w := phoneDo(h, "POST", "/check", phoneHost, "k3y", `{"code":"nonsense"}`)
	var chk struct{ OK bool }
	json.Unmarshal(w.Body.Bytes(), &chk)
	if chk.OK {
		t.Error("a bad code checked out")
	}
	if w := phoneDo(h, "POST", "/join", phoneHost, "k3y", `{"code":"nonsense"}`); w.Code != http.StatusBadRequest {
		t.Errorf("bad code joined: %d", w.Code)
	}

	w = phoneDo(h, "POST", "/join", phoneHost, "k3y", `{"code":"`+code+`"}`)
	if w.Code != 200 {
		t.Fatalf("join: %d %s", w.Code, w.Body)
	}
	c := s.app.Config()
	if c.Mode != "join" || c.Invite != code {
		t.Errorf("config after join: mode %q invite %q", c.Mode, c.Invite)
	}
	// The test starter always fails, so the phone hears that.
	s.phone.mu.Lock()
	done := s.phone.done
	s.phone.mu.Unlock()
	if !strings.HasPrefix(done, "saved, but couldn't start") {
		t.Errorf("done = %q", done)
	}
}

func TestPhoneJoinDemo(t *testing.T) {
	s, h := phoneTest(t, true)
	if w := phoneDo(h, "POST", "/join", phoneHost, "k3y", `{"code":"`+testCode(t)+`"}`); w.Code != http.StatusBadRequest {
		t.Errorf("demo join: %d, want 400", w.Code)
	}
	if s.app.Config().Mode != "host" {
		t.Error("demo settings changed")
	}
}
