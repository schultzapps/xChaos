package winsetup

import "testing"

func TestCompareVersions(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
	}{
		{"0.1.3", "0.1.2", 1}, {"0.1.2", "0.1.3", -1}, {"0.1.3", "0.1.3", 0},
		{"0.2.0", "0.1.9", 1}, {"0.1.10", "0.1.9", 1}, {"1.0.0", "0.9.9", 1},
		{"0.1.3", "", 1}, {"", "0.1.3", -1}, {"junk", "", 0}, {"v0.1.3", "0.1.3", 0},
	} {
		if got := compareVersions(c.a, c.b); got != c.want {
			t.Errorf("compare(%q, %q) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}

func TestVersionFromOutput(t *testing.T) {
	for out, want := range map[string]string{
		"xChaos 0.1.3 (windows/amd64)\r\n": "0.1.3",
		"xChaos 0.1.2 (windows/386)":       "0.1.2",
		"something else 0.1.3":             "",
		"xChaos banana":                    "",
		"":                                 "",
	} {
		if got := versionFromOutput(out); got != want {
			t.Errorf("%q: got %q, want %q", out, got, want)
		}
	}
}
