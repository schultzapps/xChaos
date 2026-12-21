package app

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestNewerVersion(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"0.1.8", "0.1.7", true},
		{"v0.1.10", "0.1.9", true},
		{"0.2", "0.1.9", true},
		{"0.1.7", "0.1.7", false},
		{"v0.1.7", "0.1.7", false},
		{"0.1.6", "0.1.7", false},
		{"0.1.7.1", "0.1.7", true},
		{"1.0.0-beta", "0.9.9", true},
		{"garbage", "0.1.7", false},
	}
	for _, c := range cases {
		if got := newerVersion(c.a, c.b); got != c.want {
			t.Errorf("newerVersion(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}

func TestCheckForUpdate(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"tag_name":"v0.1.8","name":"Version 0.1.8","html_url":"` + ReleasesURL + `/tag/v0.1.8",` +
			`"published_at":"2026-12-01T10:00:00Z","body":"  Fixes  "}`))
	}))
	defer srv.Close()
	info, err := checkForUpdate(srv.URL, "0.1.7")
	if err != nil {
		t.Fatal(err)
	}
	if !info.Newer || info.Latest != "0.1.8" || info.Notes != "Fixes" || info.URL != ReleasesURL+"/tag/v0.1.8" {
		t.Fatalf("unexpected %+v", info)
	}
}

func TestCheckForUpdateRejectsForeignLink(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"tag_name":"v0.1.7","html_url":"https://evil.example/x"}`))
	}))
	defer srv.Close()
	info, err := checkForUpdate(srv.URL, "0.1.7")
	if err != nil {
		t.Fatal(err)
	}
	if info.Newer || info.URL != ReleasesURL {
		t.Fatalf("unexpected %+v", info)
	}
}

func TestCheckForUpdateNoReleases(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	if _, err := checkForUpdate(srv.URL, "0.1.7"); err == nil {
		t.Fatal("want an error")
	}
}
