//go:build windows

package winsetup

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"xchaos/internal/winutil"
)

const uninstallKey = `Software\Microsoft\Windows\CurrentVersion\Uninstall\xChaos`

// installDir is the per-user programs folder Windows itself uses for
// per-user apps: %LOCALAPPDATA%\Programs\xChaos.
func installDir() (string, error) {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		var err error
		if base, err = os.UserCacheDir(); err != nil {
			return "", err
		}
	}
	return filepath.Join(base, "Programs", "xChaos"), nil
}

func shortcutPath() (string, error) {
	appData, err := os.UserConfigDir() // %APPDATA%
	if err != nil {
		return "", err
	}
	return filepath.Join(appData, "Microsoft", "Windows", "Start Menu", "Programs", "xChaos.lnk"), nil
}

func samePath(a, b string) bool { return strings.EqualFold(filepath.Clean(a), filepath.Clean(b)) }

// Run makes sure xChaos runs from its installed location. It returns true
// when it started the installed copy, in which case this process should exit
// at once. On any problem it logs it and returns false, so the downloaded
// copy simply runs as before.
func Run(o Options) bool {
	logf := o.Logf
	if logf == nil {
		logf = func(string, ...interface{}) {}
	}
	dir, err := installDir()
	if err != nil {
		logf("self-install: %v", err)
		return false
	}
	target := filepath.Join(dir, "xChaos.exe")
	self, err := os.Executable()
	if err != nil {
		logf("self-install: %v", err)
		return false
	}
	if s, err := filepath.EvalSymlinks(self); err == nil {
		self = s
	}
	if samePath(self, target) {
		return false // already the installed copy
	}

	installed := exeVersion(target)
	if installed != "" && compareVersions(o.Version, installed) <= 0 {
		// The installed copy is the same version or newer: use it.
		ensureShortcut(target, dir, logf)
		return launch(target, dir, o.Args, logf)
	}

	// Fresh install, or an update. A running xChaos (any copy) must quit
	// first so its file can be replaced and the new one can take its port.
	stopRunning(o.SessionFile, logf)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		logf("self-install: %v", err)
		return false
	}
	if err := copyFile(self, target); err != nil {
		logf("self-install: copying to %s: %v", dir, err)
		return false
	}
	ensureShortcut(target, dir, logf)
	if err := writeUninstallEntry(target, dir, o.Version); err != nil {
		logf("self-install: Apps & features entry: %v", err)
	}
	logf("self-install: installed xChaos %s in %s", o.Version, dir)
	return launch(target, dir, append([]string{"--installed"}, o.Args...), logf)
}

// exeVersion asks an xChaos program for its version ("" if missing or unreadable).
func exeVersion(path string) string {
	if _, err := os.Stat(path); err != nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "version")
	winutil.Hide(cmd)
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return versionFromOutput(string(out))
}

// copyFile copies via a temporary file and a rename, retrying while the old
// copy is still being released by Windows.
func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".new"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	for i := 0; ; i++ {
		err = os.Rename(tmp, dst) // replaces dst on Windows
		if err == nil || i == 20 {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}

func ensureShortcut(target, dir string, logf func(string, ...interface{})) {
	lnk, err := shortcutPath()
	if err != nil {
		logf("self-install: shortcut: %v", err)
		return
	}
	if _, err := os.Stat(lnk); err == nil {
		return
	}
	os.MkdirAll(filepath.Dir(lnk), 0o755)
	_, err = winutil.PowerShell(context.Background(),
		`$s = (New-Object -ComObject WScript.Shell).CreateShortcut($env:XC_LNK); `+
			`$s.TargetPath = $env:XC_EXE; $s.WorkingDirectory = $env:XC_DIR; `+
			`$s.Description = 'xChaos: Xbox System Link over the internet'; $s.Save()`,
		"XC_LNK="+lnk, "XC_EXE="+target, "XC_DIR="+dir)
	if err != nil {
		logf("self-install: Start menu shortcut: %v", err)
	}
}

// writeUninstallEntry lists xChaos in Settings > Apps (per user).
func writeUninstallEntry(target, dir, version string) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, uninstallKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	size := uint32(0)
	if fi, err := os.Stat(target); err == nil {
		size = uint32(fi.Size() / 1024)
	}
	for name, v := range map[string]string{
		"DisplayName":     "xChaos",
		"DisplayVersion":  version,
		"Publisher":       "xChaos",
		"DisplayIcon":     target,
		"InstallLocation": dir,
		"UninstallString": `"` + target + `" uninstall`,
		"URLInfoAbout":    "https://github.com/schultzapps/xChaos",
	} {
		if err := k.SetStringValue(name, v); err != nil {
			return err
		}
	}
	k.SetDWordValue("NoModify", 1)
	k.SetDWordValue("NoRepair", 1)
	k.SetDWordValue("EstimatedSize", size)
	return nil
}

