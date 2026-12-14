package mitm

import (
	"image"
	"strings"
	"testing"

	"github.com/nanorele/gio/layout"
)

func TestChromeEdgeAndFirefoxSteps(t *testing.T) {
	for _, installed := range []bool{true, false} {
		steps := chromeEdgeSteps(installed)
		if len(steps) == 0 {
			t.Errorf("expected chromeEdgeSteps non-empty for %v", installed)
		}
		joined := strings.ToLower(strings.Join(steps, " "))
		if installed && !strings.Contains(joined, "trusted") {
			t.Errorf("installed=true should mention trusted")
		}
		if !installed && !strings.Contains(joined, "install") {
			t.Errorf("installed=false should mention install")
		}
	}
	ff := firefoxSteps()
	if len(ff) < 3 {
		t.Errorf("firefoxSteps too short: %d", len(ff))
	}
	if !strings.Contains(strings.ToLower(strings.Join(ff, " ")), "firefox") {
		t.Errorf("firefoxSteps should mention firefox")
	}
}

func TestP17_CAStatusLineIsNotCutOff(t *testing.T) {
	rig := newUIRig(t, image.Pt(1200, 800))
	rig.pinFont()
	rig.sidebarFrame()
	lay := func(ca *CA) int {
		gtx := rig.gtx()
		gtx.Constraints = layout.Constraints{Max: image.Pt(173, 1<<20)}
		return rig.s.caStatusLine(gtx, ca, false).Size.Y
	}
	short := lay(nil)
	long := lay(&CA{})
	if long <= short {
		t.Errorf("status %q is forced onto one %dpx line in a 173px card and gets cut off", "Generated — not installed in trust store", long)
	}
}
