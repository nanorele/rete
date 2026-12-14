package mitm

import (
	"image"
	"testing"
)

func TestExportCA_NoCA(t *testing.T) {
	rig := newUIRig(t, image.Pt(1200, 700))
	rig.s.exportCA(false)
	if rig.s.CABanner != "Generate a CA first" {
		t.Errorf("banner = %q", rig.s.CABanner)
	}
}
