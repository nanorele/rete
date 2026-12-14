package mitm

import (
	"image"
	"testing"
)

func TestAudit13_ModalCardClickDoesNotDismiss(t *testing.T) {
	rig := newUIRig(t, image.Pt(1200, 800))
	rig.pinFont()
	seedFlows(rig.s)
	rig.s.ClearConfirmOpen = true
	rig.frames(2)
	l, ok := findLabelPrefix(rig.labels(), "Clear ")
	if !ok {
		t.Fatal("clear-confirm title not on screen")
	}
	rig.click(float32(l.bounds.Min.X+20), float32(l.bounds.Min.Y+6))
	if !rig.s.ClearConfirmOpen {
		t.Error("clicking the text of the confirmation card closed it")
	}
	rig.click(10, 10)
	if rig.s.ClearConfirmOpen {
		t.Error("clicking outside the confirmation card must still close it")
	}

	rig.s.AnnotateOpen = true
	rig.s.AnnotateFlowID = rig.s.Store.Snapshot()[0].ID
	rig.frames(2)
	a := mustLabel(t, rig.labels(), "Annotate flow")
	rig.click(float32(a.bounds.Min.X+20), float32(a.bounds.Min.Y+6))
	if !rig.s.AnnotateOpen {
		t.Error("clicking the title of the annotate card closed it")
	}
}
