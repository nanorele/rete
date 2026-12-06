package mitm

import (
	"bytes"
	"image"
	"image/color"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"rete/internal/ui/theme"
	"rete/internal/ui/widgets"

	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/font"
	"github.com/nanorele/gio/font/gofont"
	"github.com/nanorele/gio/io/input"
	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/text"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget"
	"github.com/nanorele/gio/widget/material"
)

type semLabel struct {
	text   string
	bounds image.Rectangle
}

func (rig *uiRig) pinFont() {
	rig.host.Theme.Shaper = text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection()))
}

func semLabels(r *input.Router) []semLabel {
	var out []semLabel
	for _, n := range r.AppendSemantics(nil) {
		if n.Desc.Label == "" {
			continue
		}
		out = append(out, semLabel{text: n.Desc.Label, bounds: n.Desc.Bounds})
	}
	return out
}

func (rig *uiRig) labels() []semLabel { return semLabels(&rig.r) }

func findLabel(ls []semLabel, txt string) (semLabel, bool) {
	for _, l := range ls {
		if l.text == txt {
			return l, true
		}
	}
	return semLabel{}, false
}

func findLabelPrefix(ls []semLabel, prefix string) (semLabel, bool) {
	for _, l := range ls {
		if strings.HasPrefix(l.text, prefix) {
			return l, true
		}
	}
	return semLabel{}, false
}

func (rig *uiRig) sidebarFrameW(w int) layout.Dimensions {
	gtx := rig.gtx()
	gtx.Constraints = layout.Exact(image.Pt(w, rig.sz.Y))
	dims := rig.s.LayoutSidebar(gtx, rig.host)
	rig.r.Frame(gtx.Ops)
	return dims
}

func (rig *uiRig) click(x, y float32) {
	rig.press(x, y)
	rig.release(x, y)
}

func TestAudit01_StopReleasesHeldMessage(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	defer upstream.Close()

	p := NewProxy(NewStore())
	if err := p.Start("127.0.0.1:0"); err != nil {
		t.Fatalf("start: %v", err)
	}
	p.Manual.SetOn(true)
	t.Cleanup(func() { p.Manual.SetOn(false) })

	proxyURL, _ := url.Parse("http://" + p.Addr())
	cl := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)}, Timeout: 20 * time.Second}
	go func() {
		resp, err := cl.Get(upstream.URL + "/held")
		if err == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
		}
	}()
	waitQueue(t, p.Manual, 1)

	stopped := make(chan struct{})
	go func() {
		p.Stop()
		close(stopped)
	}()
	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("Stop did not return within 3s while a message was held in the intercept queue (UI goroutine would hang)")
	}
	if n := p.Manual.Len(); n != 0 {
		t.Errorf("held queue still has %d entries after Stop", n)
	}
}

func TestAudit01_StopDoesNotWaitForUpstream(t *testing.T) {
	release := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer upstream.Close()
	defer close(release)

	p := NewProxy(NewStore())
	if err := p.Start("127.0.0.1:0"); err != nil {
		t.Fatalf("start: %v", err)
	}
	proxyURL, _ := url.Parse("http://" + p.Addr())
	cl := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)}, Timeout: 20 * time.Second}
	go func() {
		resp, err := cl.Get(upstream.URL + "/slow")
		if err == nil {
			_ = resp.Body.Close()
		}
	}()
	deadline := time.Now().Add(2 * time.Second)
	for p.Store.Len() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if p.Store.Len() == 0 {
		t.Fatal("precondition: the slow request never reached the proxy")
	}
	time.Sleep(50 * time.Millisecond)

	start := time.Now()
	stopped := make(chan struct{})
	go func() {
		p.Stop()
		close(stopped)
	}()
	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("Stop blocked for more than 3s on an in-flight upstream request")
	}
	if d := time.Since(start); d > time.Second {
		t.Errorf("Stop took %v with an in-flight upstream request, want well under 1s", d)
	}
}

