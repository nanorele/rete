package workspace

import (
	"context"
	"image"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"rete/internal/model"
	"rete/internal/ui/collections"
	"rete/internal/ui/settings"
	"rete/internal/ui/widgets"
	"rete/internal/ws"
	"rete/pkg/syntax"

	"github.com/nanorele/gio/app"
	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/font/gofont"
	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/text"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget"
)

func fixWindow(t *testing.T, rig *vstackRig) {
	t.Helper()
	prevSize, prevPos := widgets.GlobalWindowSize, widgets.GlobalPointerPos
	widgets.GlobalWindowSize = rig.size
	t.Cleanup(func() {
		widgets.GlobalWindowSize = prevSize
		widgets.GlobalPointerPos = prevPos
	})
}

func (rig *vstackRig) hoverAt(x, y int) {
	widgets.GlobalPointerPos = f32.Pt(float32(x), float32(y))
	rig.r.Queue(pointer.Event{Kind: pointer.Move, Position: f32.Pt(float32(x), float32(y)), Source: pointer.Mouse})
	rig.frame()
}

func (rig *vstackRig) clickXY(x, y int) {
	widgets.GlobalPointerPos = f32.Pt(float32(x), float32(y))
	rig.r.Queue(pointer.Event{Kind: pointer.Move, Position: f32.Pt(float32(x), float32(y)), Source: pointer.Mouse})
	rig.frame()
	rig.r.Queue(pointerPress(x, y))
	rig.frame()
	rig.r.Queue(pointerRelease(x, y))
	rig.frame()
	rig.frame()
}

func (rig *vstackRig) hoverBox(btn *widget.Clickable, area image.Rectangle, stepX, stepY int) (image.Rectangle, bool) {
	var box image.Rectangle
	found := false
	for y := area.Min.Y; y < area.Max.Y; y += stepY {
		for x := area.Min.X; x < area.Max.X; x += stepX {
			rig.hoverAt(x, y)
			if !btn.Hovered() {
				continue
			}
			p := image.Rect(x, y, x+1, y+1)
			if !found {
				box = p
				found = true
			} else {
				box = box.Union(p)
			}
		}
	}
	rig.hoverAt(-50, -50)
	return box, found
}

func (rig *vstackRig) frames(n int) {
	for i := 0; i < n; i++ {
		rig.frame()
	}
}

func frameAllocBytes(rig *vstackRig, n int) uint64 {
	rig.frames(3)
	runtime.GC()
	var a, b runtime.MemStats
	runtime.ReadMemStats(&a)
	rig.frames(n)
	runtime.ReadMemStats(&b)
	return (b.TotalAlloc - a.TotalAlloc) / uint64(n)
}

func TestFixWSLogIsCapped(t *testing.T) {
	tab := NewRequestTab("ws")
	tab.Method = MethodWS
	s := tab.EnsureWS()
	small := []byte("tick")
	for i := 0; i < 60000; i++ {
		s.appendMessage(WSDisplayMessage{Opcode: ws.OpText, Dir: ws.DirIn, Payload: small})
	}
	if n := len(wsMessages(s)); n > 10000 {
		t.Errorf("message log holds %d entries after 60000 appends, want a cap of at most 10000", n)
	}

	s.ClearMessages()
	big := make([]byte, 1<<20)
	for i := 0; i < 2000; i++ {
		s.appendMessage(WSDisplayMessage{Opcode: ws.OpBinary, Dir: ws.DirIn, Payload: big})
	}
	total := 0
	for _, m := range wsMessages(s) {
		total += len(m.Payload)
	}
	if total > 80<<20 {
		t.Errorf("message log retains %d MB of payloads after 2000 x 1 MB frames, want at most 80 MB", total>>20)
	}
}

func TestFixWSFrameCostIndependentOfLogSize(t *testing.T) {
	mk := func(n int, payload []byte) *vstackRig {
		rig := newWSVRig()
		s := rig.tab.EnsureWS()
		s.HeadersCollapsed = true
		for i := 0; i < n; i++ {
			s.appendMessage(WSDisplayMessage{Time: time.Unix(1700000000, 0), Opcode: ws.OpText, Dir: ws.DirIn, Payload: payload})
		}
		return rig
	}
	base := frameAllocBytes(mk(10, []byte("tick")), 20)
	many := frameAllocBytes(mk(8000, []byte("tick")), 20)
	t.Logf("alloc per frame: 10 msgs = %d B, 8000 msgs = %d B", base, many)
	if many > base+300<<10 {
		t.Errorf("a frame with 8000 logged messages allocates %d KB more than one with 10 (want < 300 KB): the whole log is copied every frame", (many-base)>>10)
	}

	huge := []byte(strings.Repeat("payload line\n", (4<<20)/13))
	heavy := frameAllocBytes(mk(10, huge), 10)
	t.Logf("alloc per frame: 10 x 4 MB msgs = %d B", heavy)
	if heavy > base+(1<<20) {
		t.Errorf("a frame showing 4 MB text frames allocates %d KB more than one showing tiny ones (want < 1 MB): the preview converts whole payloads every frame", (heavy-base)>>10)
	}
}

