//go:build windows

package winutil

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSignerOfSignedPrograms(t *testing.T) {
	pf := os.Getenv("ProgramFiles")
	checked := 0
	for _, c := range []struct{ path, signer string }{
		{filepath.Join(pf, "PowerShell", "7", "pwsh.exe"), "Microsoft"},
		{filepath.Join(pf, "Git", "cmd", "git.exe"), ""},
		{filepath.Join(pf, "Google", "Chrome", "Application", "chrome.exe"), "Google"},
	} {
		if _, err := os.Stat(c.path); err != nil {
			continue
		}
		signer, err := Signer(c.path)
		if err != nil {
			t.Errorf("%s: %v", c.path, err)
			continue
		}
		t.Logf("%s is signed by %q", c.path, signer)
		if signer == "" || !strings.Contains(signer, c.signer) {
			t.Errorf("%s: signer %q, want one containing %q", c.path, signer, c.signer)
		}
		checked++
	}
	if checked == 0 {
		if os.Getenv("CI") != "" {
			t.Fatal("no signed program found to check")
		}
		t.Skip("no known signed program on this PC")
	}
}

func TestSignerRejectsUnsigned(t *testing.T) {
	self, err := os.Executable() // test programs aren't signed
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Signer(self); !errors.Is(err, ErrNotTrusted) {
		t.Fatalf("Signer(unsigned) = %v, want ErrNotTrusted", err)
	}
	// A signed program changed by one byte must fail too.
	pwsh := filepath.Join(os.Getenv("ProgramFiles"), "PowerShell", "7", "pwsh.exe")
	b, err := os.ReadFile(pwsh)
	if err != nil {
		t.Skip("pwsh.exe not installed")
	}
	b[len(b)/3] ^= 0xff
	bad := filepath.Join(t.TempDir(), "changed.exe")
	if err := os.WriteFile(bad, b, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Signer(bad); !errors.Is(err, ErrNotTrusted) {
		t.Fatalf("Signer(changed) = %v, want ErrNotTrusted", err)
	}
}