func TestAudit01_HoldAfterStopDoesNotBlock(t *testing.T) {
	p := NewProxy(NewStore())
	if err := p.Start("127.0.0.1:0"); err != nil {
		t.Fatalf("start: %v", err)
	}
	p.Manual.SetOn(true)
	t.Cleanup(func() { p.Manual.SetOn(false) })
	p.Stop()

	done := make(chan bool, 1)
	go func() {
		_, _, _, _, drop := p.processRequest(&Flow{ID: 1, Host: "x"}, "GET", "/", "HTTP/1.1", nil, nil, true)
		done <- drop
	}()
	select {
	case drop := <-done:
		if !drop {
			t.Error("a message that reaches the interceptor after Stop must be dropped")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("a message arriving after Stop was parked in the intercept queue forever")
	}
}

func bigTextBody(lines int) []byte {
	var sb strings.Builder
	for i := 0; i < lines; i++ {
		sb.WriteString("line of response text number ")
		sb.WriteString(strings.Repeat("x", i%7))
		sb.WriteString("\n")
	}
	return []byte(sb.String())
}

func TestAudit02_InspectorKeepsScrollWhenOtherFlowsArrive(t *testing.T) {
	rig := newUIRig(t, image.Pt(1200, 800))
	rig.pinFont()
	id := addFlow(rig, "/big.txt", "text/plain", bigTextBody(2000), 0)
	rig.s.Selected = id
	rig.s.ActTab = 1
	for _, mode := range []struct {
		name       string
		renderMode int
		secTab     int
	}{{"raw", 0, 0}, {"pretty-body", 1, 1}, {"hex", 2, 0}, {"render", 3, 0}} {
		t.Run(mode.name, func(t *testing.T) {
			rig.s.RenderMode = mode.renderMode
			rig.s.SecTab = mode.secTab
			rig.frames(3)
			n := rig.s.BodyViewer.Len()
			rig.s.BodyViewer.SetCaret(n/2, n/2+8)
			rig.frames(3)
			if got := rig.s.BodyViewer.GetScrollY(); got < 100 {
				t.Fatalf("precondition: viewer did not scroll to the selection, got %d", got)
			}
			before := rig.s.BodyViewer.GetScrollY()

			addFlow(rig, "/other", "text/plain", []byte("unrelated"), time.Second)
			rig.frames(2)
			rig.s.Store.SetAnnotation(id, "red", "note")
			rig.frames(2)

			if got := rig.s.BodyViewer.GetScrollY(); got != before {
				t.Errorf("scroll position reset from %d to %d when an unrelated flow was captured", before, got)
			}
			if got := rig.s.BodyViewer.SelectedText(); got == "" {
				t.Errorf("selection was cleared when an unrelated flow was captured")
			}
		})
	}
}

func TestAudit02_InspectorRefreshesWhenSelectedFlowChanges(t *testing.T) {
	rig := newUIRig(t, image.Pt(1200, 800))
	rig.pinFont()
	f := rig.s.Store.Add(&Flow{Kind: FlowHTTP, Method: "GET", Host: "a.example.com", Path: "/x", URL: "https://a.example.com/x", Version: "HTTP/1.1"})
	rig.s.Selected = f.ID
	rig.s.ActTab = 1
	rig.s.RenderMode = 0
	rig.frames(3)
	rig.s.Store.Update(f, func() {
		f.Status = "200 OK"
		f.StatusCode = 200
		f.RespHeaders = [][2]string{{"Content-Type", "text/plain"}}
		f.RespBody = []byte("arrived later")
		f.Ended = time.Unix(1700000001, 0)
	})
	rig.frames(3)
	if got := rig.s.BodyViewer.Text(); !strings.Contains(got, "arrived later") {
		t.Errorf("viewer did not pick up the response of the selected flow: %q", got)
	}
}

func TestAudit02_WSDetailNotRebuiltPerMessage(t *testing.T) {
	rig := newUIRig(t, image.Pt(1200, 800))
	rig.pinFont()
	seedFlows(rig.s)
	rig.s.View = ViewWebSockets
	rig.s.WSSelected = rig.s.Proxy.WS.Snapshot()[0].ID
	rig.frames(3)
	if len(rig.s.paneCache.lines) == 0 {
		t.Fatal("precondition: ws detail lines not built")
	}
	before := &rig.s.paneCache.lines[0]
	rig.s.Proxy.WS.Add(&WSMessage{URL: "wss://ws.example.com/socket", Opcode: 1, Payload: []byte("another")})
	rig.frames(2)
	if after := &rig.s.paneCache.lines[0]; after != before {
		t.Error("selected WebSocket payload was re-split when an unrelated message arrived")
	}
}

func TestAudit04_ForwardUneditedIsByteIdentical(t *testing.T) {
	body := []byte{0x1f, 0x8b, 0x08, 0x00, '\n', 0xff, 0xfe, '\r', 'a', '\n', '\n', 0x00, '\r', '\n', 'z'}
	for _, edited := range []string{"nil", "same-bytes"} {
		t.Run("response/"+edited, func(t *testing.T) {
			p := NewProxy(NewStore())
			p.Manual.SetOn(true)
			p.Manual.SetInterceptResponses(true)
			defer p.Manual.SetOn(false)
			res := make(chan []byte, 1)
			go func() {
				_, _, b, _ := p.processResponse(&Flow{ID: 3, Host: "x"}, "200 OK", "HTTP/1.1",
					[][2]string{{"Content-Type", "application/octet-stream"}, {"Content-Length", "15"}}, body, true)
				res <- b
			}()
			waitQueue(t, p.Manual, 1)
			h := p.Manual.Queue()[0]
			if edited == "nil" {
				p.Manual.Forward(h.ID, nil)
			} else {
				p.Manual.Forward(h.ID, append([]byte(nil), h.Raw...))
			}
			if got := <-res; !bytes.Equal(got, body) {
				t.Errorf("unedited response body was altered on Forward:\n got %q\nwant %q", got, body)
			}
		})
		t.Run("request/"+edited, func(t *testing.T) {
			p := NewProxy(NewStore())
			p.Manual.SetOn(true)
			defer p.Manual.SetOn(false)
			res := make(chan []byte, 1)
			go func() {
				_, _, _, b, _ := p.processRequest(&Flow{ID: 4, Host: "x"}, "POST", "/up", "HTTP/1.1",
					[][2]string{{"Host", "x"}, {"Content-Length", "15"}}, body, true)
				res <- b
			}()
			waitQueue(t, p.Manual, 1)
			h := p.Manual.Queue()[0]
			if edited == "nil" {
				p.Manual.Forward(h.ID, nil)
			} else {
				p.Manual.Forward(h.ID, append([]byte(nil), h.Raw...))
			}
			if got := <-res; !bytes.Equal(got, body) {
				t.Errorf("unedited request body was altered on Forward:\n got %q\nwant %q", got, body)
			}
		})
	}
}

func TestAudit04_EditedBodyIgnoresStaleContentLength(t *testing.T) {
	p := NewProxy(NewStore())
	p.Manual.SetOn(true)
	p.Manual.SetInterceptResponses(true)
	defer p.Manual.SetOn(false)
	type result struct {
		status string
		body   []byte
	}
	res := make(chan result, 1)
	go func() {
		st, _, b, _ := p.processResponse(&Flow{ID: 3, Host: "x"}, "200 OK", "HTTP/1.1",
			[][2]string{{"Content-Type", "text/plain"}, {"Content-Length", "4"}}, []byte("orig"), true)
		res <- result{st, b}
	}()
	waitQueue(t, p.Manual, 1)
	h := p.Manual.Queue()[0]
	edited := strings.Replace(string(h.Raw), "orig", "a much longer body\nwith a bare newline", 1)
	p.Manual.Forward(h.ID, []byte(edited))
	got := <-res
	if string(got.body) != "a much longer body\nwith a bare newline" {
		t.Errorf("edited body was truncated or rewritten: %q", got.body)
	}
}

func heldRig(t *testing.T, raw []byte) (*uiRig, chan []byte) {
	t.Helper()
	rig := newUIRig(t, image.Pt(1200, 800))
	rig.pinFont()
	rig.s.Proxy.Manual.SetOn(true)
	t.Cleanup(func() { rig.s.Proxy.Manual.SetOn(false) })
	out := make(chan []byte, 1)
	go func() {
		edited, _ := rig.s.Proxy.Manual.Hold(&Held{Kind: HeldResponse, Method: "GET", URL: "https://x/y", Raw: raw})
		out <- edited
	}()
	waitQueue(t, rig.s.Proxy.Manual, 1)
	rig.s.View = ViewIntercept
	rig.frames(3)
	return rig, out
}

func TestAudit04_HeldEditorIsCapped(t *testing.T) {
	head := "HTTP/1.1 200 OK\r\nContent-Type: application/javascript\r\n\r\n"
	raw := append([]byte(head), bytes.Repeat([]byte("var a = 1;\n"), 200000)...)
	rig, out := heldRig(t, raw)
	if n := len(rig.s.HeldEditor.Text()); n > 600*1024 {
		t.Errorf("held message of %d bytes was loaded into the editor in full (%d bytes); it must be capped", len(raw), n)
	}
	rig.s.ForwardBtn.Click()
	rig.frames(2)
	select {
	case got := <-out:
		if !bytes.Equal(got, raw) {
			t.Errorf("forwarding an oversized message without edits changed it: %d bytes -> %d bytes", len(raw), len(got))
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Forward did not release the held message")
	}
}

func TestAudit04_HeldBinaryBodyStaysOutOfTheEditor(t *testing.T) {
	head := "HTTP/1.1 200 OK\r\nContent-Type: image/png\r\n\r\n"
	body := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0x00, 0xff, '\n', 0xfe}
	raw := append([]byte(head), body...)
	rig, out := heldRig(t, raw)
	if txt := rig.s.HeldEditor.Text(); strings.Contains(txt, "PNG") {
		t.Errorf("binary body was put into the text editor: %q", txt)
	}
	rig.s.ForwardBtn.Click()
	rig.frames(2)
	select {
	case got := <-out:
		if !bytes.Equal(got, raw) {
			t.Errorf("forwarding a binary message without edits changed it:\n got %q\nwant %q", got, raw)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Forward did not release the held message")
	}
}

func TestAudit04_HeldHeaderEditKeepsBinaryBody(t *testing.T) {
	head := "HTTP/1.1 200 OK\r\nContent-Type: image/png\r\n\r\n"
	body := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0x00, 0xff, '\n', 0xfe}
	raw := append([]byte(head), body...)
	rig, out := heldRig(t, raw)
	rig.s.HeldEditor.SetText(strings.Replace(rig.s.HeldEditor.Text(), "200 OK", "404 Not Found", 1))
	rig.s.ForwardBtn.Click()
	rig.frames(2)
	select {
	case got := <-out:
		er, ok := parseResponseRaw(got)
		if !ok {
			t.Fatalf("edited message does not parse: %q", got)
		}
		if er.Status != "404 Not Found" {
			t.Errorf("header edit lost: status %q", er.Status)
		}
		if !bytes.Equal(er.Body, body) {
			t.Errorf("binary body changed after a header-only edit:\n got %q\nwant %q", er.Body, body)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Forward did not release the held message")
	}
}

func TestAudit06_BindAddrCanBeCleared(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 800))
	rig.frames(2)
	if rig.s.BindAddr.Text() != DefaultAddr {
		t.Fatalf("precondition: bind = %q", rig.s.BindAddr.Text())
	}
	rig.s.BindAddr.SetText("")
	rig.frames(2)
	rig.sidebarFrames(1)
	if got := rig.s.BindAddr.Text(); got != "" {
		t.Errorf("emptied Bind field was refilled with %q", got)
	}
	rig.s.BindAddr.Insert("0.0.0.0:9000")
	rig.frames(2)
	if got := rig.s.BindAddr.Text(); got != "0.0.0.0:9000" {
		t.Errorf("typing after clearing produced %q, want 0.0.0.0:9000", got)
	}
}