func TestFixSearchPanelFitsNarrowPane(t *testing.T) {
	rig := newVStackRig()
	rig.tab.LayoutMode = LayoutModeHoriz
	rig.tab.HeadersExpanded = false
	rig.size = image.Pt(760, 600)
	rig.tab.RespEditor.SetText("alpha beta gamma\nalpha beta gamma\n")
	rig.frames(3)
	if rig.tab.prevStacked {
		t.Skip("layout fell back to stacked at this width; the horizontal case is not reachable")
	}
	rig.tab.SearchBtn.Click()
	rig.tab.ReqSearchBtn.Click()
	rig.frames(3)
	if !rig.tab.RespSearch.Open || !rig.tab.ReqSearch.Open {
		t.Fatalf("setup: both search panels should be open (resp=%v req=%v)", rig.tab.RespSearch.Open, rig.tab.ReqSearch.Open)
	}
	splitX := 4 + rig.tab.splitPaneRec
	band := image.Rect(0, rig.paneTop(), rig.size.X+260, rig.paneTop()+110)

	box, ok := rig.hoverBox(&rig.tab.RespSearch.CloseBtn, band, 3, 6)
	if !ok {
		t.Errorf("response search: Close button is not reachable anywhere in the pane")
	} else if box.Max.X > rig.size.X-4 {
		t.Errorf("response search: Close button spans x=%d..%d, past the pane's right edge %d", box.Min.X, box.Max.X, rig.size.X-4)
	}
	box, ok = rig.hoverBox(&rig.tab.ReqSearch.CloseBtn, band, 3, 6)
	if !ok {
		t.Errorf("request search: Close button is not reachable anywhere in the pane")
	} else if box.Max.X > splitX {
		t.Errorf("request search: Close button spans x=%d..%d, past the request pane's right edge %d", box.Min.X, box.Max.X, splitX)
	}
}

func TestFixWSDetailLeavesRoomForList(t *testing.T) {
	rig := newWSVRig()
	s := rig.tab.EnsureWS()
	s.HeadersCollapsed = true
	for i := 0; i < 30; i++ {
		s.appendMessage(WSDisplayMessage{Time: time.Unix(1700000000, 0), Opcode: ws.OpText, Dir: ws.DirIn, Payload: []byte("hello")})
	}
	rig.frames(3)
	s.Selected = 0
	rig.frames(3)
	if c := s.MessagesList.Position.Count; c < 3 {
		t.Errorf("with a message selected the list shows %d rows in a %dpx-high stacked window, want at least 3", c, rig.size.Y)
	}

	box, ok := rig.hoverBox(&s.DetailCloseBtn, image.Rect(rig.size.X-80, rig.paneTop(), rig.size.X, rig.size.Y), 4, 4)
	if !ok {
		t.Fatalf("the detail has no reachable close button")
	}
	rig.clickXY((box.Min.X+box.Max.X)/2, (box.Min.Y+box.Max.Y)/2)
	if s.Selected != -1 || len(wsMessages(s)) != 30 {
		t.Errorf("clicking the detail close button left Selected=%d with %d messages, want -1 and the log intact", s.Selected, len(wsMessages(s)))
	}
	rig.frames(2)
	if c := s.MessagesList.Position.Count; c < 6 {
		t.Errorf("after closing the detail the list shows %d rows, want it to take the freed space", c)
	}
}

func TestFixWSTabHasNoSendDropdown(t *testing.T) {
	rig := newWSVRig()
	rig.frames(3)
	for x := rig.size.X - 60; x < rig.size.X-4; x += 3 {
		rig.tab.SendMenuOpen = false
		rig.clickXY(x, 16)
		if rig.tab.SendMenuOpen {
			t.Fatalf("clicking x=%d in the URL row opened the HTTP send dropdown (Save to file / Copy as cURL) in a WS tab", x)
		}
	}
}

func TestFixWSSendDoesNotBlockCaller(t *testing.T) {
	release := make(chan struct{})
	url := startWSEcho(t, ws.UpgradeOptions{}, func(conn *ws.Conn) { <-release })
	t.Cleanup(func() { close(release) })

	tab := NewRequestTab("t")
	tab.URLInput.SetText(url)
	s := tab.EnsureWS()
	s.OfferDeflate = false
	tab.WSConnect(context.Background(), nil, nil, nil)
	waitWS(t, s, func() bool { return s.State() == WSStateOpen })
	t.Cleanup(tab.MarkClosed)

	big := make([]byte, 4<<20)
	sent := make(chan struct{})
	go func() {
		for i := 0; i < 48; i++ {
			tab.WSSendBinary(big)
		}
		close(sent)
	}()
	select {
	case <-sent:
	case <-time.After(2 * time.Second):
		t.Errorf("sending 48 x 4 MB to a peer that is not reading blocked the caller for 2s (it runs inside the frame)")
	}

	gone := make(chan struct{})
	go func() {
		tab.WSDisconnect()
		close(gone)
	}()
	select {
	case <-gone:
	case <-time.After(2 * time.Second):
		t.Fatalf("WSDisconnect blocked its caller for 2s behind the stalled write")
	}
	waitWS(t, s, func() bool { return s.State() == WSStateClosed })
}

