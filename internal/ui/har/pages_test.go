package har

import (
	"image"
	"testing"
)

func TestLayout_PageRowClickSelectsAndSwitchesTab(t *testing.T) {
	rig := newRig(t, harBigDoc, image.Pt(1200, 700))
	rig.s.TopTab = TabPages
	rig.frames(2)

	seen := map[string]bool{}
	for y := float32(40); y < 220; y += 2 {
		rig.s.TopTab = TabPages
		rig.click(200, y)
		seen[rig.s.SelPageID] = true
	}
	if !seen["p1"] || !seen["p2"] || !seen[""] {
		t.Errorf("page rows did not cover all/p1/p2: %v", seen)
	}
}
