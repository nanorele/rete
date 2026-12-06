//go:build screenshots

package apptest

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"rete/internal/browser"
	"rete/internal/har"
	. "rete/internal/ui"
	explorerui "rete/internal/ui/explorer"
	"rete/internal/ui/settings"
	"rete/internal/ui/theme"

	"github.com/nanorele/gio/app"
	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/gpu/headless"
	"github.com/nanorele/gio/io/input"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/unit"
)

func seedExplorer(t *testing.T, netOpen bool) {
	t.Helper()
	work := browser.Profile{ID: "p-work", Name: "Work account", Color: browser.ProfileColors[0], Engine: browser.EngineChrome}
	shop := browser.Profile{ID: "p-shop", Name: "Shop · DE proxy", Color: browser.ProfileColors[1], Engine: browser.EngineFirefox,
		Proxy: browser.Proxy{Enabled: true, Scheme: browser.ProxySOCKS5, Host: "de.proxy.example", Port: 1080, User: "eva", Pass: "secret"}}
	test := browser.Profile{ID: "p-test", Name: "Clean test", Color: browser.ProfileColors[2], Engine: browser.EngineEdge}
	if err := browser.SaveState(browser.State{
		Profiles: []browser.Profile{work, shop, test},
		Tabs: []browser.TabState{
			{ProfileID: work.ID, URL: "https://github.com/nanorele/rete", Title: "nanorele/rete"},
			{ProfileID: shop.ID, URL: "https://shop.example.de/cart", Title: "Warenkorb"},
			{ProfileID: work.ID, URL: "https://mail.example.com/inbox", Title: "Inbox (3)"},
			{ProfileID: test.ID, URL: "about:blank"},
		},
		ActiveTab:  1,
		SelectedID: shop.ID,
		NetOpen:    netOpen,
		NetRatio:   0.5,
	}); err != nil {
		t.Fatal(err)
	}
	var lines []byte
	for _, e := range []har.Entry{
		{StartedDateTime: "2026-12-06T10:00:00Z", Time: 120, Request: har.Request{Method: "GET", URL: "https://shop.example.de/cart",
			Headers: []har.Header{{Name: "Accept", Value: "text/html"}, {Name: "Cookie", Value: "sid=abc"}}},
			Response: har.Response{Status: 200, StatusText: "OK", Headers: []har.Header{{Name: "Content-Type", Value: "text/html; charset=utf-8"}},
				Content: har.Content{Size: 48, MimeType: "text/html", Text: "<!doctype html><title>Warenkorb</title><h1>Cart</h1>"}}},
		{StartedDateTime: "2026-12-06T10:00:01Z", Time: 45, Request: har.Request{Method: "POST", URL: "https://shop.example.de/api/cart/items",
			PostData: har.PostData{MimeType: "application/json", Text: `{"sku":"A-17","qty":2}`}},
			Response: har.Response{Status: 201, StatusText: "Created", Content: har.Content{Size: 27, MimeType: "application/json", Text: `{"ok":true,"items":3}`}}},
		{StartedDateTime: "2026-12-06T10:00:02Z", Time: 12, Request: har.Request{Method: "GET", URL: "https://cdn.example.de/app.4f2a.js"},
			Response: har.Response{Status: 304, StatusText: "Not Modified", Content: har.Content{MimeType: "text/javascript"}}},
		{StartedDateTime: "2026-12-06T10:00:03Z", Time: 300, Request: har.Request{Method: "GET", URL: "https://shop.example.de/api/recommendations?limit=8"},
			Response: har.Response{Status: 500, StatusText: "Internal Server Error", Content: har.Content{Size: 21, MimeType: "application/json", Text: `{"error":"upstream"}`}}},
	} {
		line, err := har.MarshalEntry(&e)
		if err != nil {
			t.Fatal(err)
		}
		lines = append(append(lines, line...), '\n')
	}
	path := browser.JournalPath(shop.ID)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, lines, 0o644); err != nil {
		t.Fatal(err)
	}
}