func TestFixBodyRowsScrollAndKeepAddReachable(t *testing.T) {
	cases := []struct {
		name string
		prep func(tab *RequestTab) *widget.Clickable
	}{
		{"form-data", func(tab *RequestTab) *widget.Clickable {
			tab.BodyType = model.BodyFormData
			for i := 0; i < 40; i++ {
				tab.FormParts = append(tab.FormParts, NewFormPart("k", "v", model.FormPartText, "", 0))
			}
			return &tab.AddFormPartBtn
		}},
		{"urlencoded", func(tab *RequestTab) *widget.Clickable {
			tab.BodyType = model.BodyURLEncoded
			for i := 0; i < 40; i++ {
				tab.URLEncoded = append(tab.URLEncoded, NewURLEncodedPart("k", "v"))
			}
			return &tab.AddUEPartBtn
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rig := newVStackRig()
			rig.tab.HeadersExpanded = false
			add := c.prep(rig.tab)
			rig.frames(3)
			paneBottom := rig.paneTop() + rig.paneH()
			box, ok := rig.hoverBox(add, image.Rect(8, rig.paneTop(), 140, paneBottom), 12, 3)
			if !ok {
				t.Fatalf("with 40 rows the Add button is not reachable anywhere inside the request pane (y %d..%d)", rig.paneTop(), paneBottom)
			}
			if box.Max.Y > paneBottom {
				t.Errorf("Add button at y=%d..%d leaves the request pane (bottom %d)", box.Min.Y, box.Max.Y, paneBottom)
			}
		})
	}
}

func (rig *vstackRig) locate(t *testing.T, name string, btn *widget.Clickable, area image.Rectangle, stepX, stepY int) image.Point {
	t.Helper()
	box, ok := rig.hoverBox(btn, area, stepX, stepY)
	if !ok {
		t.Fatalf("setup: %s not found in %v", name, area)
	}
	return image.Pt((box.Min.X+box.Max.X)/2, (box.Min.Y+box.Max.Y)/2)
}

func TestFixBodyTypeMenuStaysInsideWindow(t *testing.T) {
	rig := newHSplitRig()
	rig.tab.ReqBodyCollapsed = true
	fixWindow(t, rig)
	rig.frames(3)
	btn := rig.locate(t, "body type selector", &rig.tab.BodyTypeBtn, image.Rect(0, rig.size.Y-60, rig.size.X/2+100, rig.size.Y), 6, 4)
	rig.clickXY(btn.X, btn.Y)
	if !rig.tab.BodyTypeOpen {
		t.Fatalf("setup: clicking the selector at %v did not open the menu", btn)
	}
	for i := range rig.tab.BodyTypeChoices {
		box, ok := rig.hoverBox(&rig.tab.BodyTypeChoices[i], image.Rect(btn.X, 0, btn.X+1, rig.size.Y+260), 1, 4)
		if !ok {
			t.Errorf("menu item %d (%s) is not reachable at all", i, bodyTypeChoices[i])
			continue
		}
		if box.Max.Y > rig.size.Y {
			t.Errorf("menu item %d (%s) sits at y=%d..%d, below the window bottom %d", i, bodyTypeChoices[i], box.Min.Y, box.Max.Y, rig.size.Y)
		}
	}
}

func TestFixWSFilterMenuStaysInsideWindow(t *testing.T) {
	rig := newWSRig()
	fixWindow(t, rig)
	s := rig.tab.EnsureWS()
	rig.frames(3)
	btn := rig.locate(t, "filter menu button", &s.FilterMenuBtn, image.Rect(rig.size.X-130, rig.paneTop(), rig.size.X, rig.size.Y), 6, 6)
	rig.clickXY(btn.X, btn.Y)
	if !s.FilterMenuOpen {
		t.Fatalf("setup: clicking the filter button at %v did not open the menu", btn)
	}
	box, ok := rig.hoverBox(&s.FilterPingBtn, image.Rect(btn.X-300, btn.Y+8, rig.size.X+300, btn.Y+70), 4, 6)
	if !ok {
		t.Fatalf("the Show PING item is not reachable")
	}
	if box.Max.X > rig.size.X || box.Min.X < 0 {
		t.Errorf("Show PING item spans x=%d..%d, outside the window width %d", box.Min.X, box.Max.X, rig.size.X)
	}
}

func TestFixExamplesMenuStaysInsideWindow(t *testing.T) {
	rig := newVStackRig()
	rig.size = image.Pt(800, 260)
	fixWindow(t, rig)
	for i := 0; i < 6; i++ {
		rig.tab.Examples = append(rig.tab.Examples, model.ParsedExample{Name: "ex", Code: 200})
	}
	rig.frames(3)
	btn := rig.locate(t, "examples selector", &rig.tab.ExampleBtn, image.Rect(0, 40, rig.size.X, 68), 6, 4)
	rig.clickXY(btn.X, btn.Y)
	if !rig.tab.ExampleListOpen {
		t.Fatalf("setup: clicking the selector at %v did not open the menu", btn)
	}
	last := len(rig.tab.Examples)
	box, ok := rig.hoverBox(&rig.tab.ExampleChoices[last], image.Rect(btn.X, 0, btn.X+1, rig.size.Y+300), 1, 4)
	if !ok {
		t.Fatalf("the last example item is not reachable")
	}
	if box.Max.Y > rig.size.Y {
		t.Errorf("last example item sits at y=%d..%d, below the window bottom %d", box.Min.Y, box.Max.Y, rig.size.Y)
	}
}

