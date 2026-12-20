package capture

import (
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"

	"xchaos/internal/frame"
)

var macRe = regexp.MustCompile(`\b([0-9a-fA-F]{1,2}[:-]){5}[0-9a-fA-F]{1,2}\b`)

// NeighborMACs returns MACs from the PC's ARP table (router, NAS, other
// computers). xChaos treats them as local devices that no remote player
// may impersonate.
func NeighborMACs() []frame.MAC {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("/usr/sbin/arp", "-an")
	case "windows":
		root := os.Getenv("SystemRoot")
		if root == "" {
			root = `C:\Windows`
		}
		cmd = exec.Command(root+`\System32\ARP.EXE`, "-a")
	default:
		return nil
	}
	hideWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	var macs []frame.MAC
	for _, s := range macRe.FindAllString(string(out), 512) {
		parts := strings.FieldsFunc(s, func(r rune) bool { return r == ':' || r == '-' })
		if len(parts) != 6 {
			continue
		}
		var m frame.MAC
		ok := true
		for i, p := range parts {
			v, err := strconv.ParseUint(p, 16, 8)
			if err != nil {
				ok = false
				break
			}
			m[i] = byte(v)
		}
		if ok && m.IsUnicastHost() {
			macs = append(macs, m)
		}
	}
	return macs
}
