package portmap

import (
	"context"
	"os"
	"testing"
	"time"

	"xchaos/internal/capture"
)

// TestProbeRealRouter checks discovery against the real router, read-only:
// it asks for the router's internet address and never adds a mapping.
// Run with XCHAOS_PROBE=1.
func TestProbeRealRouter(t *testing.T) {
	if os.Getenv("XCHAOS_PROBE") == "" {
		t.Skip("set XCHAOS_PROBE=1 to probe the real router (read-only)")
	}
	list, _ := capture.List()
	var local, gw string
	for _, i := range list {
		if i.Gateway && len(i.IPs) > 0 {
			local, gw = i.IPs[0], i.GatewayIP
		}
	}
	t.Logf("default route: this PC %s, router %s", local, gw)
	if gw == "" {
		t.Fatal("no router address found")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if ext, err := natpmpExternal(parseIP4(gw)); err == nil {
		t.Logf("NAT-PMP: supported; router reports internet address class %q", Classify(ext))
	} else {
		t.Logf("NAT-PMP: %v", err)
	}
	locs := discover(ctx, parseIP4(local), parseIP4(gw))
	t.Logf("UPnP: %d device(s) answered", len(locs))
	for _, loc := range locs {
		ctrl, svc, err := findWANService(ctx, loc)
		if err != nil {
			t.Logf("  %s: %v", loc, err)
			continue
		}
		r, err := soap(ctx, ctrl, svc, "GetExternalIPAddress", nil)
		if err != nil {
			t.Logf("  gateway service %s: %v", svc, err)
			continue
		}
		t.Logf("  gateway service %s works; internet address class %q", svc, Classify(r["NewExternalIPAddress"]))
	}
}