func TestFixAuthTypeMenuStaysInsideWindow(t *testing.T) {
	rig := newHSplitRig()
	rig.size = image.Pt(1200, 200)
	rig.tab.ReqSubTab = reqSubAuth
	rig.tab.ReqBodyCollapsed = true
	fixWindow(t, rig)
	rig.frames(3)
	btn := rig.locate(t, "auth type selector", &rig.tab.AuthTypeBtn, image.Rect(0, rig.paneTop(), rig.size.X/2, rig.size.Y), 6, 4)
	rig.clickXY(btn.X, btn.Y)
	if !rig.tab.AuthTypeOpen {
		t.Fatalf("setup: clicking the selector at %v did not open the menu", btn)
	}
	for i := range rig.tab.AuthTypeChoices {
		box, ok := rig.hoverBox(&rig.tab.AuthTypeChoices[i], image.Rect(btn.X, 0, btn.X+1, rig.size.Y+200), 1, 4)
		if !ok {
			t.Errorf("auth type %q is not reachable at all", authTypeNames[i])
			continue
		}
		if box.Max.Y > rig.size.Y {
			t.Errorf("auth type %q sits at y=%d..%d, below the window bottom %d", authTypeNames[i], box.Min.Y, box.Max.Y, rig.size.Y)
		}
	}
}

func TestFixModeBarKeepsControlsAtNarrowWidths(t *testing.T) {
	for _, w := range []int{480, 360, 300} {
		rig := newVStackRig()
		rig.size = image.Pt(w, 420)
		rig.tab.LinkedNode = &collections.CollectionNode{Request: &model.ParsedRequest{Method: "POST", URL: "http://example.com", Headers: map[string]string{}}}
		rig.frames(3)
		band := image.Rect(0, rig.paneTop()-26, w+260, rig.paneTop()-2)
		for _, c := range []struct {
			name string
			btn  *widget.Clickable
		}{
			{"Single", &rig.tab.SingleBtn},
			{"Multiple", &rig.tab.MultipleBtn},
			{"Save to collection", &rig.tab.SaveToColBtn},
		} {
			box, ok := rig.hoverBox(c.btn, band, 2, 6)
			if !ok {
				t.Errorf("width %d: %s is not reachable in the mode bar", w, c.name)
				continue
			}
			if box.Max.X > w-4 || box.Dx() < 12 {
				t.Errorf("width %d: %s spans x=%d..%d (visible limit %d)", w, c.name, box.Min.X, box.Max.X, w-4)
			}
		}
	}
}

func TestFixHeadersRowKeepsButtonsAtNarrowWidths(t *testing.T) {
	for _, w := range []int{300, 240} {
		rig := newVStackRig()
		rig.size = image.Pt(w, 500)
		rig.frames(3)
		band := image.Rect(0, rig.paneTop()+2, w+300, rig.paneTop()+32)
		for _, c := range []struct {
			name string
			btn  *widget.Clickable
		}{
			{"add (+)", &rig.tab.AddHeaderBtn},
			{"collapse chevron", &rig.tab.ViewGeneratedBtn},
			{"Cookies tab", &rig.tab.CookiesTabBtn},
		} {
			box, ok := rig.hoverBox(c.btn, band, 2, 6)
			if !ok {
				t.Errorf("width %d: %s is not reachable in the request sub-tab row", w, c.name)
				continue
			}
			if box.Max.X > w-4 {
				t.Errorf("width %d: %s spans x=%d..%d, past the pane's right edge %d", w, c.name, box.Min.X, box.Max.X, w-4)
			}
		}
	}
}

func TestFixWSComposerPaneKeepsControls(t *testing.T) {
	rig := newWSRig()
	rig.tab.LayoutMode = LayoutModeHoriz
	rig.size = image.Pt(1000, 700)
	s := rig.tab.EnsureWS()
	s.SplitRatio = 0.3
	rig.frames(4)
	paneRight := 4 + s.splitPaneRec
	area := image.Rect(0, rig.paneTop(), rig.size.X/2+60, rig.size.Y)

	box, ok := rig.hoverBox(&s.ComposeCollapseBtn, area, 3, 6)
	if !ok {
		t.Errorf("Compose collapse chevron is not reachable")
	} else if box.Max.X > paneRight {
		t.Errorf("Compose collapse chevron spans x=%d..%d, past the composer pane's right edge %d", box.Min.X, box.Max.X, paneRight)
	}
	box, ok = rig.hoverBox(&s.InsecureBtn, area, 3, 6)
	if !ok {
		t.Errorf("'skip TLS verify' toggle is not reachable")
	} else if box.Max.X > paneRight || box.Dx() < 60 {
		t.Errorf("'skip TLS verify' toggle spans x=%d..%d (width %d, pane right edge %d): it is clipped", box.Min.X, box.Max.X, box.Dx(), paneRight)
	}
}

