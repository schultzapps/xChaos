package capture

import (
	"errors"
	"regexp"
	"strconv"
)

// Npcap can't be bundled with xChaos (its free license forbids
// redistribution), so on Windows xChaos can fetch the official installer
// from npcap.com and open it for the user. These parts are shared with the
// tests on every OS; the download itself is in npcapinstall_windows.go.

const (
	npcapSite = "https://npcap.com/"
	npcapDist = "https://npcap.com/dist/"
)

// npcapSigners are the publishers whose Authenticode signature is accepted
// on the downloaded installer (the current one, and the company's former name).
var npcapSigners = []string{"Nmap Software LLC", "Insecure.Com LLC"}

var npcapLink = regexp.MustCompile(`href="(?:https://npcap\.com/)?dist/(npcap-(\d{1,3})\.(\d{1,3})\.exe)"`)

// latestNpcapFile finds the newest installer linked from npcap.com's home
// page, e.g. "npcap-1.90.exe".
func latestNpcapFile(page []byte) (string, error) {
	best, bmaj, bmin := "", -1, -1
	for _, m := range npcapLink.FindAllSubmatch(page, -1) {
		maj, _ := strconv.Atoi(string(m[2]))
		min, _ := strconv.Atoi(string(m[3]))
		if maj > bmaj || (maj == bmaj && min > bmin) {
			best, bmaj, bmin = string(m[1]), maj, min
		}
	}
	if best == "" {
		return "", errors.New("couldn't find the Npcap installer on npcap.com")
	}
	return best, nil
}

// trustedNpcapSigner reports whether name is one of the expected publishers.
func trustedNpcapSigner(name string) bool {
	for _, s := range npcapSigners {
		if name == s {
			return true
		}
	}
	return false
}
