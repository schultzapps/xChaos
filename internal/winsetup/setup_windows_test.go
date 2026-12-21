//go:build windows

package winsetup

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

// TestMain lets the test program act as an installed xChaos that
// uninstalls itself (see TestUninstallRemovesRunningProgram).
func TestMain(m *testing.M) {
	if park := os.Getenv("XCHAOS_TEST_UNINSTALL"); park != "" {
		self, _ := os.Executable()
		if err := removeInstallDir(filepath.Dir(self), self, park); err != nil {
			os.Stderr.WriteString(err.Error())
			os.Exit(3)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestShortcut(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "My Apps", "xChaos.exe")
	os.MkdirAll(filepath.Dir(target), 0o755)
	if err := os.WriteFile(target, []byte("MZ"), 0o755); err != nil {
		t.Fatal(err)
	}
	lnk := filepath.Join(dir, "Start Menu", "xChaos.lnk")
	os.MkdirAll(filepath.Dir(lnk), 0o755)
	if err := createShortcut(lnk, target, filepath.Dir(target), "xChaos test"); err != nil {
		t.Fatal(err)
	}
	got, err := shortcutTarget(lnk)
	if err != nil {
		t.Fatal(err)
	}
	if !samePath(longPath(got), longPath(target)) {
		t.Fatalf("shortcut starts %q, want %q", got, target)
	}
}

// An installed xChaos is running from the folder it deletes, and the folder
// is also its current folder (the Start menu shortcut starts it there).
func TestUninstallRemovesRunningProgram(t *testing.T) {
	tmp := t.TempDir()
	inst := filepath.Join(tmp, "Programs", "xChaos")
	park := filepath.Join(tmp, "Temp")
	for _, d := range []string{inst, park} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	self, _ := os.Executable()
	exe := filepath.Join(inst, "xChaos.exe")
	copyTo(t, self, exe)
	os.WriteFile(filepath.Join(inst, "xChaos.exe.new"), []byte("x"), 0o600)

	cmd := exec.Command(exe)
	cmd.Dir = inst
	cmd.Env = append(os.Environ(), "XCHAOS_TEST_UNINSTALL="+park)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("uninstall: %v %s", err, out)
	}
	if _, err := os.Stat(inst); !os.IsNotExist(err) {
		t.Fatalf("install folder still there (%v)", err)
	}
	left, _ := filepath.Glob(filepath.Join(park, leftoverPrefix+"*.exe"))
	if len(left) != 1 {
		t.Fatalf("parked programs: %v, want 1", left)
	}
}

func TestWithin(t *testing.T) {
	for _, c := range []struct {
		path, dir string
		want      bool
	}{
		{`C:\Users\a\AppData\Local\Programs\xChaos\xChaos.exe`, `C:\Users\a\AppData\Local\Programs\xChaos`, true},
		{`c:\users\A\appdata\local\programs\XCHAOS`, `C:\Users\a\AppData\Local\Programs\xChaos`, true},
		{`C:\Users\a\AppData\Local\Programs\xChaos2\x.exe`, `C:\Users\a\AppData\Local\Programs\xChaos`, false},
		{`C:\Users\a\Downloads\xChaos.exe`, `C:\Users\a\AppData\Local\Programs\xChaos`, false},
	} {
		if got := within(c.path, c.dir); got != c.want {
			t.Errorf("within(%s, %s) = %v", c.path, c.dir, got)
		}
	}
}

// longPath expands short 8.3 names (C:\Users\RUNNER~1) to full ones.
func longPath(p string) string {
	in, err := windows.UTF16PtrFromString(p)
	if err != nil {
		return p
	}
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n, err := windows.GetLongPathName(in, &buf[0], uint32(len(buf)))
	if err != nil || n == 0 || int(n) > len(buf) {
		return p
	}
	return windows.UTF16ToString(buf[:n])
}

func copyTo(t *testing.T, src, dst string) {
	in, err := os.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(out, in); err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
}
