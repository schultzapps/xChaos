//go:build windows

package capture

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// TestDownloadNpcap fetches the real installer from npcap.com and checks its
// signature, as the Install Npcap button does. It needs the internet, so it
// runs only when XCHAOS_NETWORK_TESTS is set (CI sets it).
func TestDownloadNpcap(t *testing.T) {
	if os.Getenv("XCHAOS_NETWORK_TESTS") == "" {
		t.Skip("set XCHAOS_NETWORK_TESTS=1 to download Npcap")
	}
	path, err := downloadNpcap(context.Background(), func(s string) { t.Log(s) })
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(filepath.Dir(path))
	t.Logf("downloaded and verified %s", path)
}
