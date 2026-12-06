package titlebar

import (
	"testing"

	"rete/internal/ui/theme"

	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/io/pointer"
)

func TestMITMBadgeIsDimAndReadableInEveryTheme(t *testing.T) {
	saved := theme.Registry[0].Palette
	t.Cleanup(func() { theme.Apply(saved) })
	for _, def := range theme.Registry {
		theme.Apply(def.Palette)
		theme.ApplyMethod(theme.MethodFor(theme.Bg))
		for _, active := range []bool{true, false} {
			for _, hovered := range []bool{false, true} {
				fill, edge, fg, dot := mitmBadgeColors(active, hovered)
				if r := theme.ContrastRatio(fg, fill); r < 4.5 {
					t.Errorf("%s active=%v hover=%v: label contrast %.2f on its fill, want >= 4.5", def.ID, active, hovered, r)
				}
				if r := theme.ContrastRatio(dot, fill); r < 3 {
					t.Errorf("%s active=%v hover=%v: status dot contrast %.2f, want >= 3", def.ID, active, hovered, r)
				}
				if r := theme.ContrastRatio(fill, theme.Bg); r > 1.8 {
					t.Errorf("%s active=%v hover=%v: the badge fill stands %.2f:1 off the title bar, it must stay a quiet tint (<= 1.8)", def.ID, active, hovered, r)
				}
				if edge == fill {
					t.Errorf("%s active=%v hover=%v: the badge has no visible edge", def.ID, active, hovered)
				}
			}
		}
		if on, _, _, _ := mitmBadgeColors(true, false); on == theme.Bg {
			t.Errorf("%s: the active badge is not tinted at all", def.ID)
		}
	}
}

func badgeSpan(t *testing.T, rg *rig) (int, int) {
	t.Helper()
	first, last := -1, -1
	for x := 150; x < rg.sz.X-250; x += 2 {
		if _, ok := rg.r.ActionAt(f32.Pt(float32(x), 15)); ok {
			if first < 0 {
				first = x
			}
			last = x
		}
	}
	return first, last
}

func TestTitleBarBadgesAreClientAreaForTheWindowHitTest(t *testing.T) {
	rg := newRig(t, 1400)
	rg.b.MITMShow = true
	rg.b.MITMActive = true
	rg.b.MITMLink = true
	rg.b.MITMAddr = "127.0.0.1:8080"
	rg.frames(2)
	first, last := badgeSpan(t, rg)
	if first < 0 {
		t.Fatal("no point of the MITM badge is registered as client area: the window treats it as caption, so it gets neither hover nor clicks")
	}
	if last-first < 100 {
		t.Fatalf("only %dpx of the MITM badge are client area", last-first)
	}
	if a, ok := rg.r.ActionAt(f32.Pt(float32(first-6), 15)); ok {
		t.Fatalf("the strip left of the badge must stay a caption drag zone, got action %v", a)
	}

	rg = newRig(t, 1400)
	rg.b.NetActive = true
	rg.frames(2)
	first, last = badgeSpan(t, rg)
	if first < 0 {
		t.Fatal("the network-limit pause/cancel buttons are not client area: the window treats them as caption, they cannot be clicked")
	}
	if got := last - first; got < 30 || got > 60 {
		t.Fatalf("client area of the network badge spans %dpx, want just its two 22dp buttons", got)
	}
}

func TestMITMBadgeIsAStatusOnlyInsideItsOwnSection(t *testing.T) {
	rg := newRig(t, 1400)
	calls := 0
	rg.b.MITMShow = true
	rg.b.MITMActive = true
	rg.b.MITMAddr = "127.0.0.1:8080"
	rg.b.OnMITMOpen = func() { calls++ }
	rg.frames(2)
	if first, _ := badgeSpan(t, rg); first >= 0 {
		t.Fatal("inside the Proxy section the badge has nothing to open and must not take clicks")
	}
	for x := float32(300); x < 1100; x += 7 {
		rg.press(x, 15)
		rg.release(x, 15)
	}
	if calls != 0 {
		t.Fatalf("the badge fired %d times inside its own section", calls)
	}

	rg.b.MITMLink = true
	rg.frames(2)
	first, last := badgeSpan(t, rg)
	if first < 0 {
		t.Fatal("outside the Proxy section the badge must be clickable")
	}
	mid := float32(first+last) / 2
	rg.move(mid, 15)
	if got := rg.r.Cursor(); got != pointer.CursorPointer {
		t.Fatalf("cursor over the clickable badge = %v, want the hand", got)
	}
	rg.press(mid, 15)
	rg.release(mid, 15)
	if calls != 1 {
		t.Fatalf("a click on the badge fired %d times, want 1", calls)
	}
}

func TestTitleBarTextIsReadableInEveryTheme(t *testing.T) {
	saved := theme.Registry[0].Palette
	t.Cleanup(func() { theme.Apply(saved) })
	for _, def := range theme.Registry {
		theme.Apply(def.Palette)
		theme.ApplyMethod(theme.MethodFor(theme.Bg))
		for _, p := range []struct {
			what string
			r    float32
			min  float32
		}{
			{"close glyph on the hovered close button", theme.ContrastRatio(theme.CloseHoverFg, theme.CloseHover), 4.5},
			{"active Settings label", theme.ContrastRatio(theme.AccentText, theme.Bg), 4.5},
			{"active Settings label, hovered", theme.ContrastRatio(theme.AccentText, theme.BgHover), 4.5},
			{"hovered Report Bug label", theme.ContrastRatio(theme.DangerText, theme.BgHover), 4.5},
			{"title", theme.ContrastRatio(theme.FgMuted, theme.Bg), 4.5},
			{"network-limit dot", theme.ContrastRatio(theme.AccentMark, theme.Bg), 3},
			{"network-limit cancel glyph, hovered", theme.ContrastRatio(theme.CloseHoverFg, theme.CloseHover), 3},
		} {
			if p.r < p.min {
				t.Errorf("%s: %s is %.2f:1, want >= %.1f", def.ID, p.what, p.r, p.min)
			}
		}
	}
}
