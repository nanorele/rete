package har

import (
	"image"
	"testing"
)

func TestLayout_FileRowClickSelects(t *testing.T) {
	rig := newRig(t, harBigDoc, image.Pt(1200, 700))
	rig.s.TopTab = TabFiles
	rig.frames(2)
	if len(rig.s.Resources) < 2 {
		t.Fatalf("precondition: need >= 2 resources, got %d", len(rig.s.Resources))
	}

	sel := map[int]bool{}
	for y := float32(40); y < 200; y += 2 {
		rig.click(120, y)
		sel[rig.s.SelFile] = true
	}
	if len(sel) < 2 {
		t.Errorf("clicking the file list selected only %d distinct rows: %v", len(sel), sel)
	}
}
