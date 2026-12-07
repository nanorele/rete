//go:build windows

package explorer

import (
	"image"
	"math/rand"
	"os"
	"strings"
	"testing"
	"time"

	"rete/internal/browser"
	"rete/internal/persist"
	"rete/internal/ui/theme"

	"github.com/nanorele/gio/app"
	"github.com/nanorele/gio/io/system"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/op/clip"
	"github.com/nanorele/gio/op/paint"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget/material"
)

// TestLiveRestarts does to a real browser what makes a page go missing when
// the order of things is left to chance: the profile's browser restarted
// again before it is up (as two quick changes of a setting do), a tab moved
// between profiles and back, the last tab of a profile closed and a new one
// opened at once, the page area resized meanwhile. After each bout the page
// must be back on display, with no error in its place. Runs only when
// RETE_LIVE_BROWSER names the engine.
func TestLiveRestarts(t *testing.T) {
	kind := browser.EngineKind(os.Getenv("RETE_LIVE_BROWSER"))
	if kind == "" {
		t.Skip("set RETE_LIVE_BROWSER=chrome|edge|firefox to run")
	}
	if _, ok := browser.Find(kind); !ok {
		t.Skipf("%s is not installed", kind)
	}
	persist.SetConfigOverride(t.TempDir())
	t.Cleanup(func() { persist.SetConfigOverride("") })
	first := browser.NewProfile("First", 0)
	first.Engine = kind
	second := browser.NewProfile("Second", 1)
	second.Engine = kind
	if err := browser.SaveState(browser.State{
		Profiles:   []browser.Profile{first, second},
		Tabs:       []browser.TabState{{ProfileID: first.ID, URL: "https://example.com/"}},
		SelectedID: first.ID,
	}); err != nil {
		t.Fatal(err)
	}

	th := material.NewTheme()
	th.Palette.Fg, th.Palette.Bg = theme.Fg, theme.Bg
	win := new(app.Window)
	win.Option(app.Title("rete explorer restart test"), app.Size(unit.Dp(1000), unit.Dp(680)))
	var (
		sec    Section
		ops    op.Ops
		hwnd   uintptr
		margin int
	)
	closed := make(chan struct{})
	ready := make(chan struct{})
	// What the script does to the section is done between frames, on the
	// goroutine that lays it out.
	cmds := make(chan func(), 16)
	go func() {
		defer close(closed)
		started := false
		for {
			switch e := win.Event().(type) {
			case app.Win32ViewEvent:
				hwnd = e.HWND
			case app.DestroyEvent:
				sec.Close()
				return
			case app.FrameEvent:
				gtx := app.NewContext(&ops, e)
			drain:
				for {
					select {
					case f := <-cmds:
						f()
					default:
						break drain
					}
				}
				// The page area moves when the side panel is hidden or shown;
				// what it leaves free is filled, as the application does.
				paint.FillShape(gtx.Ops, theme.BgDark, clip.Rect{Max: gtx.Constraints.Max}.Op())
				gtx.Constraints.Max.X -= margin
				off := op.Offset(image.Pt(margin, 0)).Push(gtx.Ops)
				host := &Host{Theme: th, Window: win, Native: browser.NativeHost{Handle: hwnd, Run: win.Run}, Origin: image.Pt(margin, 0)}
				sec.Layout(gtx, host)
				off.Pop()
				sec.EndFrame(sec.MenuOpen())
				e.Frame(gtx.Ops)
				if !started {
					started = true
					close(ready)
				}
			}
		}
	}()
	tick := time.NewTicker(40 * time.Millisecond)
	defer tick.Stop()
	go func() {
		for range tick.C {
			win.Invalidate()
		}
	}()
	<-ready

	on := func(f func()) {
		done := make(chan struct{})
		cmds <- func() { f(); close(done) }
		select {
		case <-done:
		case <-closed:
		}
	}
	var failure string
	settled := func(what string) bool {
		deadline := time.Now().Add(75 * time.Second)
		var last string
		for time.Now().Before(deadline) {
			ok := false
			on(func() {
				tab := sec.activeTab()
				switch {
				case tab == nil:
					last = "no active tab"
				case tab.errText != "":
					last = "the tab shows an error: " + tab.errText
				case !sec.PageShown():
					last = "the page is not on display"
				case tab.info.Loading || !strings.Contains(tab.info.URL, "example."):
					last = "the page has not loaded: " + tab.info.URL
				default:
					ok = true
				}
			})
			if ok {
				return true
			}
			time.Sleep(80 * time.Millisecond)
		}
		failure = what + ": " + last
		return false
	}
	rng := rand.New(rand.NewSource(1))
	pause := func(max int) { time.Sleep(time.Duration(rng.Intn(max)) * time.Millisecond) }
	func() {
		if !settled("at the start") {
			return
		}
		// A setting changed and changed back: two restarts, the second one
		// before the first has brought a browser up, at every distance.
		for _, gap := range []int{0, 30, 120, 400, 900, 1800, 3500} {
			on(func() { sec.restartProfile(first.ID, nil) })
			time.Sleep(time.Duration(gap) * time.Millisecond)
			on(func() { sec.restartProfile(first.ID, nil) })
			if !settled("after two restarts " + time.Duration(gap*int(time.Millisecond)).String() + " apart") {
				return
			}
		}
		// A burst of restarts at random moments.
		for i := 0; i < 6; i++ {
			on(func() { sec.restartProfile(first.ID, nil) })
			pause(700)
		}
		if !settled("after a burst of restarts") {
			return
		}
		// The tab moved to the other profile and back, with the page area
		// resized on the way, as hiding the side panel does.
		for i := 0; i < 5; i++ {
			on(func() { sec.switchProfile(sec.activeTab(), second.ID) })
			pause(900)
			on(func() { margin = 240 - margin })
			pause(600)
			on(func() { sec.switchProfile(sec.activeTab(), first.ID) })
			pause(900)
		}
		if !settled("after moving the tab between profiles") {
			return
		}
		// A tab of each profile, switched between while the area changes.
		on(func() { sec.newTabFor(second.ID, "https://example.org/") })
		if !settled("with a tab of the second profile") {
			return
		}
		for i := 0; i < 8; i++ {
			on(func() { sec.setActive(i % 2); margin = 240 - margin })
			pause(500)
		}
		if !settled("after switching between profiles") {
			return
		}
		// The last tab of a profile closed and a new one opened at once.
		for i := 0; i < 4; i++ {
			on(func() {
				for len(sec.Tabs) > 0 {
					sec.closeTab(0)
				}
				sec.newTabFor(first.ID, "https://example.com/?again")
			})
			pause(1200)
		}
		settled("after closing the last tab and opening a new one")
	}()
	win.Perform(system.ActionClose)
	select {
	case <-closed:
	case <-time.After(20 * time.Second):
		t.Fatalf("the window did not close")
	}
	if failure != "" {
		t.Fatal(failure)
	}
}
