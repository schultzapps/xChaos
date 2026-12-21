//go:build windows

package capture

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/windows"

	"xchaos/internal/winutil"
)

// CanInstallNpcap reports whether InstallNpcap is available.
func CanInstallNpcap() bool { return true }

// NpcapInstalled reports whether Npcap's wpcap.dll is present.
func NpcapInstalled() bool {
	for _, p := range wpcapPaths() {
		if _, err := os.Stat(p); err == nil {
			return true
		}
	}
	return false
}

// InstallNpcap downloads the newest Npcap installer from npcap.com, checks
// that Windows trusts its signature and that Nmap Software signed it, then
// opens it. Windows asks the user for permission (UAC) and the user clicks
// through Npcap's own installer. step reports progress for the console.
func InstallNpcap(ctx context.Context, step func(string)) error {
	path, err := downloadNpcap(ctx, step)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)

	step("Opening Npcap's installer…")
	verb, _ := windows.UTF16PtrFromString("open")
	file, _ := windows.UTF16PtrFromString(path)
	cwd, _ := windows.UTF16PtrFromString(dir)
	if err := windows.ShellExecute(0, verb, file, nil, cwd, windows.SW_SHOWNORMAL); err != nil {
		os.RemoveAll(dir)
		if errors.Is(err, windows.ERROR_CANCELLED) {
			return errors.New("Windows didn't get permission to install Npcap (you clicked No). Try again and click Yes")
		}
		return fmt.Errorf("couldn't open the installer: %v", err)
	}
	return nil // the installer file stays in the temp folder while it runs
}

// downloadNpcap fetches the newest installer into a new temp folder and
// checks its signature. It returns the installer's path.
func downloadNpcap(ctx context.Context, step func(string)) (string, error) {
	client := &http.Client{
		Timeout: 3 * time.Minute,
		CheckRedirect: func(r *http.Request, via []*http.Request) error {
			if r.URL.Scheme != "https" || r.URL.Hostname() != "npcap.com" || len(via) > 3 {
				return errors.New("unexpected redirect away from npcap.com")
			}
			return nil
		},
	}
	get := func(url string, max int64) ([]byte, error) {
		req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
		if err != nil {
			return nil, err
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, fmt.Errorf("couldn't reach npcap.com: %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			return nil, fmt.Errorf("npcap.com answered %s", resp.Status)
		}
		b, err := io.ReadAll(io.LimitReader(resp.Body, max+1))
		if err != nil {
			return nil, fmt.Errorf("download interrupted: %v", err)
		}
		if int64(len(b)) > max {
			return nil, errors.New("the download from npcap.com was unexpectedly large")
		}
		return b, nil
	}

	step("Finding the latest Npcap on npcap.com…")
	page, err := get(npcapSite, 2<<20)
	if err != nil {
		return "", err
	}
	name, err := latestNpcapFile(page)
	if err != nil {
		return "", err
	}
	step("Downloading " + name + "…")
	exe, err := get(npcapDist+name, 50<<20)
	if err != nil {
		return "", err
	}
	if !bytes.HasPrefix(exe, []byte("MZ")) {
		return "", errors.New("npcap.com didn't send a Windows program")
	}
	dir, err := os.MkdirTemp("", "xchaos-npcap-")
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, exe, 0o600); err != nil {
		os.RemoveAll(dir)
		return "", err
	}

	step("Checking the installer's digital signature…")
	if err := checkNpcapSignature(path); err != nil {
		os.RemoveAll(dir)
		return "", err
	}
	return path, nil
}

// checkNpcapSignature asks Windows whether the file's signature is valid
// and who signed it.
func checkNpcapSignature(path string) error {
	signer, err := winutil.Signer(path)
	if errors.Is(err, winutil.ErrNotTrusted) {
		return errors.New("Windows doesn't trust the downloaded installer's signature, so xChaos didn't run it. Install Npcap yourself from npcap.com")
	}
	if err != nil {
		return fmt.Errorf("couldn't check the installer's signature (%v). Install Npcap yourself from npcap.com", err)
	}
	if !trustedNpcapSigner(signer) {
		return fmt.Errorf("the downloaded installer is signed by %q, not by Nmap Software, so xChaos didn't run it", signer)
	}
	return nil
}