// explorerThemes are the themes the Explorer is captured in: the default
// dark and light ones, and the pair whose low-contrast palette is the hardest
// on secondary text.
var explorerThemes = []string{"dark", "light", "solarized-dark", "solarized-light", "github-light"}

// applyTheme switches the application to a built-in theme for one test.
func applyTheme(t *testing.T, ui *AppUI, id string) {
	t.Helper()
	ui.Settings.Theme = id
	settings.Apply(ui.Theme, ui.Settings)
	t.Cleanup(func() { theme.Apply(theme.Dark) })
}

func TestExplorerScreenshots(t *testing.T) {
	for _, tc := range []struct {
		name string
		net  bool
		sz   image.Point
	}{
		{"explorer", false, image.Pt(1280, 720)},
		{"explorer-network", true, image.Pt(1280, 720)},
		{"explorer-network-narrow", true, image.Pt(820, 620)},
	} {
		for _, id := range explorerThemes {
			name := tc.name
			if id != "dark" {
				name += "-" + id
			}
			t.Run(name, func(t *testing.T) {
				renderScene(t, scene{name, func(ui *AppUI) {
					seedExplorer(t, tc.net)
					applyTheme(t, ui, id)
					ui.SidebarSection = explorerui.ID
					ui.SidebarWidth = 280
				}}, tc.sz)
			})
		}
	}
}

// TestExplorerInspectorScreenshot selects a recorded request with a real
// click and captures the network panel with its inspector open.
func TestExplorerInspectorScreenshot(t *testing.T) {
	for _, id := range explorerThemes {
		t.Run(id, func(t *testing.T) { explorerInspectorShot(t, id) })
	}
}

func explorerInspectorShot(t *testing.T, themeID string) {
	setupTestConfigDir(t)
	seedExplorer(t, true)
	ui := NewAppUI()
	ui.Window = new(app.Window)
	ui.Tabs = nil
	seedTestData(ui)
	applyTheme(t, ui, themeID)
	ui.SidebarSection = explorerui.ID
	ui.SidebarWidth = 280
	sz := image.Pt(1280, 720)
	win, err := headless.NewWindow(sz.X, sz.Y)
	if err != nil {
		t.Skipf("headless GPU backend unavailable: %v", err)
	}
	defer win.Release()

	var router input.Router
	now := fixedTime
	frame := func() *op.Ops {
		now = now.Add(16 * time.Millisecond)
		ops := new(op.Ops)
		gtx := layout.Context{
			Ops:         ops,
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(sz),
			Source:      router.Source(),
			Now:         now,
		}
		ui.LayoutApp(gtx)
		router.Frame(ops)
		return ops
	}
	// The journal loads in the background.
	deadline := time.Now().Add(5 * time.Second)
	for ui.Web.RecordedRequests() < 4 && time.Now().Before(deadline) {
		frame()
		time.Sleep(10 * time.Millisecond)
	}
	if got := ui.Web.RecordedRequests(); got != 4 {
		t.Fatalf("journal shows %d requests, want the 4 that were recorded before the restart", got)
	}
	frame()
	click := f32.Pt(450, 520)
	router.Queue(pointer.Event{Kind: pointer.Press, Position: click, Buttons: pointer.ButtonPrimary, Source: pointer.Mouse})
	frame()
	router.Queue(pointer.Event{Kind: pointer.Release, Position: click, Source: pointer.Mouse})
	frame()
	frame()
	ops := frame()
	if err := win.Frame(ops); err != nil {
		t.Fatalf("frame: %v", err)
	}
	img := image.NewRGBA(image.Rectangle{Max: win.Size()})
	if err := win.Screenshot(img); err != nil {
		t.Fatalf("screenshot: %v", err)
	}
	dir := filepath.Join("testdata", "screenshots")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	name := "explorer-inspector"
	if themeID != "dark" {
		name += "-" + themeID
	}
	f, err := os.Create(filepath.Join(dir, name+"_1280x720.png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}