func generatedHeader(tab *RequestTab, key string) *HeaderItem {
	for _, h := range tab.Headers {
		if h.IsGenerated && h.Key.Text() == key {
			return h
		}
	}
	return nil
}

func TestFixGeneratedHeaderEditIsHonoured(t *testing.T) {
	rig := newVStackRig()
	req := &model.ParsedRequest{Method: "POST", URL: "http://example.com", Body: "{\n  \"a\": 1\n}", BodyType: model.BodyRaw, Headers: map[string]string{"Authorization": "secret"}}
	rig.tab.LinkedNode = &collections.CollectionNode{Request: req}
	rig.tab.UpdateSystemHeaders()
	rig.frames(3)
	rig.tab.checkDirty()
	if rig.tab.IsDirty {
		t.Fatalf("setup: the tab should start clean")
	}
	ua := generatedHeader(rig.tab, "User-Agent")
	if ua == nil {
		t.Fatalf("setup: no generated User-Agent row")
	}
	ua.Value.SetText("custom-agent/1.0")
	rig.frames(3)
	if ua.IsGenerated {
		t.Errorf("the edited User-Agent row is still flagged auto-generated")
	}
	if !rig.tab.IsDirty {
		t.Errorf("editing the auto User-Agent value did not mark the linked tab dirty")
	}
	rig.tab.SaveToCollection()
	if got := req.Headers["User-Agent"]; got != "custom-agent/1.0" {
		t.Errorf("SaveToCollection stored User-Agent=%q, want the edited value", got)
	}

	wsRig := newWSVRig()
	wsRig.tab.UpdateSystemHeaders()
	wsRig.frames(3)
	wsUA := generatedHeader(wsRig.tab, "User-Agent")
	if wsUA == nil {
		t.Fatalf("setup: no generated User-Agent row in the WS tab")
	}
	wsUA.Value.SetText("browser/9")
	wsRig.frames(3)
	if got := wsRig.tab.wsHandshakeHeaders(nil, nil).Get("User-Agent"); got != "browser/9" {
		t.Errorf("WS handshake User-Agent=%q, want the value typed into the Headers list", got)
	}
}

func TestFixWSComposerWrapToggle(t *testing.T) {
	rig := newWSVRig()
	s := rig.tab.EnsureWS()
	s.HeadersCollapsed = true
	text := strings.Repeat("word ", 400)
	s.ComposerEditor.SetText(text)
	rig.frames(3)
	caretY := func() float32 {
		s.ComposerEditor.SetCaret(len(text), len(text))
		rig.frames(3)
		return s.ComposerEditor.CaretCoords().Y
	}
	wrapped := caretY()
	s.ComposerEditor.SetCaret(0, 0)
	rig.frames(2)
	s.ComposerWrapBtn.Click()
	rig.frames(3)
	if s.ComposerWrap {
		t.Fatalf("setup: the wrap flag should be off after the click")
	}
	unwrapped := caretY()
	if !(unwrapped < wrapped-8) {
		t.Errorf("caret at the end of a 2000-char line sits at y=%.0f with wrap on and y=%.0f with wrap off: the Wrap button changes nothing", wrapped, unwrapped)
	}
}

func TestFixRunnerStartReportsSpecError(t *testing.T) {
	tab := NewRequestTab("run")
	tab.URLInput.SetText("http://127.0.0.1:1/x")
	tab.BodyType = model.BodyBinary
	tab.RunOpen = true
	tab.StartRun(context.Background(), new(app.Window), nil)
	if got := tab.runnerStatusText(); !strings.Contains(got, "no file selected") {
		t.Errorf("START with a binary body and no file: status = %q, want it to say why nothing started", got)
	}
}

func TestFixRunnerClosesBinaryBodyFile(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("an open handle only blocks removal on Windows")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.WriteHeader(200)
	}))
	defer srv.Close()
	path := filepath.Join(t.TempDir(), "body.bin")
	if err := os.WriteFile(path, []byte("payload"), 0o600); err != nil {
		t.Fatal(err)
	}
	tab := NewRequestTab("run")
	tab.Method = "POST"
	tab.URLInput.SetText(srv.URL)
	tab.BodyType = model.BodyBinary
	tab.BinaryFilePath = path
	tab.RunOpen = true
	r := tab.EnsureRun()
	r.IterEditor.SetText("1")
	r.WorkEditor.SetText("1")
	tab.StartRun(context.Background(), new(app.Window), nil)
	deadline := time.Now().Add(10 * time.Second)
	for r.running.Load() && time.Now().Before(deadline) {
		time.Sleep(2 * time.Millisecond)
	}
	if r.running.Load() {
		t.Fatalf("the run did not finish")
	}
	if err := os.Remove(path); err != nil {
		t.Errorf("the body file is still held open after the run: %v", err)
	}
}

