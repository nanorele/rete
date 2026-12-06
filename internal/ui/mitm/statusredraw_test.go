package mitm

import (
	"image"
	"sync/atomic"
	"testing"
	"time"
)

func TestHiddenSectionStillRefreshesTheStatusBadgeSlowly(t *testing.T) {
	rig := newUIRig(t, image.Pt(1200, 800))
	rig.frames(1)
	var n atomic.Int32
	rig.s.redraw.mu.Lock()
	rig.s.redraw.fire = func() { n.Add(1) }
	rig.s.redraw.mu.Unlock()

	rig.s.SetSectionVisible(false)
	rig.s.SetStatusVisible(true)
	time.Sleep(60 * time.Millisecond)
	n.Store(0)
	stop := time.Now().Add(1100 * time.Millisecond)
	for time.Now().Before(stop) {
		rig.s.Store.Add(&Flow{Kind: FlowHTTP, Method: "GET", Host: "h.example.com", Path: "/p"})
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(600 * time.Millisecond)
	got := n.Load()
	if got == 0 {
		t.Fatal("traffic captured while another section is shown never refreshes the title-bar counter")
	}
	if got > 5 {
		t.Fatalf("background traffic redrew the window %d times in ~1.1s; it must be throttled to about two per second", got)
	}

	rig.s.SetStatusVisible(false)
	time.Sleep(600 * time.Millisecond)
	n.Store(0)
	for i := 0; i < 20; i++ {
		rig.s.Store.Add(&Flow{Kind: FlowHTTP, Method: "GET", Host: "h.example.com", Path: "/p"})
	}
	time.Sleep(700 * time.Millisecond)
	if got := n.Load(); got != 0 {
		t.Fatalf("with neither the section nor the badge shown the window was redrawn %d times", got)
	}
}
