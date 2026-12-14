package mitm

import (
	"image"
	"testing"
	"time"
)

func TestUILayout_StatusBarVariants(t *testing.T) {
	banners := []string{
		"", "Proxy listening on 127.0.0.1:8080",
		"Start failed: address in use",
		"Administrator privileges required",
		"something neutral",
	}
	for _, b := range banners {
		rig := newUIRig(t, image.Pt(1200, 700))
		rig.s.StatusBanner = b
		if d := rig.frames(2); d.Size.Y <= 0 {
			t.Errorf("banner %q produced no dimensions", b)
		}
	}
}

func TestB4_CAButtonsIgnoreClicksWhileAJobRuns(t *testing.T) {
	resetTrustFakes()
	t.Cleanup(resetTrustFakes)
	testAdmin.Store(true)
	testTrustByCN.Store(true)
	rig := newUIRig(t, image.Pt(1300, 900))
	rig.pinFont()
	rig.s.SecTargetsOpen, rig.s.SecTLSOpen = false, true
	rig.sidebarFrames(2)
	block := make(chan struct{})
	if !rig.s.startCAJob("Working…", func() caJobResult { <-block; return caJobResult{banner: "done"} }) {
		t.Fatal("precondition: job did not start")
	}
	rig.sidebarFrames(1)
	rig.s.RemoveCABtn.Click()
	rig.s.InstallCABtn.Click()
	rig.s.GenCABtn.Click()
	rig.sidebarFrames(2)
	close(block)
	waitCAIdle(t, rig)
	if calls := trustCalls(); len(calls) != 0 {
		t.Errorf("clicks during a running CA job reached the trust store: %v", calls)
	}
	if rig.s.Proxy.CA() != nil {
		t.Error("a Generate click during a running CA job was queued and executed")
	}
	if rig.s.CABanner != "done" {
		t.Errorf("banner = %q, want the running job's own result", rig.s.CABanner)
	}
}

func TestP17_StatusStripSchedulesItsOwnExpiry(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 800))
	rig.pinFont()
	rig.frames(2)
	rig.s.StatusBanner = "Copied to clipboard"
	rig.frame()
	at, ok := rig.r.WakeupTime()
	if !ok {
		t.Fatal("a non-error status message schedules no frame for its own expiry")
	}
	if d := at.Sub(rig.now); d <= 0 || d > statusTTL+time.Second {
		t.Errorf("expiry frame scheduled %v ahead, want about %v", d, statusTTL)
	}
	rig.now = rig.now.Add(statusTTL + time.Second)
	rig.frames(2)
	if rig.s.StatusBanner != "" {
		t.Errorf("status message %q did not expire", rig.s.StatusBanner)
	}
}

func TestP4B18_StatusBannerLeavesSmoothly(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 800))
	rig.pinFont()
	rig.frames(2)
	rig.s.StatusBanner = "Copied to clipboard"
	full := rig.statusFrame().Size.Y
	if full <= 0 {
		t.Fatal("precondition: the banner must be drawn")
	}
	rig.now = rig.now.Add(statusTTL)
	var hs []int
	start := rig.now
	for i := 0; i < 40; i++ {
		rig.r.WakeupTime()
		h := rig.statusFrame().Size.Y
		hs = append(hs, h)
		if h == 0 {
			break
		}
		at, ok := rig.r.WakeupTime()
		if !ok || at.After(rig.now.Add(20*time.Millisecond)) {
			t.Fatalf("frame %d of the leave animation (height %d) schedules no next frame: the banner would freeze half gone", i, h)
		}
	}
	if rig.s.StatusBanner != "" {
		t.Errorf("the expired message is still set: %q", rig.s.StatusBanner)
	}
	if len(hs) < 4 {
		t.Fatalf("the banner went from %dpx to nothing in %d frame(s) %v: the body below jumps by its height", full, len(hs), hs)
	}
	if hs[len(hs)-1] != 0 {
		t.Fatalf("the banner never finished leaving: heights %v", hs)
	}
	prev := full
	for i, h := range hs {
		if h > prev {
			t.Errorf("height grows during the leave animation at frame %d: %v", i, hs)
		}
		if step := prev - h; step > full/2 {
			t.Errorf("height jumps by %dpx at frame %d of the leave animation: %v", step, i, hs)
		}
		prev = h
	}
	if d := rig.now.Sub(start); d < 100*time.Millisecond || d > 300*time.Millisecond {
		t.Errorf("the leave animation took %v, want about 150ms", d)
	}
	rig.r.WakeupTime()
	rig.statusFrame()
	if at, ok := rig.r.WakeupTime(); ok {
		t.Errorf("with the banner gone a frame is still scheduled (%v ahead): idle redraw loop", at.Sub(rig.now))
	}
}

func TestRemoveTrustJobTargetsTheGivenCA(t *testing.T) {
	resetTrustFakes()
	t.Cleanup(resetTrustFakes)
	ca := &CA{}
	res := removeTrustJob(ca, "removed")
	if res.banner != "removed" {
		t.Fatalf("banner = %q", res.banner)
	}
	testTrustMu.Lock()
	got := testTrustRemoved
	testTrustMu.Unlock()
	if got != ca {
		t.Fatal("the removal job must hand the profile CA to the trust store removal")
	}
}