func TestFixSearchSpansCapped(t *testing.T) {
	rig := newSearchRig(strings.Repeat("aaaa\n", 600000), false)
	rig.box.Editor.SetText("a")
	rig.box.Open = true
	rig.box.invalidate()
	rig.box.refresh(rig.target(), rig.target().Text(), true)
	if n := len(rig.box.spans); n > 100000 {
		t.Errorf("a 1-character query over a 3 MB document collected %d match spans, want a cap of at most 100000", n)
	}
}

func TestFixSearchDoesNotCopyDocument(t *testing.T) {
	rig := newSearchRig(strings.Repeat("lower case line of text\n", (16<<20)/24), false)
	rig.box.Editor.SetText("zzz")
	gtx := rig.gtx()
	runtime.GC()
	var a, b runtime.MemStats
	runtime.ReadMemStats(&a)
	rig.box.Toggle(gtx, rig.target())
	runtime.ReadMemStats(&b)
	if got := b.TotalAlloc - a.TotalAlloc; got > 2<<20 {
		t.Errorf("opening search on a 16 MB document allocated %d MB, want < 2 MB (the document is copied per query)", got>>20)
	}
}

func TestFixSendPreparationOffUIGoroutine(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.WriteHeader(204)
	}))
	defer srv.Close()
	prev := settings.AutoFormatJSONRequest
	settings.AutoFormatJSONRequest = true
	defer func() { settings.AutoFormatJSONRequest = prev }()

	tab := NewRequestTab("big")
	tab.Method = "POST"
	tab.URLInput.SetText(srv.URL)
	tab.ReqEditor.SetText("[" + strings.Repeat(`{"key":"value value value","n":123456},`, 300000) + "{}]")
	start := time.Now()
	tab.ExecuteRequest(context.Background(), new(app.Window), nil)
	elapsed := time.Since(start)
	deadline := time.Now().Add(60 * time.Second)
	for len(tab.responseChan) == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if len(tab.responseChan) == 0 {
		t.Fatalf("the request never completed")
	}
	res := <-tab.responseChan
	if !strings.HasPrefix(res.status, "204") {
		t.Errorf("status = %q, want 204", res.status)
	}
	if res.respFile != "" {
		_ = os.Remove(res.respFile)
	}
	if elapsed > 250*time.Millisecond {
		t.Errorf("ExecuteRequest held its caller (the frame) for %v preparing a %d MB body, want < 250ms", elapsed.Round(time.Millisecond), tab.ReqEditor.Len()>>20)
	}
}

func TestFixWSDetailTextCapped(t *testing.T) {
	tab := NewRequestTab("ws")
	tab.Method = MethodWS
	s := tab.EnsureWS()
	payload := []byte(strings.Repeat("payload line\n", (4<<20)/13))
	s.appendMessage(WSDisplayMessage{Opcode: ws.OpText, Dir: ws.DirIn, Payload: payload})
	s.Selected = 0
	s.refreshDetail()
	if n := s.DetailEditor.Len(); n > 300000 {
		t.Errorf("the detail editor was handed %d characters of a 4 MB frame, want a cap of at most 300000", n)
	}
}

func TestFixWSListFollowsTail(t *testing.T) {
	rig := newWSVRig()
	s := rig.tab.EnsureWS()
	s.HeadersCollapsed = true
	add := func(n int) {
		for i := 0; i < n; i++ {
			s.appendMessage(WSDisplayMessage{Time: time.Unix(1700000000, 0), Opcode: ws.OpText, Dir: ws.DirIn, Payload: []byte("m")})
		}
	}
	add(200)
	rig.frames(3)
	if p := s.MessagesList.Position; p.First+p.Count < 200 {
		t.Errorf("after 200 messages the list shows rows %d..%d, want it to follow the newest (200)", p.First, p.First+p.Count)
	}
	add(10)
	rig.frames(3)
	if p := s.MessagesList.Position; p.First+p.Count < 210 {
		t.Errorf("after 10 more messages the list shows rows %d..%d, want it to follow the newest (210)", p.First, p.First+p.Count)
	}
	s.MessagesList.ScrollTo(20)
	rig.frames(3)
	add(10)
	rig.frames(3)
	if p := s.MessagesList.Position; p.First > 25 {
		t.Errorf("the user scrolled up to row 20 but new messages yanked the list to row %d", p.First)
	}
}

func TestFixDisabledPartIsToggleable(t *testing.T) {
	rig := newVStackRig()
	rig.tab.HeadersExpanded = false
	rig.tab.BodyType = model.BodyFormData
	part := NewFormPart("k", "v", model.FormPartText, "", 0)
	part.Disabled = true
	rig.tab.FormParts = append(rig.tab.FormParts, part)
	rig.frames(3)
	enabled := false
scan:
	for y := rig.paneTop() + 70; y < rig.paneTop()+rig.paneH(); y += 5 {
		for x := 6; x < 40; x += 4 {
			rig.clickXY(x, y)
			if !part.Disabled {
				enabled = true
				break scan
			}
		}
	}
	if !enabled {
		t.Errorf("no control at the left of a disabled form-data row enables it: the row is shown but never sent")
	}
}

