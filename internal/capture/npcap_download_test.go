package capture

import "testing"

func TestLatestNpcapFile(t *testing.T) {
	page := []byte(`<a href="dist/npcap-1.90.exe">Npcap 1.90 installer</a>
		<a href="https://npcap.com/dist/npcap-1.100.exe">future</a>
		<a href="dist/npcap-1.79.exe">old</a>
		<a href="https://evil.example/dist/npcap-9.99.exe">elsewhere</a>
		<a href="dist/npcap-1.90-oem.exe">oem</a>`)
	got, err := latestNpcapFile(page)
	if err != nil || got != "npcap-1.100.exe" {
		t.Fatalf("got %q, %v", got, err)
	}
	if _, err := latestNpcapFile([]byte("<html>maintenance</html>")); err == nil {
		t.Fatal("expected an error when no installer is linked")
	}
}

func TestTrustedNpcapSigner(t *testing.T) {
	for name, want := range map[string]bool{
		"Nmap Software LLC": true, "Insecure.Com LLC": true,
		"nmap software llc": false, "Nmap Software LLC Evil": false, "": false,
	} {
		if trustedNpcapSigner(name) != want {
			t.Errorf("%q: want %v", name, want)
		}
	}
}
