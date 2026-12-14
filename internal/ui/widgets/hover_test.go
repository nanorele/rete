package widgets

import (
	"testing"

	"github.com/nanorele/gio/io/pointer"
)

func TestP4KVRowValueCellKeepsItsWidthOnHover(t *testing.T) {
	k := newP4KV(1)
	k.frame()
	k.frame()
	if got := k.fade.Value(); got != 0 {
		t.Fatalf("setup: the delete button must start hidden, reveal %v", got)
	}
	k.move(399, 13)
	if k.del.Hovered() {
		t.Error("the delete column must not be clickable while the button is still hidden")
	}
	for i := 0; i < 2; i++ {
		k.move(395, 13)
	}
	if r := k.fade.Value(); r >= 0.5 {
		t.Fatalf("setup: after two frames the reveal must still be under 50%%, got %v", r)
	}
	if k.del.Hovered() {
		t.Error("the delete button must not be clickable below 50% reveal")
	}
	for i := 0; i < 20; i++ {
		k.move(395, 13)
	}
	if !k.del.Hovered() {
		t.Fatal("a fully revealed delete button must be hoverable")
	}
	if got := k.r.Cursor(); got != pointer.CursorPointer {
		t.Errorf("the delete button must show the hand cursor, got %v", got)
	}
	k.move(377, 13)
	if k.del.Hovered() {
		t.Error("the 2dp spacer left of the delete button belongs to the row, not to the button")
	}
	k.move(374, 13)
	if got := k.r.Cursor(); got != pointer.CursorText {
		t.Errorf("x=374 must still be the Value cell (the delete column is always reserved), cursor %v", got)
	}
}
