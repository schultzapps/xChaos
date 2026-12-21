package web

import (
	"net/http"
	"net/http/cookiejar"
	"strings"
	"testing"

	"xchaos/internal/app"
)

// The phone console on this machine's real home-network address; skipped
// where there isn't one.
func TestRemoteConsole(t *testing.T) {
	if _, err := homeAddr(); err != nil {
		t.Skip(err)
	}
	cfg := app.DefaultConfig()
	cfg.Gamertag = "Tester"
	a := app.New(app.Options{Config: &cfg, Starter: func(*app.App, app.Config) (*app.Session, error) { return nil, errTest }})
	s, err := Listen(a, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	st, err := s.startRemote()
	if err != nil {
		t.Fatal(err)
	}
	p := a.Config().Phone
	if !p.On || len(p.Key) != 48 || p.Port == 0 {
		t.Fatalf("not remembered: %+v", p)
	}

	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}
	base := "http://" + st.Network
	if r, err := c.Get(base + "/api/state"); err != nil || r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("no key: %v %v", r, err)
	}
	if r, _ := c.Get(base + "/?t=" + s.token); r.StatusCode != http.StatusUnauthorized {
		t.Errorf("the PC's key worked on the phone address: %d", r.StatusCode)
	}
	if r, err := c.Get(st.URL); err != nil || r.StatusCode != 200 {
		t.Fatalf("QR link: %v %v", r, err)
	}
	if r, _ := c.Get(base + "/api/state"); r.StatusCode != 200 {
		t.Errorf("signed-in phone: %d", r.StatusCode)
	}
	req, _ := http.NewRequest("POST", base+"/api/uninstall", strings.NewReader("{}"))
	req.Header.Set("X-xChaos", "1")
	if r, _ := c.Do(req); r.StatusCode != http.StatusForbidden {
		t.Errorf("uninstall from the phone: %d, want 403", r.StatusCode)
	}

	// Quitting keeps it on with the same link; turning it off forgets it.
	s.stopRemote(false)
	st2, err := s.startRemote()
	if err != nil || st2.URL != st.URL {
		t.Errorf("after a restart the link changed: %q vs %q (%v)", st2.URL, st.URL, err)
	}
	s.stopRemote(true)
	if p := a.Config().Phone; p.On || p.Key != "" {
		t.Errorf("not forgotten: %+v", p)
	}
}