func TestAudit06_TargetDelayCanBeCleared(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 800))
	rig.s.SecTargetsOpen = true
	rig.s.Proxy.Targets.Add(&Target{Domain: "shop.example.com", Upstream: UpstreamAuto, TLS: TLSDecrypt, Delay: 250 * time.Millisecond})
	rig.sidebarFrames(2)
	row := rig.s.TargetRows["shop.example.com"]
	row.Expanded = true
	rig.sidebarFrames(2)
	if got := row.DelayInput.Text(); got != "250" {
		t.Fatalf("precondition: delay field = %q, want the stored 250", got)
	}
	row.DelayInput.SetText("")
	rig.sidebarFrames(3)
	if got := row.DelayInput.Text(); got != "" {
		t.Errorf("emptied Delay field was refilled with %q", got)
	}
	if got := rig.s.Proxy.Targets.Snapshot()[0].Delay; got != 0 {
		t.Errorf("an emptied Delay field must mean no delay, target still has %v", got)
	}
}

func TestAudit07_ParamsKeepSourceOrder(t *testing.T) {
	f := &Flow{
		Path:       "/search?zeta=1&alpha=2&mid=3&beta=4&omega=5&gamma=6",
		ReqHeaders: [][2]string{{"Content-Type", "application/x-www-form-urlencoded"}},
		ReqBody:    []byte("y=1&x=2&w=3&v=4"),
	}
	want := []string{"zeta", "alpha", "mid", "beta", "omega", "gamma", "(body) y", "(body) x", "(body) w", "(body) v"}
	for i := 0; i < 30; i++ {
		got := parseParams(f)
		keys := make([]string, len(got))
		for j, kv := range got {
			keys[j] = kv[0]
		}
		if strings.Join(keys, ",") != strings.Join(want, ",") {
			t.Fatalf("call %d: params order = %v, want source order %v", i, keys, want)
		}
	}
}

func TestAudit07_ParamsAndCookiesDoNotShareHeaderScroll(t *testing.T) {
	rig := newUIRig(t, image.Pt(1200, 800))
	rig.pinFont()
	var hdrs [][2]string
	for i := 0; i < 80; i++ {
		hdrs = append(hdrs, [2]string{"X-Header-" + strings.Repeat("a", i%5), "v"})
	}
	hdrs = append(hdrs, [2]string{"Cookie", "a=1; b=2"})
	f := rig.s.Store.Add(&Flow{Kind: FlowHTTP, Method: "GET", Host: "a.example.com", Path: "/x?p=1&q=2", URL: "https://a.example.com/x?p=1&q=2",
		ReqHeaders: hdrs, RespHeaders: append([][2]string{{"Set-Cookie", "s=1"}}, hdrs...), Status: "200 OK", StatusCode: 200,
		Started: time.Unix(1700000000, 0), Ended: time.Unix(1700000001, 0)})
	rig.s.Selected = f.ID
	rig.s.RenderMode = 1
	rig.s.SecTab = 0
	rig.frames(2)
	rig.s.ReqHeadersList.Position.First = 40
	rig.s.ReqHeadersList.Position.BeforeEnd = true
	rig.frames(2)
	rig.s.SecTab = 2
	rig.frames(2)
	rig.s.SecTab = 0
	rig.frames(2)
	if got := rig.s.ReqHeadersList.Position.First; got != 40 {
		t.Errorf("visiting the Params tab moved the Headers list from row 40 to row %d", got)
	}
	rig.s.ActTab = 1
	rig.frames(2)
	rig.s.RespHeadersList.Position.First = 40
	rig.s.RespHeadersList.Position.BeforeEnd = true
	rig.frames(2)
	rig.s.SecTab = 3
	rig.frames(2)
	rig.s.SecTab = 0
	rig.frames(2)
	if got := rig.s.RespHeadersList.Position.First; got != 40 {
		t.Errorf("visiting the Cookies tab moved the Headers list from row 40 to row %d", got)
	}
}

func TestAudit11_RowClickFollowsTheFlowNotTheIndex(t *testing.T) {
	rig := newUIRig(t, image.Pt(1400, 800))
	rig.pinFont()
	for i := 0; i < 5; i++ {
		addFlow(rig, "/row-"+string(rune('a'+i)), "text/plain", []byte("x"), time.Duration(i)*time.Second)
	}
	rig.s.SortColumn = "#"
	rig.s.SortAsc = false
	rig.frames(2)

	target, ok := findLabel(rig.labels(), "api.example.com/row-c")
	if !ok {
		t.Fatal("precondition: row for /row-c not on screen")
	}
	var wantID uint64
	for _, f := range rig.s.Store.Snapshot() {
		if f.Path == "/row-c" {
			wantID = f.ID
		}
	}
	x, y := float32(target.bounds.Min.X+20), float32(target.bounds.Min.Y+6)
	rig.r.Queue(pointerPress(x, y))
	rig.r.Queue(pointerRelease(x, y))
	addFlow(rig, "/row-new", "text/plain", []byte("x"), 10*time.Second)
	rig.frames(3)
	if rig.s.Selected != wantID {
		var got string
		if f := rig.s.Store.FindByID(rig.s.Selected); f != nil {
			got = f.Path
		}
		t.Errorf("clicked the /row-c row, but a flow that arrived before the next frame shifted the rows and %q got selected", got)
	}
}

