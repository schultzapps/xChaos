package realtime

import "testing"

func TestKeep(t *testing.T) {
	if err := Keep(); err != nil {
		t.Fatal(err)
	}
	if err := Keep(); err != nil { // idempotent
		t.Fatal(err)
	}
}