func TestFixBackgroundWSTabDoesNotInvalidate(t *testing.T) {
	wsRig := newWSVRig()
	wsRig.frames(2)
	s := wsRig.tab.EnsureWS()
	if s.notify == nil {
		t.Fatalf("setup: the debouncer should exist after a frame")
	}
	other := newVStackRig()
	other.frames(2)
	s.appendMessage(WSDisplayMessage{Opcode: ws.OpText, Dir: ws.DirIn, Payload: []byte("bg")})
	armed := s.notify.armed.Load()
	time.Sleep(40 * time.Millisecond)
	if armed {
		t.Errorf("a message arriving in a WS tab that is not the one on screen scheduled a window redraw")
	}

	wsRig.frames(2)
	s.appendMessage(WSDisplayMessage{Opcode: ws.OpText, Dir: ws.DirIn, Payload: []byte("fg")})
	armed = s.notify.armed.Load()
	time.Sleep(40 * time.Millisecond)
	if !armed {
		t.Errorf("a message arriving in the visible WS tab must still schedule a redraw")
	}
}

func TestFixPreviewMaxMBHonoured(t *testing.T) {
	path := filepath.Join(t.TempDir(), "resp.txt")
	line := strings.Repeat("x", 99) + "\n"
	if err := os.WriteFile(path, []byte(strings.Repeat(line, (12<<20)/100)), 0o600); err != nil {
		t.Fatal(err)
	}
	fi, _ := os.Stat(path)
	prev := settings.PreviewMaxMB
	defer func() { settings.PreviewMaxMB = prev }()

	settings.PreviewMaxMB = 100
	_, loaded, _, _ := loadPreviewFromFile(path, fi.Size(), &JSONFormatterState{}, "text/plain", 0)
	if loaded != fi.Size() {
		t.Errorf("PreviewMaxMB=100: loaded %d of %d bytes of a 12 MB response, want all of it", loaded, fi.Size())
	}
	settings.PreviewMaxMB = 2
	_, loaded, _, _ = loadPreviewFromFile(path, fi.Size(), &JSONFormatterState{}, "text/plain", 0)
	if loaded != 2<<20 {
		t.Errorf("PreviewMaxMB=2: loaded %d bytes, want %d", loaded, 2<<20)
	}
}

func TestFixGraphQLPaneHasLoadMoreAndErrorRow(t *testing.T) {
	rig := newGQLRig(image.Pt(900, 700))
	rig.tab.RespEditor.SetText("partial body\n")
	rig.tab.respSize = 1000
	rig.tab.respFile = "missing.tmp"
	rig.tab.previewLoaded.Store(13)
	rig.tab.PreviewEnabled = true
	rig.frames(3)
	area := image.Rect(100, rig.paneTop(), rig.size.X, rig.size.Y)
	if _, ok := rig.hoverBox(&rig.tab.LoadMoreBtn, area, 12, 4); !ok {
		t.Errorf("GraphQL response pane has no reachable Load more button for a partially loaded response")
	}
	rig.tab.respFile = ""
	rig.tab.Status = "Error: dial tcp 10.0.0.1:443: connectex: a very long failure description"
	rig.frames(3)
	if _, ok := rig.hoverBox(&rig.tab.ErrDetailsBtn, area, 6, 4); !ok {
		t.Errorf("GraphQL response pane has no reachable error-details toggle for a failed request")
	}
}

func TestFixSearchShortcutIgnoredWhenViewerHidden(t *testing.T) {
	run := newRunnerRig()
	run.frames(3)
	run.frameWithSearchShortcut()
	run.frames(2)
	if run.tab.RespSearch.Open {
		t.Errorf("Ctrl+F in runner mode opened the response search over the runner panel")
	}

	col := newVStackRig()
	col.tab.RespBodyCollapsed = true
	col.frames(3)
	col.frameWithSearchShortcut()
	col.frames(2)
	if col.tab.RespSearch.Open {
		t.Errorf("Ctrl+F with the response pane collapsed opened a search panel that cannot be seen")
	}
}

func TestFixSearchStartsNearViewport(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 600; i++ {
		if i == 5 || i == 400 {
			b.WriteString("needle here\n")
		} else {
			b.WriteString("plain line of text\n")
		}
	}
	rig := newSearchRig(b.String(), false)
	rig.frame()
	rig.v.SetScrollY(rig.v.lastLineHeight * 300)
	rig.frame()
	rig.box.Editor.SetText("needle")
	rig.box.Toggle(rig.gtx(), rig.target())
	rig.frame()
	cur, total := rig.box.Position()
	if total != 2 || cur != 2 {
		t.Errorf("search opened with line 300 at the top of the viewport: current match = %d/%d, want 2/2 (the first match at or below the viewport)", cur, total)
	}
}