func TestAudit15_SkipStaticPresetSkipsStaticFiles(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 800))
	rig.s.SecIRulesOpen = true
	rig.sidebarFrames(2)
	rig.s.IRulePresetImg.Click()
	rig.sidebarFrames(2)

	ir := rig.s.Proxy.IRules
	for _, path := range []string{"/app.js", "/site.css", "/logo.png", "/photo.JPG?v=2"} {
		if ir.ShouldIntercept(HeldRequest, &Flow{Host: "x", Path: path}, true) {
			t.Errorf("after the \"skip images / CSS / JS\" preset, %s is still paused", path)
		}
	}
	for _, path := range []string{"/api/login", "/index.html", "/"} {
		if !ir.ShouldIntercept(HeldRequest, &Flow{Host: "x", Path: path}, true) {
			t.Errorf("after the \"skip images / CSS / JS\" preset, %s is no longer paused", path)
		}
	}
}

func TestAudit12_IdleHistoryFrameDoesNotResortEverything(t *testing.T) {
	rig := newUIRig(t, image.Pt(1400, 800))
	rig.pinFont()
	base := time.Unix(1700000000, 0)
	for i := 0; i < MaxFlows; i++ {
		rig.s.Store.Add(&Flow{Kind: FlowHTTP, Method: "GET", Host: "host-" + strings.Repeat("z", i%13) + ".example.com",
			Path: "/p/" + strings.Repeat("q", i%17), StatusCode: 200, Status: "200 OK",
			Started: base, Ended: base.Add(time.Millisecond)})
	}
	rig.s.SortColumn = "Host / Path"
	rig.s.Filter.SetText("example")
	rig.frames(3)
	allocs := testing.AllocsPerRun(5, func() { rig.frame() })
	if allocs > 20000 {
		t.Errorf("an idle History frame over %d flows allocates %.0f objects; filter+sort must be cached between store changes", MaxFlows, allocs)
	}
}

func TestAudit12_OnlyVisibleRowsKeepHandlers(t *testing.T) {
	rig := newUIRig(t, image.Pt(1400, 800))
	rig.pinFont()
	base := time.Unix(1700000000, 0)
	for i := 0; i < MaxFlows; i++ {
		rig.s.Store.Add(&Flow{Kind: FlowHTTP, Method: "GET", Host: "h.example.com", Path: "/p", StatusCode: 200,
			Started: base, Ended: base.Add(time.Millisecond)})
	}
	rig.frames(3)
	live := 0
	for _, c := range rig.s.RowClicks {
		if c != nil {
			live++
		}
	}
	if live > 200 {
		t.Errorf("%d row widgets are polled every frame for %d flows; only the rows on screen should be", live, MaxFlows)
	}
}

func pointerPress(x, y float32) pointer.Event {
	return pointer.Event{Kind: pointer.Press, Position: f32.Pt(x, y), Buttons: pointer.ButtonPrimary, Source: pointer.Mouse}
}

func pointerRelease(x, y float32) pointer.Event {
	return pointer.Event{Kind: pointer.Release, Position: f32.Pt(x, y), Source: pointer.Mouse}
}

func TestAudit12_CaptureBurstIsCoalescedAndGatedByVisibility(t *testing.T) {
	rig := newUIRig(t, image.Pt(1200, 800))
	rig.frames(1)
	var n atomic.Int32
	rig.s.redraw.mu.Lock()
	rig.s.redraw.fire = func() { n.Add(1) }
	rig.s.redraw.mu.Unlock()

	for i := 0; i < 300; i++ {
		rig.s.Store.Add(&Flow{Kind: FlowHTTP, Method: "GET", Host: "h.example.com", Path: "/p"})
	}
	time.Sleep(200 * time.Millisecond)
	if got := n.Load(); got == 0 {
		t.Error("a capture burst must still redraw the visible Proxy section")
	} else if got > 12 {
		t.Errorf("300 captures in one burst invalidated the window %d times; they must be coalesced", got)
	}

	rig.s.SetSectionVisible(false)
	time.Sleep(100 * time.Millisecond)
	n.Store(0)
	for i := 0; i < 50; i++ {
		rig.s.Store.Add(&Flow{Kind: FlowHTTP, Method: "GET", Host: "h.example.com", Path: "/p"})
	}
	time.Sleep(150 * time.Millisecond)
	if got := n.Load(); got != 0 {
		t.Errorf("captures invalidated the window %d times while the Proxy section was hidden", got)
	}

	rig.s.SetSectionVisible(true)
	rig.s.Store.Add(&Flow{Kind: FlowHTTP, Method: "GET", Host: "h.example.com", Path: "/p"})
	time.Sleep(150 * time.Millisecond)
	if got := n.Load(); got == 0 {
		t.Error("captures must redraw again once the Proxy section is visible")
	}
}

func textWidth(th *material.Theme, size unit.Sp, txt string, bold bool) int {
	gtx := layout.Context{
		Ops:         new(op.Ops),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Constraints{Max: image.Pt(1<<20, 1<<20)},
	}
	lbl := material.Label(th, size, txt)
	if bold {
		lbl.Font.Weight = font.Bold
	}
	return lbl.Layout(gtx).Size.X
}

func (rig *uiRig) sidebarClick(w int, x, y float32) {
	rig.r.Queue(pointerPress(x, y))
	rig.sidebarFrameW(w)
	rig.r.Queue(pointerRelease(x, y))
	rig.sidebarFrameW(w)
	rig.sidebarFrameW(w)
}

func mustLabel(t *testing.T, ls []semLabel, txt string) semLabel {
	t.Helper()
	l, ok := findLabel(ls, txt)
	if !ok {
		t.Fatalf("label %q is not on screen", txt)
	}
	return l
}

func TestAudit05_StatusBannerIsRendered(t *testing.T) {
	rig := newUIRig(t, image.Pt(1200, 700))
	rig.pinFont()
	msg := "Start failed: listen tcp 127.0.0.1:8888: bind: address already in use"
	rig.s.StatusBanner = msg
	rig.frames(2)
	l, ok := findLabel(rig.labels(), msg)
	if !ok {
		t.Fatalf("StatusBanner %q is set but drawn nowhere", msg)
	}
	if l.bounds.Min.Y < 0 || l.bounds.Min.Y >= rig.sz.Y || l.bounds.Dx() < 200 {
		t.Errorf("status banner is off-screen or squeezed: %v", l.bounds)
	}
}

