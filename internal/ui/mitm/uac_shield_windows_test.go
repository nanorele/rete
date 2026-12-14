//go:build windows

package mitm

import (
	"testing"
)

func TestUACShieldPNGDecodes(t *testing.T) {
	b, err := UACShieldPNG()
	if err != nil {

		t.Skipf("UAC shield unavailable in this environment: %v", err)
	}
	if len(b) < 8 {
		t.Fatalf("too short: %d bytes", len(b))
	}

	want := []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A}
	for i := range want {
		if b[i] != want[i] {
			t.Fatalf("missing PNG signature byte %d: got 0x%02X, want 0x%02X", i, b[i], want[i])
		}
	}

	b2, err2 := UACShieldPNG()
	if err2 != err {
		t.Fatalf("second call error differs: %v vs %v", err, err2)
	}
	if &b[0] != &b2[0] {
		t.Error("expected cached identical slice header")
	}
}