func TestFixVarHoverClearedWhenChipScrollsAway(t *testing.T) {
	rig := newSearchEditorRig("{{token}}\n"+strings.Repeat("line\n", 400), false)
	prev := widgets.GlobalVarHover
	defer func() { widgets.GlobalVarHover = prev }()
	widgets.GlobalVarHover = nil
	rig.frame()
	rig.r.Queue(pointer.Event{Kind: pointer.Move, Position: f32.Pt(12, 6), Source: pointer.Mouse})
	rig.frame()
	rig.frame()
	widgets.SweepVarHover()
	if widgets.GlobalVarHover == nil {
		t.Fatalf("setup: hovering the chip did not set the var hover")
	}
	rig.ed.SetScrollY(rig.ed.lastLineHeight * 200)
	rig.frame()
	widgets.SweepVarHover()
	if widgets.GlobalVarHover != nil {
		t.Errorf("the chip scrolled out of the viewport but its hover (and popup) is still alive")
	}
}

func TestFixLargeResponseTokenizesOffFrame(t *testing.T) {
	v := NewResponseViewer()
	v.SetText("[\n" + strings.Repeat("  {\"key\": \"value\", \"n\": 12345},\n", 200000) + "  {}\n]")
	shaper := text.NewShaper(text.WithCollection(gofont.Collection()))
	ops := new(op.Ops)
	frame := func() {
		ops.Reset()
		gtx := layout.Context{Ops: ops, Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(600, 400)), Now: time.Now()}
		ResponseViewerStyle{Viewer: v, Shaper: shaper, TextSize: unit.Sp(13), Lang: syntax.LangJSON}.Layout(gtx)
	}
	frame()
	if v.tokens != nil {
		t.Errorf("the first frame tokenized all %d MB of the response before returning", v.Len()>>20)
	}
	deadline := time.Now().Add(20 * time.Second)
	for v.tokens == nil && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
		frame()
	}
	if len(v.tokens) == 0 || v.tokensTxt != v.Len() {
		t.Fatalf("tokens never arrived for the whole document (tokens=%d covered=%d of %d)", len(v.tokens), v.tokensTxt, v.Len())
	}
	v.Append("\n{\"more\": true}")
	deadline = time.Now().Add(20 * time.Second)
	for v.tokensTxt != v.Len() && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
		frame()
	}
	if v.tokensTxt != v.Len() {
		t.Errorf("appended text was never tokenized (covered %d of %d)", v.tokensTxt, v.Len())
	}
	v.SetText("{}")
	frame()
	if len(v.tokens) == 0 || v.tokensTxt != 2 {
		t.Errorf("a small replacement body must be tokenized in the same frame (tokens=%d covered=%d)", len(v.tokens), v.tokensTxt)
	}
}

func TestFixWSSelectionSurvivesTrim(t *testing.T) {
	rig := newWSVRig()
	s := rig.tab.EnsureWS()
	s.HeadersCollapsed = true
	add := func(n int, payload string) {
		for i := 0; i < n; i++ {
			s.appendMessage(WSDisplayMessage{Time: time.Unix(1700000000, 0), Opcode: ws.OpText, Dir: ws.DirIn, Payload: []byte(payload)})
		}
	}
	add(9400, "old")
	add(1, "keep")
	add(99, "old")
	rig.frames(2)
	s.Selected = 9400
	rig.frames(2)
	if got := s.DetailEditor.Text(); got != "keep" {
		t.Fatalf("setup: detail shows %q, want keep", got)
	}
	add(1500, "new")
	rig.frames(3)
	msgs := wsMessages(s)
	if len(msgs) > 10000 {
		t.Fatalf("log not trimmed: %d", len(msgs))
	}
	if s.Selected < 0 || s.Selected >= len(msgs) || string(msgs[s.Selected].Payload) != "keep" {
		t.Errorf("after the log was trimmed the selection points at index %d, not at the message the user picked", s.Selected)
	}
	if got := s.DetailEditor.Text(); got != "keep" {
		t.Errorf("after the log was trimmed the detail shows %q, want keep", got)
	}
}

func TestSearchShiftEnterGoesToPreviousMatch(t *testing.T) {
	rig := newSearchRig("needle one\nplain\nneedle two\nplain\nneedle three\n", false)
	th := rig.theme()
	frame := func() {
		gtx := rig.gtx()
		rig.box.Process(gtx, rig.target())
		ResponseViewerStyle{Viewer: rig.v, Shaper: rig.shaper, TextSize: unit.Sp(13), Padding: rig.pad}.Layout(gtx)
		SearchOverlay(gtx, th, rig.box)
		rig.r.Frame(rig.ops)
	}
	frame()
	rig.box.Editor.SetText("needle")
	rig.box.Toggle(rig.gtx(), rig.target())
	frame()
	frame()
	frame()
	if cur, total := rig.box.Position(); total != 3 || cur != 1 {
		t.Fatalf("setup: position %d/%d, want 1/3", cur, total)
	}
	rig.r.Queue(key.Event{Name: key.NameReturn, Modifiers: key.ModShift, State: key.Press})
	frame()
	frame()
	if got := rig.box.Editor.Text(); got != "needle" {
		t.Errorf("Shift+Enter changed the query to %q", got)
	}
	if cur, total := rig.box.Position(); total != 3 || cur != 3 {
		t.Errorf("Shift+Enter must go to the previous match (3/3 from 1/3), got %d/%d", cur, total)
	}
}