func TestAudit05_StubButtonsAreGone(t *testing.T) {
	rig := newUIRig(t, image.Pt(1400, 800))
	rig.pinFont()
	seedFlows(rig.s)
	rig.s.Selected = rig.s.Store.Snapshot()[0].ID
	rig.frames(2)
	ls := rig.labels()
	for _, stub := range []string{"Repeater", "Intruder", "Comparer", "Decoder"} {
		if _, ok := findLabel(ls, stub); ok {
			t.Errorf("inspector still shows the %q button, which does nothing", stub)
		}
	}
	mustLabel(t, ls, "Copy")

	rig.s.CtxOpen = true
	rig.s.CtxFlowID = rig.s.Selected
	rig.s.CtxPos.X, rig.s.CtxPos.Y = 300, 200
	rig.frames(2)
	ls = rig.labels()
	for _, stub := range []string{"Send to Repeater", "Repeat request"} {
		if _, ok := findLabel(ls, stub); ok {
			t.Errorf("row menu still offers %q, which does nothing", stub)
		}
	}
	mustLabel(t, ls, "Copy URL")
}

func TestAudit05_InterceptActionStubIsGone(t *testing.T) {
	rig, _ := heldRig(t, []byte("GET / HTTP/1.1\r\nHost: x\r\n\r\n"))
	if _, ok := findLabelPrefix(rig.labels(), "Action"); ok {
		t.Error("Intercept view still shows the \"Action\" button, which is never handled")
	}
	mustLabel(t, rig.labels(), "Forward")
}

func TestAudit08_HistoryHeaderAlignsWithRows(t *testing.T) {
	rig := newUIRig(t, image.Pt(1400, 800))
	rig.pinFont()
	seedFlows(rig.s)
	rig.frames(3)
	ls := rig.labels()
	pairs := [][2]string{{"Src", "rev"}, {"Status", "500"}, {"Size", "31B"}, {"Time", "3.00s"}}
	for _, p := range pairs {
		h, r := mustLabel(t, ls, p[0]), mustLabel(t, ls, p[1])
		if h.bounds.Min.X != r.bounds.Min.X || h.bounds.Max.X != r.bounds.Max.X {
			t.Errorf("column %q: header spans x=%d..%d but its cells span x=%d..%d", p[0], h.bounds.Min.X, h.bounds.Max.X, r.bounds.Min.X, r.bounds.Max.X)
		}
	}
}

func TestAudit08_WSHeaderAlignsWithRows(t *testing.T) {
	rig := newUIRig(t, image.Pt(1400, 800))
	rig.pinFont()
	seedFlows(rig.s)
	rig.s.View = ViewWebSockets
	rig.frames(3)
	ls := rig.labels()
	msgs := rig.s.Proxy.WS.Snapshot()
	pairs := [][2]string{{"Len", "11"}, {"Time", msgs[0].Time.Format("15:04:05.000")}}
	for _, p := range pairs {
		h, r := mustLabel(t, ls, p[0]), mustLabel(t, ls, p[1])
		if h.bounds.Min.X != r.bounds.Min.X || h.bounds.Max.X != r.bounds.Max.X {
			t.Errorf("column %q: header spans x=%d..%d but its cells span x=%d..%d", p[0], h.bounds.Min.X, h.bounds.Max.X, r.bounds.Min.X, r.bounds.Max.X)
		}
	}
}

func TestAudit09_HistoryHostColumnSurvivesNarrowPane(t *testing.T) {
	for _, w := range []int{700, 560, 420} {
		rig := newUIRig(t, image.Pt(w, 500))
		rig.pinFont()
		seedFlows(rig.s)
		rig.s.Selected = rig.s.Store.Snapshot()[0].ID
		rig.frames(3)
		ls := rig.labels()
		h := mustLabel(t, ls, "Host / Path")
		if h.bounds.Dx() < 100 {
			t.Errorf("section %dpx: Host / Path column is only %dpx wide", w, h.bounds.Dx())
		}
		r := mustLabel(t, ls, "shop.example.com/checkout")
		if r.bounds.Dx() < 100 {
			t.Errorf("section %dpx: host cell is only %dpx wide", w, r.bounds.Dx())
		}
	}
}

func TestAudit09_BodySplitNeverGoesNegative(t *testing.T) {
	for _, w := range []int{250, 200} {
		rig := newUIRig(t, image.Pt(w, 400))
		rig.pinFont()
		seedFlows(rig.s)
		rig.s.Selected = rig.s.Store.Snapshot()[0].ID
		rig.frames(3)
		if rig.s.LeftDrawn > w {
			t.Errorf("section %dpx: centre pane laid out %dpx wide, leaving the inspector a negative width", w, rig.s.LeftDrawn)
		}
		for _, l := range rig.labels() {
			if l.bounds.Min.X > w {
				t.Errorf("section %dpx: %q is laid out at x=%d, past the right edge", w, l.text, l.bounds.Min.X)
				break
			}
		}
	}
}

func TestAudit09_InspectorCopyFitsNarrowInspector(t *testing.T) {
	for _, w := range []int{1029, 760, 600} {
		rig := newUIRig(t, image.Pt(w, 600))
		rig.pinFont()
		seedFlows(rig.s)
		rig.s.Selected = rig.s.Store.Snapshot()[0].ID
		rig.frames(3)
		l := mustLabel(t, rig.labels(), "Copy")
		need := textWidth(rig.host.Theme, unit.Sp(12), "Copy", false)
		if l.bounds.Dx() < need || l.bounds.Min.X+need > w {
			t.Errorf("section %dpx: Copy label has %dpx at x=%d, needs %dpx", w, l.bounds.Dx(), l.bounds.Min.X, need)
		}
	}
}

func TestAudit09_SubHeaderFitsMinimumWindow(t *testing.T) {
	const w = 319
	rig := newUIRig(t, image.Pt(w, 328))
	rig.pinFont()
	rig.frames(3)
	ls := rig.labels()
	for _, seg := range []string{"Intercept", "History", "WebSockets"} {
		l := mustLabel(t, ls, seg)
		need := textWidth(rig.host.Theme, unit.Sp(12), seg, true)
		if l.bounds.Min.X+need > w {
			t.Errorf("segment %q runs past the right edge: x=%d needs %dpx of %d", seg, l.bounds.Min.X, need, w)
		}
	}
	if _, ok := findLabel(ls, "Bind:"); !ok {
		t.Error("Bind address is not reachable at the minimum window width")
	}
	f, ok := findLabel(ls, "filter flows…")
	if !ok {
		t.Fatal("filter box is not on screen")
	}
	if f.bounds.Min.X+60 > w {
		t.Errorf("filter box starts at x=%d of %d: it runs off the right edge", f.bounds.Min.X, w)
	}
}

func sectionHeaderY(t *testing.T, rig *uiRig, title string) float32 {
	t.Helper()
	l := mustLabel(t, rig.labels(), title)
	return float32(l.bounds.Min.Y + 6)
}