func launch(target, dir string, args []string, logf func(string, ...interface{})) bool {
	cmd := exec.Command(target, args...)
	cmd.Dir = dir
	if err := cmd.Start(); err != nil {
		logf("self-install: starting %s: %v", target, err)
		return false
	}
	cmd.Process.Release()
	return true
}

type session struct {
	Port  int    `json:"port"`
	Token string `json:"token"`
	PID   int    `json:"pid"`
}

// stopRunning asks a running xChaos to quit (as the console's Quit button
// does) and waits for it to exit.
func stopRunning(sessionFile string, logf func(string, ...interface{})) {
	b, err := os.ReadFile(sessionFile)
	if err != nil {
		return
	}
	var s session
	if json.Unmarshal(b, &s) != nil || s.Port == 0 || s.Token == "" {
		return
	}
	req, _ := http.NewRequest("POST", fmt.Sprintf("http://127.0.0.1:%d/api/quit", s.Port), nil)
	req.Header.Set("X-xChaos", "1")
	req.AddCookie(&http.Cookie{Name: "xchaos_session", Value: s.Token})
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		return // not running
	}
	resp.Body.Close()
	logf("self-install: asked the running xChaos to quit")
	if s.PID <= 0 {
		time.Sleep(3 * time.Second)
		return
	}
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(s.PID))
	if err != nil {
		return // already gone
	}
	defer windows.CloseHandle(h)
	windows.WaitForSingleObject(h, 15000)
}

// Installed reports whether this process is the installed copy, which can
// uninstall itself.
func Installed() bool {
	dir, err := installDir()
	if err != nil {
		return false
	}
	self, err := os.Executable()
	return err == nil && samePath(self, filepath.Join(dir, "xChaos.exe"))
}

// Uninstall removes the installed program, its Start menu shortcut and its
// Apps & features entry. Settings are kept, so reinstalling brings back the
// gamertag and codes.
//
// From Windows' Apps settings (ask true) it asks first, closes a running
// xChaos and confirms when done. From the console (ask false) the user has
// already confirmed, and the running app quits straight after.
func Uninstall(sessionFile string, ask bool) error {
	dir, err := installDir()
	if err != nil {
		return err
	}
	if ask {
		if messageBox("Uninstall xChaos?\n\nYour settings (gamertag, join codes) stay on this PC, so reinstalling brings them back.",
			windows.MB_YESNO|windows.MB_ICONQUESTION) != idYes {
			return nil
		}
		stopRunning(sessionFile, func(string, ...interface{}) {})
	}
	if lnk, err := shortcutPath(); err == nil {
		os.Remove(lnk)
	}
	registry.DeleteKey(registry.CURRENT_USER, uninstallKey)

	self, _ := os.Executable()
	if !strings.HasPrefix(strings.ToLower(filepath.Clean(self)), strings.ToLower(filepath.Clean(dir))+`\`) {
		os.RemoveAll(dir)
	} else {
		// This program is inside the folder and can't delete itself while it
		// runs: a hidden cmd.exe retries for ~20 s until the folder is gone.
		cmd := exec.Command(filepath.Join(winutil.System32(), "cmd.exe"))
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000,
			CmdLine: `/c for /l %i in (1,1,10) do (ping -n 3 127.0.0.1 >nul & rmdir /s /q "` + dir + `" 2>nul & if not exist "` + dir + `" exit)`}
		if err := cmd.Start(); err != nil {
			return err
		}
		cmd.Process.Release()
	}
	if ask {
		messageBox("xChaos was uninstalled.", windows.MB_OK|windows.MB_ICONINFORMATION)
	}
	return nil
}

const idYes = 6 // IDYES

func messageBox(text string, flags uint32) int32 {
	t, _ := windows.UTF16PtrFromString(text)
	c, _ := windows.UTF16PtrFromString("xChaos")
	r, _ := windows.MessageBox(0, t, c, flags)
	return r
}
