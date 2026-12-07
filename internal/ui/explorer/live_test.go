//go:build windows

package explorer

import (
	"image"
	"image/color"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"rete/internal/browser"
	"rete/internal/persist"

	"github.com/nanorele/gio/app"
	"github.com/nanorele/gio/io/system"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/op/clip"
	"github.com/nanorele/gio/op/paint"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget/material"
	"rete/internal/ui/theme"
)

// TestLiveEmbed runs the section inside a real application window with a real
// browser: the page is embedded, hidden behind a snapshot while a menu is
// open, shown again, and a second tab of the same profile takes its place in
// the same hosted browser window. It opens windows on
// the desktop, so it only runs when RETE_LIVE_BROWSER names the engine.
//
// RETE_SHOT_TOOL may point to a program invoked as "<tool> shot <pid> <png>"
// at each step, with RETE_SHOT_DIR as the output directory, to capture what
// the window shows.
func TestLiveEmbed(t *testing.T) {
	kind := browser.EngineKind(os.Getenv("RETE_LIVE_BROWSER"))
	if kind == "" {
		t.Skip("set RETE_LIVE_BROWSER=chrome|edge|firefox to run")
	}
	if !browser.EmbedSupported {
		t.Skip("embedding is not supported on this platform")
	}
	if _, ok := browser.Find(kind); !ok {
		t.Skipf("%s is not installed", kind)
	}
	persist.SetConfigOverride(t.TempDir())
	t.Cleanup(func() { persist.SetConfigOverride("") })
	prof := browser.NewProfile("Live", 0)
	prof.Engine = kind
	if err := browser.SaveState(browser.State{
		Profiles:   []browser.Profile{prof},
		Tabs:       []browser.TabState{{ProfileID: prof.ID, URL: "https://example.com/"}},
		SelectedID: prof.ID,
		NetOpen:    true,
		NetRatio:   0.35,
	}); err != nil {
		t.Fatal(err)
	}

	// The capture tool asks the window to render, which needs this event loop
	// to keep running: it is started in the background and the script waits
	// for it before moving on.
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
	// The colours of the application theme, as the application sets them.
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
			host := &Host{Theme: th, Window: win, Native: browser.NativeHost{Handle: hwnd, Run: win.Run}, Origin: image.Point{}}
			if away {
				// Another section is on screen: this one is not laid out,
				// and something else is drawn where the page was.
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
			// Each capture is followed by a step of its own: the capture runs
			// in the background, and the state it shows must not change
			// until it is done.
			switch step {
			case 0: // the page is embedded and visible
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
			case 2: // a menu is open: the page steps aside for its snapshot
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
			case 4: // the menu is gone: the page is back
				if sec.viewOf(first).Visible() && sec.blockStep == 0 && time.Since(since) > 400*time.Millisecond {
					shot("3-restored")
					next()
				}
			case 5:
				sec.NewTab("https://example.org/")
				next()
			case 6: // a second tab replaces the first on screen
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
			case 7: // requests of both tabs landed in the profile journal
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
			case 8: // closing the second tab brings the first page back
				if len(sec.Tabs) == 1 && sec.viewOf(first).Visible() && sec.runtime(prof.ID).front == first.page && time.Since(since) > 500*time.Millisecond {
					shot("5-first-again")
					next()
				}
			case 9: // the person goes to another section of the application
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
			case 11: // and comes back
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