func TestAudit10_SectionHeaderRowToggles(t *testing.T) {
	const w = 213
	rig := newUIRig(t, image.Pt(1200, 800))
	rig.pinFont()
	rig.s.SecTargetsOpen, rig.s.SecTLSOpen = false, false
	rig.sidebarFrameW(w)
	rig.sidebarFrameW(w)
	if rig.s.SecMROpen {
		t.Fatal("precondition: Match & Replace must start collapsed")
	}
	y := sectionHeaderY(t, rig, "Match & Replace")
	rig.sidebarClick(w, 40, y)
	if !rig.s.SecMROpen {
		t.Error("clicking the section title did not expand the section; only the chevron toggles")
	}
	y = sectionHeaderY(t, rig, "Match & Replace")
	rig.sidebarClick(w, 110, y)
	if rig.s.SecMROpen {
		t.Error("clicking the header row again did not collapse the section")
	}
}

func TestAudit10_ChevronStaysOnScreenInNarrowSidebar(t *testing.T) {
	const w = 124
	rig := newUIRig(t, image.Pt(1200, 800))
	rig.pinFont()
	rig.s.SecTargetsOpen, rig.s.SecTLSOpen = false, false
	rig.s.Proxy.Targets.Add(&Target{Domain: "a.example.com"})
	rig.s.Proxy.Targets.Add(&Target{Domain: "b.example.com"})
	rig.sidebarFrameW(w)
	rig.sidebarFrameW(w)
	l, ok := findLabelPrefix(rig.labels(), "Targets")
	if !ok {
		t.Fatal("Targets header not on screen")
	}
	rig.sidebarClick(w, float32(w-14), float32(l.bounds.Min.Y+6))
	if !rig.s.SecTargetsOpen {
		t.Errorf("clicking the right end of the Targets header (x=%d of %d) did not expand it: the chevron is off-screen", w-14, w)
	}
}

func TestAudit10_AccordionRowsFitDefaultSidebar(t *testing.T) {
	const w = 213
	rig := newUIRig(t, image.Pt(1200, 2400))
	rig.pinFont()
	rig.s.SecTargetsOpen, rig.s.SecTLSOpen, rig.s.SecMROpen = true, true, true
	rig.s.Proxy.Targets.Add(&Target{Domain: "shop.example.com", Upstream: UpstreamAuto, TLS: TLSDecrypt})
	rig.sidebarFrameW(w)
	rig.s.TargetRows["shop.example.com"].Expanded = true
	rig.sidebarFrameW(w)
	rig.sidebarFrameW(w)
	ls := rig.labels()
	th := rig.host.Theme
	checks := []struct {
		txt  string
		size unit.Sp
		bold bool
	}{
		{"regex", 11, false},
		{"DoH resolve", 11, false},
		{"Export PEM", 12, false},
		{"Export DER", 12, false},
		{"Remove", 12, false},
		{"request", 12, false},
		{"header", 12, false},
	}
	for _, c := range checks {
		l, ok := findLabel(ls, c.txt)
		if !ok {
			t.Errorf("%q is not on screen in a %dpx sidebar", c.txt, w)
			continue
		}
		need := textWidth(th, c.size, c.txt, c.bold)
		if l.bounds.Dx() < need || l.bounds.Min.X+need > w {
			t.Errorf("%q does not fit a %dpx sidebar: %dpx available at x=%d, needs %dpx", c.txt, w, l.bounds.Dx(), l.bounds.Min.X, need)
		}
	}
}

func TestAudit13_ModalCardClickDoesNotDismiss(t *testing.T) {
	rig := newUIRig(t, image.Pt(1200, 800))
	rig.pinFont()
	seedFlows(rig.s)
	rig.s.ClearConfirmOpen = true
	rig.frames(2)
	l, ok := findLabelPrefix(rig.labels(), "Clear ")
	if !ok {
		t.Fatal("clear-confirm title not on screen")
	}
	rig.click(float32(l.bounds.Min.X+20), float32(l.bounds.Min.Y+6))
	if !rig.s.ClearConfirmOpen {
		t.Error("clicking the text of the confirmation card closed it")
	}
	rig.click(10, 10)
	if rig.s.ClearConfirmOpen {
		t.Error("clicking outside the confirmation card must still close it")
	}

	rig.s.AnnotateOpen = true
	rig.s.AnnotateFlowID = rig.s.Store.Snapshot()[0].ID
	rig.frames(2)
	a := mustLabel(t, rig.labels(), "Annotate flow")
	rig.click(float32(a.bounds.Min.X+20), float32(a.bounds.Min.Y+6))
	if !rig.s.AnnotateOpen {
		t.Error("clicking the title of the annotate card closed it")
	}
}

func TestAudit13_ContextMenuPaddingDoesNotDismiss(t *testing.T) {
	rig := newUIRig(t, image.Pt(1200, 800))
	rig.pinFont()
	seedFlows(rig.s)
	rig.frames(2)
	rig.s.CtxOpen = true
	rig.s.CtxFlowID = rig.s.Store.Snapshot()[0].ID
	rig.s.CtxPos.X, rig.s.CtxPos.Y = 300, 200
	rig.frames(2)
	rig.click(304, 202)
	if !rig.s.CtxOpen {
		t.Error("pressing the padding of the row menu closed it")
	}
	rig.click(900, 600)
	if rig.s.CtxOpen {
		t.Error("clicking away from the row menu must close it")
	}
}

func TestAudit13_OverlaysCloseFromOutsideTheSection(t *testing.T) {
	old := widgets.GlobalWindowSize
	widgets.GlobalWindowSize = image.Pt(1600, 900)
	t.Cleanup(func() { widgets.GlobalWindowSize = old })
	rig := newUIRig(t, image.Pt(1200, 800))
	rig.pinFont()
	seedFlows(rig.s)
	rig.frames(2)
	rig.s.CtxOpen = true
	rig.s.CtxFlowID = rig.s.Store.Snapshot()[0].ID
	rig.s.CtxPos.X, rig.s.CtxPos.Y = 300, 200
	rig.frames(2)
	rig.click(-120, 300)
	if rig.s.CtxOpen {
		t.Error("a click in the sidebar (left of the section) left the row menu open")
	}
	rig.s.ClearConfirmOpen = true
	rig.frames(2)
	rig.click(400, -20)
	if rig.s.ClearConfirmOpen {
		t.Error("a click in the title bar (above the section) left the confirmation open")
	}
}

func TestAudit14_GenerateCADoesNotBlockTheFrame(t *testing.T) {
	rig := newUIRig(t, image.Pt(1200, 800))
	rig.sidebarFrames(2)
	if rig.s.Proxy.CA() != nil {
		t.Skip("a CA is already present")
	}
	rig.s.GenCABtn.Click()
	start := time.Now()
	rig.sidebarFrames(1)
	inFrame := time.Since(start)
	if rig.s.Proxy.CA() != nil {
		t.Errorf("the CA was generated inside the click frame (%v on the UI goroutine); it must be generated in the background", inFrame)
	}
	deadline := time.Now().Add(60 * time.Second)
	for rig.s.Proxy.CA() == nil && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
		rig.sidebarFrames(1)
	}
	if rig.s.Proxy.CA() == nil {
		t.Fatal("the CA never appeared after Generate")
	}
	if !strings.HasPrefix(rig.s.CABanner, "CA generated") {
		t.Errorf("banner = %q", rig.s.CABanner)
	}
}

