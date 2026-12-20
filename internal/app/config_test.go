package app

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// Settings survive a restart: what you save is what the next launch loads.
func TestSettingsPersist(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")

	a := New(Options{ConfigPath: path})
	if a.Config().Gamertag != "" {
		t.Fatal("fresh install should have no gamertag")
	}
	c := a.Config()
	c.Gamertag = "ShadowOps"
	c.Mode = "join"
	c.Invite = "xchaos://203.0.113.5:34500/ABCD"
	c.ClientPort = 40000
	c.XboxMACs = []string{"00:50:f2:12:34:56"}
	c.Host.PublicAddr = "myhouse.duckdns.org"
	c.Host.Code = "" // generated on first host Start
	if err := a.SetConfig(c); err != nil {
		t.Fatal(err)
	}
	if _, err := a.NewInviteCode(); err != nil {
		t.Fatal(err)
	}
	code := a.Config().Host.Code

	// "Restart": a brand-new App reading the same file.
	b := New(Options{ConfigPath: path})
	got := b.Config()
	if got.Gamertag != "ShadowOps" || got.Mode != "join" || got.Invite != c.Invite || got.ClientPort != 40000 ||
		len(got.XboxMACs) != 1 || got.Host.PublicAddr != "myhouse.duckdns.org" || got.Host.Code != code {
		t.Fatalf("settings not restored: %+v", got)
	}

	if runtime.GOOS != "windows" {
		st, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if st.Mode().Perm() != 0o600 {
			t.Errorf("settings file is %v, want only-you (0600): it holds the invite code", st.Mode().Perm())
		}
	}
}

func TestBrokenSettingsFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(`{"gamertag": "X", "ui_port": `), 0o600); err != nil {
		t.Fatal(err)
	}
	c := LoadConfig(path)
	if c.Gamertag != "" || c.UIPort != DefaultConfig().UIPort {
		t.Fatalf("broken file should give defaults, got %+v", c)
	}
	if _, err := os.Stat(path + ".broken"); err != nil {
		t.Error("broken file should be kept as config.json.broken")
	}
}

func TestResetToDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	a := New(Options{ConfigPath: path})
	c := a.Config()
	c.Gamertag, c.Mode, c.ClientPort, c.RelayOnly, c.AllowTCP = "ShadowOps", "host", 40000, true, false
	c.Host.Port, c.Host.PublicAddr = 35000, "myhouse.duckdns.org"
	if err := a.SetConfig(c); err != nil {
		t.Fatal(err)
	}
	a.NewInviteCode()
	code := a.Config().Host.Code
	def := DefaultConfig()

	// Keep identity: settings reset, invite link unchanged.
	if err := a.ResetConfig(true); err != nil {
		t.Fatal(err)
	}
	got := New(Options{ConfigPath: path}).Config() // as loaded after a restart
	if got.ClientPort != def.ClientPort || got.RelayOnly != def.RelayOnly || got.AllowTCP != def.AllowTCP {
		t.Fatalf("settings not reset: %+v", got)
	}
	if got.Gamertag != "ShadowOps" || got.Mode != "host" || got.Host.Code != code || got.Host.Port != 35000 || got.Host.PublicAddr != "myhouse.duckdns.org" {
		t.Fatalf("identity/invite not kept: %+v", got)
	}

	// Full reset: everything back to a fresh install.
	if err := a.ResetConfig(false); err != nil {
		t.Fatal(err)
	}
	got = New(Options{ConfigPath: path}).Config()
	if got.Gamertag != "" || got.Host.Code != "" || got.Host.Port != def.Host.Port || got.Mode != def.Mode {
		t.Fatalf("full reset left data: %+v", got)
	}
}
