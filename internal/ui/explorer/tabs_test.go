package explorer

import (
	"testing"

	"rete/internal/browser"

	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/io/pointer"
)

func (rg *rig) middlePress(at f32.Point) {
	rg.r.Queue(
		pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: at},
		pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonTertiary, Position: at},
	)
	rg.appFrame(nil)
	rg.r.Queue(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: at})
	rg.appFrame(nil)
}

func (rg *rig) cellCentre(k int) f32.Point {
	r := rg.s.cells[k].r
	return f32.Pt(float32(p5SideW+rg.s.stripX+(r.Min.X+r.Max.X)/2), float32((r.Min.Y+r.Max.Y)/2))
}

func TestMiddleClickClosesTheTabUnderThePointerAfterAPopupWasInserted(t *testing.T) {
	rg := newRig(t)
	rg.appFrame(nil)
	tabs := p5Tabs(rg, "https://a.example/", "https://b.example/", "https://c.example/")
	at := rg.cellCentre(2)
	popup := &Tab{ProfileID: tabs[0].ProfileID, URL: "https://example.com/"}
	rg.s.post(func() {
		rg.s.Tabs = append(rg.s.Tabs[:1], append([]*Tab{popup}, rg.s.Tabs[1:]...)...)
	})
	rg.middlePress(at)
	var left []string
	for _, tb := range rg.s.Tabs {
		left = append(left, tb.URL)
	}
	if len(rg.s.Tabs) != 3 || !tabs[2].closed || tabs[1].closed {
		t.Errorf("a middle click on c.example in the frame a popup was inserted before it left %v, want a.example, the popup and b.example", left)
	}
}

func TestMiddleClickOnAWindowTabThatWentAwayClosesNothing(t *testing.T) {
	fakeSessions(t)
	rg := newRig(t)
	rg.appFrame(nil)
	tabs := p5Tabs(rg, "https://a.example/", "https://b.example/")
	tabs[1].sess, tabs[1].page = new(browser.Session), &browser.Page{ID: "window"}
	rg.s.applyTabs(tabs[1], []browser.WindowTab{{Title: "One", Active: true}, {Title: "Two"}, {Title: "Three"}})
	rg.appFrame(nil)
	if len(rg.s.cells) != 4 {
		t.Fatalf("cells = %d, want 4", len(rg.s.cells))
	}
	at := rg.cellCentre(3)
	rg.s.post(func() {
		rg.s.applyTabs(tabs[1], []browser.WindowTab{{Title: "One", Active: true}, {Title: "Two"}})
	})
	rg.middlePress(at)
	if len(rg.s.Tabs) != 2 || tabs[1].closed {
		t.Fatalf("a middle click on a browser tab that had just gone away closed the whole window: %d tabs left", len(rg.s.Tabs))
	}
	if len(tabs[1].wins) != 2 {
		t.Errorf("the click closed another browser tab: %d left, want 2", len(tabs[1].wins))
	}

	rg.appFrame(nil)
	if len(rg.s.cells) != 3 {
		t.Fatalf("cells = %d, want 3", len(rg.s.cells))
	}
	at = rg.cellCentre(2)
	rg.s.post(func() {
		rg.s.applyTabs(tabs[1], []browser.WindowTab{{Title: "One", Active: true}})
	})
	rg.middlePress(at)
	if len(rg.s.Tabs) != 2 || tabs[1].closed {
		t.Errorf("a middle click on the second browser tab closed the window when only the first one was left")
	}
}