func TestAudit17_InspectorCollapsesWithoutSelection(t *testing.T) {
	rig := newUIRig(t, image.Pt(1200, 800))
	rig.pinFont()
	seedFlows(rig.s)
	rig.s.Selected = 0
	rig.frames(2)
	hdr := mustLabel(t, rig.labels(), "Method")
	bodyTop := hdr.bounds.Min.Y - 4
	rig.click(float32(rig.sz.X-16), float32(bodyTop+14))
	if !rig.s.InspectorCollapsed {
		t.Error("with no flow selected there is no control to collapse the inspector")
	}
}

func TestAudit17_HideStaticSwitchIsReachable(t *testing.T) {
	rig := newUIRig(t, image.Pt(1200, 800))
	rig.pinFont()
	seedFlows(rig.s)
	rig.frames(2)
	l, ok := findLabel(rig.labels(), "Hide static")
	if !ok {
		t.Fatal("the hide-static filter has state and logic but no control on screen")
	}
	before := len(rig.s.filteredFlows())
	rig.click(float32(l.bounds.Min.X+4), float32(l.bounds.Min.Y+5))
	if !rig.s.HideNoiseSw.Value {
		t.Fatal("clicking \"Hide static\" did not switch it on")
	}
	if after := len(rig.s.filteredFlows()); after >= before {
		t.Errorf("hide static left %d of %d rows", after, before)
	}
}

func TestAudit17_AnnotateNoneSwatchHasGlyph(t *testing.T) {
	rig := newUIRig(t, image.Pt(1200, 800))
	rig.pinFont()
	seedFlows(rig.s)
	rig.s.AnnotateOpen = true
	rig.s.AnnotateFlowID = rig.s.Store.Snapshot()[0].ID
	rig.frames(2)
	if _, ok := findLabel(rig.labels(), "∅"); !ok {
		t.Error("the \"no colour\" swatch is an unlabelled square")
	}
}

func TestAudit17_LiveFlowSchedulesARedraw(t *testing.T) {
	rig := newUIRig(t, image.Pt(1200, 800))
	rig.pinFont()
	rig.s.Store.Add(&Flow{Kind: FlowHTTP, Method: "GET", Host: "slow.example.com", Path: "/", Started: time.Now()})
	rig.frames(2)
	at, ok := rig.r.WakeupTime()
	if !ok {
		t.Fatal("an in-flight row shows an elapsed time but nothing schedules the next frame")
	}
	if d := at.Sub(rig.now); d <= 0 || d > 1500*time.Millisecond {
		t.Errorf("next frame scheduled %v ahead, want about a second", d)
	}
}

func TestAuditNew_LongHeaderNamesStayDistinguishable(t *testing.T) {
	rig := newUIRig(t, image.Pt(1200, 800))
	rig.pinFont()
	th := rig.host.Theme
	lay := func(name string) int {
		gtx := rig.gtx()
		gtx.Constraints = layout.Constraints{Max: image.Pt(330, 1<<20)}
		return headerRow(gtx, th, [2]string{name, "v"}).Size.Y
	}
	short := lay("Accept")
	long := lay("Access-Control-Allow-Credentials")
	if long <= short {
		t.Errorf("a long header name is cut to one line (%dpx tall, same as a short one): two names sharing a prefix look identical", long)
	}
}

var (
	testTrustMu    sync.Mutex
	testTrustCalls []string
	testTrustByCN  atomic.Bool
	testTrustForCA atomic.Bool
	testAdmin      atomic.Bool
)

func trustCalls() []string {
	testTrustMu.Lock()
	defer testTrustMu.Unlock()
	return append([]string(nil), testTrustCalls...)
}

func resetTrustFakes() {
	testTrustMu.Lock()
	testTrustCalls = nil
	testTrustMu.Unlock()
	testTrustByCN.Store(false)
	testTrustForCA.Store(false)
	testAdmin.Store(false)
}

func TestMain(m *testing.M) {
	installTrustFn = func(string) error {
		testTrustMu.Lock()
		testTrustCalls = append(testTrustCalls, "install")
		testTrustMu.Unlock()
		return nil
	}
	uninstallTrustFn = func() error {
		testTrustMu.Lock()
		testTrustCalls = append(testTrustCalls, "remove")
		testTrustMu.Unlock()
		return nil
	}
	trustInstalledFn = func() bool { return testTrustByCN.Load() }
	trustInstalledForFn = func(ca *CA) bool { return ca != nil && testTrustForCA.Load() }
	isAdminFn = func() bool { return testAdmin.Load() }
	os.Exit(m.Run())
}

func TestAuditCA_NoCAOnDiskReportsNotGeneratedNotInstalled(t *testing.T) {
	resetTrustFakes()
	t.Cleanup(resetTrustFakes)
	testTrustByCN.Store(true)
	rig := newUIRig(t, image.Pt(1200, 900))
	rig.pinFont()
	rig.s.SecTargetsOpen, rig.s.SecTLSOpen = false, true
	rig.sidebarFrameW(300)
	rig.sidebarFrameW(300)
	if rig.s.Proxy.CA() != nil {
		t.Fatal("precondition: a fresh profile must not have a CA")
	}
	ls := rig.labels()
	if _, ok := findLabel(ls, "not installed"); !ok {
		for _, bad := range []string{"loaded · trusted", "loaded · not trusted"} {
			if _, found := findLabel(ls, bad); found {
				t.Errorf("TLS / CA header reads %q although this profile has no CA", bad)
			}
		}
		t.Error("TLS / CA header does not read \"not installed\"")
	}
	if _, ok := findLabel(ls, "Not generated"); !ok {
		if _, found := findLabel(ls, "Generated & trusted by the system"); found {
			t.Error("Root certificate status reads \"Generated & trusted by the system\" although nothing was generated")
		}
		t.Error("Root certificate status does not read \"Not generated\"")
	}
	if _, err := os.Stat(CACertPath(MITMDir())); err == nil {
		t.Error("rendering the sidebar created a CA on disk")
	}
	if calls := trustCalls(); len(calls) != 0 {
		t.Errorf("rendering the sidebar touched the trust store: %v", calls)
	}
}

