//go:build windows

package explorer

import (
	"image"
	"image/color"
	"math/rand"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"rete/internal/browser/embed"
	"rete/internal/browser/engine"
	"rete/internal/browser/profile"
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

func TestLiveRestarts(t *testing.T) {
	kind := engine.Kind(os.Getenv("RETE_LIVE_BROWSER"))
	if kind == "" {
		t.Skip("set RETE_LIVE_BROWSER=chrome|edge|firefox to run")
	}
	if _, ok := engine.Find(kind); !ok {
		t.Skipf("%s is not installed", kind)
	}
	persist.SetConfigOverride(t.TempDir())
	t.Cleanup(func() { persist.SetConfigOverride("") })
	first := profile.New("First", 0)
	first.Engine = kind
	second := profile.New("Second", 1)
	second.Engine = kind
	if err := profile.SaveState(profile.State{
		Profiles:   []profile.Profile{first, second},
		Tabs:       []profile.TabState{{ProfileID: first.ID, URL: "https://example.com/"}},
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
				paint.FillShape(gtx.Ops, theme.BgDark, clip.Rect{Max: gtx.Constraints.Max}.Op())
				gtx.Constraints.Max.X -= margin
				off := op.Offset(image.Pt(margin, 0)).Push(gtx.Ops)
				host := &Host{Theme: th, Window: win, Native: embed.Host{Handle: hwnd, Run: win.Run}, Origin: image.Pt(margin, 0)}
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
		for _, gap := range []int{0, 30, 120, 400, 900, 1800, 3500} {
			on(func() { sec.restartProfile(first.ID, nil) })
			time.Sleep(time.Duration(gap) * time.Millisecond)
			on(func() { sec.restartProfile(first.ID, nil) })
			if !settled("after two restarts " + time.Duration(gap*int(time.Millisecond)).String() + " apart") {
				return
			}
		}
		for i := 0; i < 6; i++ {
			on(func() { sec.restartProfile(first.ID, nil) })
			pause(700)
		}
		if !settled("after a burst of restarts") {
			return
		}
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

func TestLiveEmbed(t *testing.T) {
	kind := engine.Kind(os.Getenv("RETE_LIVE_BROWSER"))
	if kind == "" {
		t.Skip("set RETE_LIVE_BROWSER=chrome|edge|firefox to run")
	}
	if !embed.Supported {
		t.Skip("embedding is not supported on this platform")
	}
	if _, ok := engine.Find(kind); !ok {
		t.Skipf("%s is not installed", kind)
	}
	persist.SetConfigOverride(t.TempDir())
	t.Cleanup(func() { persist.SetConfigOverride("") })
	prof := profile.New("Live", 0)
	prof.Engine = kind
	if err := profile.SaveState(profile.State{
		Profiles:   []profile.Profile{prof},
		Tabs:       []profile.TabState{{ProfileID: prof.ID, URL: "https://example.com/"}},
		SelectedID: prof.ID,
		NetOpen:    true,
		NetRatio:   0.35,
	}); err != nil {
		t.Fatal(err)
	}

	var shooting atomic.Bool
	shot := func(name string) {
		tool, dir := os.Getenv("RETE_SHOT_TOOL"), os.Getenv("RETE_SHOT_DIR")
		if tool == "" || dir == "" {
			return
		}
		out := dir + string(os.PathSeparator) + string(kind) + "-" + name + ".png"
		shooting.Store(true)
		go func() {
			defer shooting.Store(false)
			_ = exec.Command(tool, "shot", strconv.Itoa(os.Getpid()), out).Run()
		}()
	}

	const done = 50
	th := material.NewTheme()
	th.Palette.Fg, th.Palette.Bg = theme.Fg, theme.Bg
	th.Palette.ContrastBg, th.Palette.ContrastFg = theme.Accent, theme.AccentFg
	win := new(app.Window)
	win.Option(app.Title("rete explorer live test"), app.Size(unit.Dp(1100), unit.Dp(720)))
	var (
		sec     Section
		ops     op.Ops
		hwnd    uintptr
		blocked bool
		away    bool
		step    int
		since   = time.Now()
		failed  string
	)
	next := func() {
		step++
		since = time.Now()
	}
	loaded := func(tab *Tab, host string) bool {
		return tab != nil && sec.viewOf(tab) != nil && strings.Contains(tab.info.URL, host) && !tab.info.Loading
	}
	deadline := time.Now().Add(90 * time.Second)
	ticker := time.NewTicker(30 * time.Millisecond)
	defer ticker.Stop()
	go func() {
		for range ticker.C {
			win.Invalidate()
		}
	}()

	for {
		switch e := win.Event().(type) {
		case app.Win32ViewEvent:
			hwnd = e.HWND
		case app.DestroyEvent:
			sec.Close()
			if failed != "" {
				t.Fatal(failed)
			}
			if step != done {
				t.Fatalf("window closed at step %d", step)
			}
			return
		case app.FrameEvent:
			gtx := app.NewContext(&ops, e)
			host := &Host{Theme: th, Window: win, Native: embed.Host{Handle: hwnd, Run: win.Run}, Origin: image.Point{}}
			if away {
				paint.FillShape(gtx.Ops, color.NRGBA{R: 60, G: 20, B: 90, A: 255}, clip.Rect{Max: gtx.Constraints.Max}.Op())
			} else {
				sec.Layout(gtx, host)
			}
			sec.EndFrame(blocked || sec.MenuOpen())
			e.Frame(gtx.Ops)

			if time.Now().After(deadline) && failed == "" {
				failed = "timed out at step " + strconv.Itoa(step)
				step = 99
			}
			first := sec.activeTab()
			if len(sec.Tabs) > 0 {
				first = sec.Tabs[0]
			}
			if shooting.Load() {
				continue
			}
			switch step {
			case 0:
				if loaded(first, "example.com") && sec.viewOf(first).Visible() && time.Since(since) > 1500*time.Millisecond {
					if sec.viewRect.Dx() < 200 || sec.viewRect.Dy() < 100 {
						failed = "page area is too small: " + sec.viewRect.String()
						step = 99
						break
					}
					shot("1-embedded")
					next()
				}
			case 1:
				sec.ctxOpen, sec.ctxIdx, sec.ctxPos = true, 0, image.Pt(60, 20)
				next()
			case 2:
				if sec.blockStep >= 2 && !sec.viewOf(first).Visible() && time.Since(since) > 700*time.Millisecond {
					if !sec.hasSnap {
						failed = "no snapshot was captured for the hidden page"
						step = 99
						break
					}
					shot("2-menu")
					next()
				}
			case 3:
				sec.CloseMenus()
				next()
			case 4:
				if sec.viewOf(first).Visible() && sec.blockStep == 0 && time.Since(since) > 400*time.Millisecond {
					shot("3-restored")
					next()
				}
			case 5:
				sec.NewTab("https://example.org/")
				next()
			case 6:
				second := sec.activeTab()
				rt := sec.runtime(prof.ID)
				if len(sec.Tabs) == 2 && second != first && loaded(second, "example.org") && sec.viewOf(second).Visible() && rt.front == second.page && time.Since(since) > 1200*time.Millisecond {
					if sec.viewOf(second) != sec.viewOf(first) {
						failed = "the second tab of the profile got a browser window of its own"
						step = 99
						break
					}
					shot("4-second-tab")
					next()
				}
			case 7:
				rt := sec.runtime(prof.ID)
				hosts := map[string]bool{}
				for _, en := range rt.log.Snapshot().Entries {
					for _, h := range []string{"example.com", "example.org"} {
						if strings.Contains(en.Request.URL, h) && en.Response.Status == 200 {
							hosts[h] = true
						}
					}
				}
				if len(hosts) == 2 {
					sec.closeTab(1)
					next()
				}
			case 8:
				if len(sec.Tabs) == 1 && sec.viewOf(first).Visible() && sec.runtime(prof.ID).front == first.page && time.Since(since) > 500*time.Millisecond {
					shot("5-first-again")
					next()
				}
			case 9:
				away = true
				next()
			case 10:
				if time.Since(since) > 900*time.Millisecond {
					if sec.viewOf(first).Visible() {
						failed = "the page stayed on screen over another section"
						step = 99
						break
					}
					shot("6-other-section")
					next()
				}
			case 11:
				away = false
				next()
			case 12:
				if sec.viewOf(first).Visible() && time.Since(since) > 900*time.Millisecond {
					shot("7-back-again")
					next()
				}
			case 13:
				step = done
				win.Perform(system.ActionClose)
			case 99:
				step = 100
				win.Perform(system.ActionClose)
			}
		}
	}
}
