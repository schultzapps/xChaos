package app

import (
	"encoding/json"
	"strings"
	"testing"

	"xchaos/internal/client"
)

// The console reads alerts as a list. With no problems, a nil slice would
// encode as null, and the console stopped redrawing entirely.
func TestNoAlertsEncodeAsEmptyList(t *testing.T) {
	s := client.Snapshot{State: client.StateConnected}
	for name, al := range map[string][]Alert{
		"connected": buildAlerts(&s, nil, false, Config{Gamertag: "x"}),
		"stopped":   (&App{}).stoppedAlerts(Config{Gamertag: "x"}),
	} {
		b, err := json.Marshal(struct {
			Alerts []Alert `json:"alerts"`
		}{al})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(b), `"alerts":[`) {
			t.Errorf("%s: alerts encoded as %s, want a list", name, b)
		}
	}
}