func TestAuditCA_StartNeverGeneratesOrInstalls(t *testing.T) {
	resetTrustFakes()
	t.Cleanup(resetTrustFakes)
	testAdmin.Store(true)
	rig := newUIRig(t, image.Pt(1200, 900))
	rig.s.BindAddr.SetText("127.0.0.1:0")
	rig.frames(2)
	rig.s.StartBtn.Click()
	rig.frames(3)
	rig.sidebarFrames(3)
	if !rig.s.Proxy.Running() {
		t.Fatalf("precondition: proxy did not start: %q", rig.s.StatusBanner)
	}
	time.Sleep(100 * time.Millisecond)
	rig.sidebarFrames(2)
	if rig.s.Proxy.CA() != nil {
		t.Error("starting the proxy generated a CA")
	}
	if _, err := os.Stat(CACertPath(MITMDir())); err == nil {
		t.Error("starting the proxy wrote a CA to disk")
	}
	if calls := trustCalls(); len(calls) != 0 {
		t.Errorf("starting the proxy touched the trust store: %v", calls)
	}
}

func waitCAIdle(t *testing.T, rig *uiRig) {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		rig.sidebarFrames(1)
		if !rig.s.caBusy && len(rig.s.caQueue) == 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("CA jobs never finished")
}

func TestAuditCA_StartupFlagsRunInOrder(t *testing.T) {
	resetTrustFakes()
	t.Cleanup(resetTrustFakes)
	testAdmin.Store(true)
	rig := newUIRig(t, image.Pt(1200, 900))
	rig.sidebarFrames(1)
	rig.s.AutoInstallCA = true
	rig.s.AutoRemoveCA = true
	rig.s.consumeStartupFlags()
	waitCAIdle(t, rig)
	if got := strings.Join(trustCalls(), ","); got != "install,remove" {
		t.Errorf("trust operations = %q, want install then remove", got)
	}
}

func TestAuditCA_StartupFlagsNeedAdmin(t *testing.T) {
	resetTrustFakes()
	t.Cleanup(resetTrustFakes)
	rig := newUIRig(t, image.Pt(1200, 900))
	rig.sidebarFrames(1)
	rig.s.AutoInstallCA = true
	rig.s.AutoRemoveCA = true
	rig.s.consumeStartupFlags()
	waitCAIdle(t, rig)
	if calls := trustCalls(); len(calls) != 0 {
		t.Errorf("without administrator rights the trust store was touched: %v", calls)
	}
}

func TestAuditNew_OffSwitchContrastsWithDarkBackground(t *testing.T) {
	th := material.NewTheme()
	var b widget.Bool
	plain := material.Switch(th, &b, "")
	styled := styledSwitch(th, &b, "")
	lum := func(c color.NRGBA) int { return (int(c.R)*299 + int(c.G)*587 + int(c.B)*114) / 1000 }
	bg := lum(theme.BgDark)
	if d := lum(styled.Off) - bg; d < 60 {
		t.Errorf("off-state thumb luminance is only %d above the sidebar background", d)
	}
	if d := lum(styled.Track) - bg; d < 25 {
		t.Errorf("track luminance is only %d above the sidebar background", d)
	}
	if styled.Off == plain.Color.Disabled {
		t.Error("the MITM switches still use the stock off-state colour")
	}
}

func TestAudit13_EscapeClosesOverlays(t *testing.T) {
	rig := newUIRig(t, image.Pt(1200, 800))
	rig.pinFont()
	seedFlows(rig.s)
	rig.s.ClearConfirmOpen = true
	rig.frames(2)
	rig.r.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	rig.frames(2)
	if rig.s.ClearConfirmOpen {
		t.Error("Escape must close the clear-confirm modal")
	}

	rig.s.CtxOpen = true
	rig.s.CtxFlowID = rig.s.Store.Snapshot()[0].ID
	rig.s.CtxPos.X, rig.s.CtxPos.Y = 300, 200
	rig.frames(2)
	rig.r.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	rig.frames(2)
	if rig.s.CtxOpen {
		t.Error("Escape must close the row context menu")
	}
}

func TestSwitchHitAreaMatchesItsBounds(t *testing.T) {
	th := material.NewTheme()
	var b widget.Bool
	var r input.Router
	origin := image.Pt(50, 50)
	frame := func() {
		gtx := layout.Context{
			Ops:         new(op.Ops),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(300, 200)),
			Source:      r.Source(),
			Now:         time.Unix(1700000000, 0),
		}
		st := op.Offset(origin).Push(gtx.Ops)
		styledSwitch(th, &b, "x").Layout(gtx)
		st.Pop()
		r.Frame(gtx.Ops)
	}
	click := func(x, y float32) {
		r.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(x, y)})
		frame()
		r.Queue(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: f32.Pt(x, y)})
		frame()
		frame()
	}
	frame()
	click(50+34, 50+10)
	if !b.Value {
		t.Error("a click on the right end of the track did not toggle the switch")
	}
	b.Value = false
	frame()
	click(50+18, 50-8)
	if b.Value {
		t.Error("a click 8px above the switch toggled it: the hit area is larger than the control")
	}
	click(50+18, 50+28)
	if b.Value {
		t.Error("a click 8px below the switch toggled it: the hit area is larger than the control")
	}
}

func TestLegacyCAFilesAreAdopted(t *testing.T) {
	dir := t.TempDir()
	ca, err := GenerateCA()
	if err != nil {
		t.Fatal(err)
	}
	if err := ca.Save(dir); err != nil {
		t.Fatal(err)
	}
	for _, ext := range []string{".crt", ".key"} {
		if err := os.Rename(dir+"/rete-ca"+ext, dir+"/tracto-ca"+ext); err != nil {
			t.Fatal(err)
		}
	}
	MigrateLegacyCA(dir)
	loaded, err := LoadCA(dir)
	if err != nil {
		t.Fatalf("a CA generated before the rename (tracto-ca.*) must still load: %v", err)
	}
	if loaded.Fingerprint() != ca.Fingerprint() {
		t.Error("the adopted CA is not the legacy one")
	}
}

func TestDecryptRefusalIsExplainedNextToTheToggle(t *testing.T) {
	resetTrustFakes()
	t.Cleanup(resetTrustFakes)
	rig := newUIRig(t, image.Pt(1200, 900))
	rig.pinFont()
	rig.s.SecTargetsOpen, rig.s.SecTLSOpen = false, true
	rig.sidebarFrameW(300)
	rig.sidebarFrameW(300)
	sw, ok := findLabelPrefix(rig.labels(), "Decrypt HTTPS")
	if !ok {
		t.Fatal("toggle label not on screen")
	}
	rig.sidebarClick(300, float32(sw.bounds.Min.X-20), float32(sw.bounds.Min.Y+8))
	rig.sidebarFrameW(300)
	if rig.s.DecryptSwitch.Value {
		t.Fatal("precondition: without a CA the toggle must stay off")
	}
	labels := rig.labels()
	hint, ok := findLabelPrefix(labels, "Generate a CA")
	if !ok {
		t.Fatal("refusing to enable decryption must explain why on screen")
	}
	if d := hint.bounds.Min.Y - sw.bounds.Min.Y; d < 0 || d > 60 {
		t.Errorf("the explanation is %dpx away from the toggle; it must sit right under it", d)
	}
}
