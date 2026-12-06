package ui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"rete/internal/browser"
	explorerui "rete/internal/ui/explorer"

	"github.com/nanorele/gio/io/system"
)

// TestLiveAppSections runs the whole application window, side menu and all,
// with a real browser embedded in the Explorer, and walks between the
// sections the way a person does from the side menu: Explorer, requests, back
// to the Explorer, several times. The page must leave the screen with its
// section and be back, on display, every time. It opens a real window and a
// real browser, so it only runs when RETE_LIVE_BROWSER names the engine.
// With RETE_SHOT_TOOL and RETE_SHOT_DIR set the window is captured on the
// way.
func TestLiveAppSections(t *testing.T) {
	kind := browser.EngineKind(os.Getenv("RETE_LIVE_BROWSER"))
	if kind == "" {
		t.Skip("set RETE_LIVE_BROWSER=chrome|edge|firefox to run")
	}
	if _, ok := browser.Find(kind); !ok {
		t.Skipf("%s is not installed", kind)
	}
	cfg := isolateConfig(t)
	if err := os.MkdirAll(cfg, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg, "state.json"), []byte(`{"sidebar_section":"explorer","window_width_dp":1180,"window_height_dp":760}`), 0o644); err != nil {
		t.Fatal(err)
	}
	prof := browser.NewProfile("Live", 0)
	prof.Engine = kind
	if err := browser.SaveState(browser.State{
		Profiles:   []browser.Profile{prof},
		Tabs:       []browser.TabState{{ProfileID: prof.ID, URL: "https://example.com/"}, {ProfileID: prof.ID, URL: "https://www.wikipedia.org/"}},
		SelectedID: prof.ID,
	}); err != nil {
		t.Fatal(err)
	}

	u := NewAppUI()
	finished := make(chan error, 1)
	go func() { finished <- u.Run() }()

	tool, dir := os.Getenv("RETE_SHOT_TOOL"), os.Getenv("RETE_SHOT_DIR")
	shot := func(name string) {
		if tool == "" || dir == "" {
			return
		}
		_ = exec.Command(tool, "shot", strconv.Itoa(os.Getpid()), filepath.Join(dir, string(kind)+"-app-"+name+".png")).Run()
	}
	var failure string
	// The window is driven from here while it runs: what a click in the
	// side menu does is done directly.
	on := func(f func()) {
		u.Window.Run(f)
		u.Window.Invalidate()
	}
	wait := func(what string, limit time.Duration, cond func() bool) bool {
		deadline := time.Now().Add(limit)
		for time.Now().Before(deadline) {
			ok := false
			on(func() { ok = cond() })
			if ok {
				return true
			}
			time.Sleep(60 * time.Millisecond)
		}
		failure = "timed out waiting for " + what
		return false
	}
	shown := func() bool { return u.Web.PageShown() }
	hidden := func() bool { return !u.Web.PageShown() }
	func() {
		if !wait("the page to appear in the Explorer", 60*time.Second, shown) {
			return
		}
		time.Sleep(1500 * time.Millisecond)
		shot("1-explorer")
		for round := 1; round <= 4; round++ {
			on(func() { u.SetSidebarSection("requests") })
			if !wait("the page to leave with its section", 5*time.Second, hidden) {
				return
			}
			// Long enough for the browser to settle as a hidden one, and
			// shorter each time: people flick between sections too.
			time.Sleep(time.Duration(1600/round) * time.Millisecond)
			if round == 1 {
				shot("2-requests")
			}
			on(func() { u.SetSidebarSection(explorerui.ID) })
			if !wait("the page to come back with its section", 10*time.Second, shown) {
				return
			}
		}
		time.Sleep(1200 * time.Millisecond)
		shot("3-back")
	}()
	u.Window.Perform(system.ActionClose)
	select {
	case <-finished:
	case <-time.After(20 * time.Second):
		t.Fatalf("the application did not close")
	}
	if failure != "" {
		t.Fatal(failure)
	}
}
