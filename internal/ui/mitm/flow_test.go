package mitm

import (
	"image"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"rete/internal/ui/widgets"

	"github.com/nanorele/gio/app"
	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/widget/material"
)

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

func TestStoreClearAndNotify(t *testing.T) {
	s := NewStore()
	var calls int64
	s.SetNotify(func() { atomic.AddInt64(&calls, 1) })
	s.Add(&Flow{Method: "GET"})
	s.Add(&Flow{Method: "POST"})
	if s.Len() != 2 {
		t.Fatalf("len = %d", s.Len())
	}
	s.Clear()
	if s.Len() != 0 {
		t.Fatalf("len after Clear = %d", s.Len())
	}

	if got := atomic.LoadInt64(&calls); got != 3 {
		t.Errorf("notify count = %d, want 3", got)
	}

	s.SetNotify(nil)
	s.Add(&Flow{})
	if got := atomic.LoadInt64(&calls); got != 3 {
		t.Errorf("notify after clear = %d, want 3", got)
	}
}

func TestStoreAtBounds(t *testing.T) {
	s := NewStore()
	if s.At(-1) != nil || s.At(0) != nil {
		t.Fatal("out-of-range At must return nil")
	}
	s.Add(&Flow{Method: "GET"})
	if s.At(0) == nil {
		t.Fatal("At(0) should return a flow")
	}
	if s.At(1) != nil {
		t.Fatal("At(1) on size-1 store must be nil")
	}
}

func TestFlowLive(t *testing.T) {
	f := &Flow{}
	if !f.Live() {
		t.Fatal("zero Ended must be Live")
	}
	f.Ended = time.Now()
	if f.Live() {
		t.Fatal("set Ended must not be Live")
	}
}

func TestStoreMarkAllEnded(t *testing.T) {
	s := NewStore()
	already := time.Now().Add(-time.Hour)
	f1 := s.Add(&Flow{Method: "GET"})
	f2 := s.Add(&Flow{Method: "POST", Ended: already})
	s.MarkAllEnded()
	if f1.Ended.IsZero() {
		t.Fatal("live flow must be marked ended")
	}
	if !f2.Ended.Equal(already) {
		t.Fatal("MarkAllEnded must not overwrite preset Ended")
	}
}

func TestStoreSnapshotIsValueCopy(t *testing.T) {
	s := NewStore()
	s.Add(&Flow{Method: "GET", URL: "https://example.com"})
	snap := s.Snapshot()
	if len(snap) != 1 {
		t.Fatalf("snap len = %d", len(snap))
	}

	snap[0].URL = "https://hacked.example"
	if s.At(0).URL != "https://example.com" {
		t.Fatalf("scalar field leaked to snapshot: %q", s.At(0).URL)
	}
}

func TestStoreSnapshotSlicesAreDeepCopied(t *testing.T) {
	s := NewStore()
	s.Add(&Flow{
		ReqBody:     []byte("abc"),
		RespBody:    []byte("xyz"),
		ReqHeaders:  [][2]string{{"K", "V"}},
		RespHeaders: [][2]string{{"X", "Y"}},
	})
	snap := s.Snapshot()
	snap[0].ReqBody[0] = 'Z'
	snap[0].RespBody[0] = 'Z'
	snap[0].ReqHeaders[0] = [2]string{"Modified", "Modified"}
	snap[0].RespHeaders[0] = [2]string{"Modified", "Modified"}
	if got := s.At(0).ReqBody[0]; got != 'a' {
		t.Errorf("ReqBody must be deep-copied; live store mutated to %q", got)
	}
	if got := s.At(0).RespBody[0]; got != 'x' {
		t.Errorf("RespBody must be deep-copied; live store mutated to %q", got)
	}
	if s.At(0).ReqHeaders[0][0] != "K" {
		t.Errorf("ReqHeaders must be deep-copied; live store mutated")
	}
	if s.At(0).RespHeaders[0][0] != "X" {
		t.Errorf("RespHeaders must be deep-copied; live store mutated")
	}
}

func TestStoreConcurrentAddUpdate(t *testing.T) {
	s := NewStore()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				f := s.Add(&Flow{Method: "GET"})
				s.Update(f, func() {
					f.Status = "200 OK"
					f.StatusCode = 200
				})
			}
		}()
	}

	wg.Add(1)
	go func() {
		defer wg.Done()
		deadline := time.Now().Add(500 * time.Millisecond)
		for time.Now().Before(deadline) {
			_ = s.Snapshot()
			_ = s.Len()
		}
	}()
	wg.Wait()
	if s.Len() != 800 {
		t.Errorf("len = %d, want 800", s.Len())
	}
}

func TestStoreCapsFlowCount(t *testing.T) {
	s := NewStore()
	total := MaxFlows + 500
	for i := 0; i < total; i++ {
		s.Add(&Flow{Host: "h", ReqBody: make([]byte, 1024)})
	}
	if got := s.Len(); got != MaxFlows {
		t.Fatalf("Len()=%d, want capped at %d", got, MaxFlows)
	}
	meta := s.SnapshotMeta()
	if len(meta) != MaxFlows {
		t.Fatalf("SnapshotMeta len=%d, want %d", len(meta), MaxFlows)
	}
	first := meta[0]
	if first.ID <= 500 {
		t.Errorf("oldest flow not evicted, first ID=%d", first.ID)
	}
}

func TestSnapshotMetaDropsBodies(t *testing.T) {
	s := NewStore()
	s.Add(&Flow{
		Host:        "h",
		ReqBody:     []byte("request-body"),
		RespBody:    []byte("response-body"),
		ReqHeaders:  [][2]string{{"A", "B"}},
		RespHeaders: [][2]string{{"C", "D"}},
		ReqSize:     12,
		RespSize:    13,
	})
	meta := s.SnapshotMeta()
	if len(meta) != 1 {
		t.Fatalf("want 1 flow, got %d", len(meta))
	}
	f := meta[0]
	if f.ReqBody != nil || f.RespBody != nil || f.ReqHeaders != nil || f.RespHeaders != nil {
		t.Error("SnapshotMeta must not carry bodies/headers")
	}
	if f.ReqSize != 12 || f.RespSize != 13 || f.Host != "h" {
		t.Errorf("metadata lost: %+v", f)
	}
}

func TestFindByIDReturnsClone(t *testing.T) {
	s := NewStore()
	added := s.Add(&Flow{Host: "h", ReqBody: []byte("body")})
	got := s.FindByID(added.ID)
	if got == nil {
		t.Fatal("FindByID returned nil for existing flow")
	}
	if got == added {
		t.Error("FindByID must return a clone, not the stored pointer")
	}
	got.ReqBody[0] = 'X'
	again := s.FindByID(added.ID)
	if again.ReqBody[0] == 'X' {
		t.Error("mutation of clone leaked into store")
	}
	if s.FindByID(999999) != nil {
		t.Error("FindByID must return nil for unknown id")
	}
}

func TestReverseHTTP_SuccessRecordsFlow(t *testing.T) {
	var gotMethod, gotProbe, gotHost string
	var gotBody []byte
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotProbe, gotHost = r.Method, r.Header.Get("X-Probe"), r.Host
		gotBody, _ = io.ReadAll(r.Body)
		w.Header().Set("X-Up", "1")
		w.WriteHeader(201)
		_, _ = w.Write([]byte("upstream-said-hi"))
	}))
	defer up.Close()

	p := NewProxy(NewStore())
	tg := reverseTarget(strings.TrimPrefix(up.URL, "http://"))
	p.Targets.Add(tg)

	resp := runReverse(t, p, tg, newReverseRequest(t, "POST", "/api/v1?q=1", "payload"))
	if resp.StatusCode != 201 {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	body, _ := io.ReadAll(resp.Body)
	if string(body) != "upstream-said-hi" {
		t.Fatalf("body = %q", body)
	}
	if resp.Header.Get("X-Up") != "1" {
		t.Error("upstream response header not relayed")
	}
	if gotMethod != "POST" || gotProbe != "yes" || string(gotBody) != "payload" {
		t.Errorf("upstream saw method=%q probe=%q body=%q", gotMethod, gotProbe, gotBody)
	}
	if gotHost != "rev.example.com" {
		t.Errorf("upstream Host should stay the target domain, got %q", gotHost)
	}

	flows := p.Store.Snapshot()
	if len(flows) != 1 {
		t.Fatalf("want 1 flow, got %d", len(flows))
	}
	f := flows[0]
	if f.Src != SrcReverse || f.TargetDomain != "rev.example.com" {
		t.Errorf("flow source metadata wrong: %+v", f)
	}
	if f.StatusCode != 201 || string(f.RespBody) != "upstream-said-hi" {
		t.Errorf("flow response not captured: %d %q", f.StatusCode, f.RespBody)
	}
	if string(f.ReqBody) != "payload" || f.ReqSize != 7 {
		t.Errorf("flow request not captured: %q %d", f.ReqBody, f.ReqSize)
	}
	if f.Ended.IsZero() {
		t.Error("flow must be marked ended")
	}

	views := p.Targets.Snapshot()
	if len(views) != 1 || views[0].Status != StatusProxying || views[0].Requests != 1 {
		t.Errorf("target status not updated: %+v", views)
	}
}

func TestFlowStoreCapsRetainedBytes(t *testing.T) {
	s := NewStore()
	const chunk = 8 << 20
	for i := 0; i < 64; i++ {
		s.Add(&Flow{Host: "h", RespBody: make([]byte, chunk)})
	}
	var total int64
	for _, f := range s.Snapshot() {
		total += int64(len(f.ReqBody) + len(f.RespBody))
	}
	if total > MaxFlowBytes {
		t.Fatalf("retained %d bytes, cap is %d", total, MaxFlowBytes)
	}
	if s.Len() == 0 {
		t.Fatal("byte cap must not empty the store")
	}
}

func TestStoreDropsReferencesBeyondLength(t *testing.T) {
	s := NewStore()
	for i := 0; i < MaxFlows+16; i++ {
		s.Add(&Flow{Host: "h", RespBody: make([]byte, 1024)})
	}
	s.mu.RLock()
	tail := s.flows[len(s.flows):cap(s.flows)]
	s.mu.RUnlock()
	for i, f := range tail {
		if f != nil {
			t.Fatalf("trimmed slot %d still references flow %d", i, f.ID)
		}
	}
}

func TestSnapshotMetaCachedUntilStoreChanges(t *testing.T) {
	s := NewStore()
	s.Add(&Flow{Host: "a", RespBody: []byte("body")})
	first := s.SnapshotMeta()
	if &first[0] != &s.SnapshotMeta()[0] {
		t.Fatal("unchanged store must reuse the meta snapshot")
	}
	if first[0].RespBody != nil || first[0].RespHeaders != nil {
		t.Fatal("meta snapshot must not carry bodies or headers")
	}
	s.Add(&Flow{Host: "b"})
	if len(s.SnapshotMeta()) != 2 {
		t.Fatal("meta snapshot must refresh after Add")
	}
	s.SetAnnotation(1, "red", "note")
	if got := s.SnapshotMeta()[0].Highlight; got != "red" {
		t.Fatalf("meta snapshot stale after SetAnnotation: %q", got)
	}
}

func TestFindByIDSharesFinishedBodies(t *testing.T) {
	s := NewStore()
	live := s.Add(&Flow{Host: "live", RespBody: []byte("partial")})
	got := s.FindByID(live.ID)
	if &got.RespBody[0] == &live.RespBody[0] {
		t.Fatal("a live flow must be copied, the proxy may still write to it")
	}

	s.Update(live, func() { live.Ended = live.Started.Add(1) })
	got = s.FindByID(live.ID)
	if &got.RespBody[0] != &live.RespBody[0] {
		t.Fatal("a finished flow should share its body instead of copying per frame")
	}
}

func TestMITMFindByID(t *testing.T) {
	s := NewStore()
	if got := s.FindByID(1); got != nil {
		t.Errorf("empty store: expected nil")
	}
	added := s.Add(&Flow{Method: "GET", Host: "h"})
	if got := s.FindByID(added.ID); got == nil || got.ID != added.ID {
		t.Errorf("expected to find by ID %d", added.ID)
	}
	if got := s.FindByID(9999); got != nil {
		t.Errorf("expected nil for missing ID")
	}
}

func newUIRig(t *testing.T, sz image.Point) *uiRig {
	t.Helper()
	setupTestConfigDir(t)
	rig := &uiRig{
		s:    &UIState{},
		host: &Host{Theme: material.NewTheme(), Window: new(app.Window)},
		sz:   sz,
		now:  time.Unix(1700000000, 0),
	}
	rig.s.Ensure()
	t.Cleanup(func() {
		if rig.s.Proxy != nil && rig.s.Proxy.Running() {
			rig.s.Proxy.Stop()
		}
	})
	return rig
}

func seedFlows(s *UIState) {
	base := time.Unix(1700000000, 0)
	s.Store.Add(&Flow{
		Kind: FlowHTTP, Src: SrcForward, ClientAddr: "127.0.0.1:5511",
		Scheme: "https", Method: "GET", Host: "api.example.com", Port: "443",
		Path: "/v1/users?page=2&sort=name", URL: "https://api.example.com/v1/users?page=2&sort=name",
		Version: "HTTP/1.1",
		ReqHeaders: [][2]string{
			{"Host", "api.example.com"},
			{"Cookie", "sid=abc; theme=dark"},
			{"Content-Type", "application/x-www-form-urlencoded"},
		},
		ReqBody: []byte("a=1&b=2"), ReqSize: 7,
		Status: "200 OK", StatusCode: 200,
		RespHeaders: [][2]string{{"Content-Type", "application/json"}, {"Set-Cookie", "sid=xyz; Path=/; HttpOnly"}},
		RespBody:    []byte(`{"users":[{"id":1,"name":"a"}]}`), RespSize: 31,
		Started: base, Ended: base.Add(120 * time.Millisecond),
		Highlight: "red", Comment: "interesting",
	})
	s.Store.Add(&Flow{
		Kind: FlowHTTP, Src: SrcReverse, TargetDomain: "shop.example.com",
		Scheme: "http", Method: "POST", Host: "shop.example.com", Port: "80",
		Path: "/checkout", URL: "http://shop.example.com/checkout",
		ReqHeaders: [][2]string{{"Content-Type", "application/json"}},
		ReqBody:    []byte(`{"cart":1}`),
		Status:     "500 Internal Server Error", StatusCode: 500,
		RespHeaders: [][2]string{{"Content-Type", "text/html"}},
		RespBody:    []byte("<html><body>Server <b>error</b></body></html>"),
		Started:     base.Add(time.Second), Ended: base.Add(time.Second + 3*time.Second),
	})
	s.Store.Add(&Flow{
		Kind: FlowHTTP, Method: "GET", Host: "cdn.example.com",
		Path: "/assets/app.css", URL: "https://cdn.example.com/assets/app.css",
		StatusCode: 304, Status: "304 Not Modified",
		Started: base.Add(2 * time.Second), Ended: base.Add(2*time.Second + 5*time.Millisecond),
	})
	s.Store.Add(&Flow{
		Kind: FlowTunnel, Method: "CONNECT", Host: "secure.example.com", Port: "443",
		BytesIn: 4096, BytesOut: 2048, Started: base.Add(3 * time.Second),
	})
	s.Store.Add(&Flow{
		Kind: FlowHTTP, Method: "GET", Host: "ws.example.com", Path: "/socket",
		URL: "https://ws.example.com/socket", WebSocket: true,
		StatusCode: 101, Status: "101 Switching Protocols",
		Started: base.Add(4 * time.Second),
	})
	s.Store.Add(&Flow{
		Kind: FlowHTTP, Method: "GET", Host: "broken.example.com", Path: "/x",
		Error: "dial tcp: connection refused", Started: base.Add(5 * time.Second),
	})

	flows := s.Store.Snapshot()
	wsID := flows[4].ID
	for i := 0; i < 4; i++ {
		s.Proxy.WS.Add(&WSMessage{
			FlowID: wsID, URL: "wss://ws.example.com/socket",
			ToServer: i%2 == 0, Opcode: byte(1 + i%2),
			Payload: []byte(`{"frame":` + string(rune('0'+i)) + `}`),
			Time:    base.Add(time.Duration(i) * time.Second),
		})
	}
}

func TestUILayout_UnselectedAndMissingFlow(t *testing.T) {
	rig := newUIRig(t, image.Pt(1200, 700))
	seedFlows(rig.s)
	rig.s.Selected = 0
	if d := rig.frames(2); d.Size.Y <= 0 {
		t.Fatal("no selection produced no dimensions")
	}
	rig.s.Selected = 999999
	if d := rig.frames(2); d.Size.Y <= 0 {
		t.Fatal("stale selection produced no dimensions")
	}
}

func TestUILayout_ClearFlowThroughConfirm(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 800))
	seedFlows(rig.s)
	rig.frames(2)
	if rig.s.Store.Len() == 0 {
		t.Fatal("precondition: store must have flows")
	}

	rig.s.ClearBtn.Click()
	rig.frames(2)
	if !rig.s.ClearConfirmOpen {
		t.Fatal("Clear must open the confirmation modal")
	}
	rig.s.ClearNoBtn.Click()
	rig.frames(2)
	if rig.s.ClearConfirmOpen {
		t.Error("No must close the modal")
	}
	if rig.s.Store.Len() == 0 {
		t.Error("No must not clear the store")
	}

	rig.s.ClearBtn.Click()
	rig.frames(2)
	rig.s.ClearYesBtn.Click()
	rig.frames(2)
	if rig.s.Store.Len() != 0 {
		t.Errorf("Yes must clear the store, %d flows left", rig.s.Store.Len())
	}
	if rig.s.ClearConfirmOpen {
		t.Error("Yes must close the modal")
	}
}

func TestStore_DeleteAndAnnotate(t *testing.T) {
	s := NewStore()
	a := s.Add(&Flow{Host: "a"})
	b := s.Add(&Flow{Host: "b"})
	c := s.Add(&Flow{Host: "c"})

	s.SetAnnotation(b.ID, "red", "look here")
	got := s.FindByID(b.ID)
	if got == nil || got.Highlight != "red" || got.Comment != "look here" {
		t.Errorf("SetAnnotation failed: %+v", got)
	}
	s.SetAnnotation(99999, "blue", "nope")

	s.Delete(b.ID)
	if s.Len() != 2 {
		t.Fatalf("Delete failed, len=%d", s.Len())
	}
	if s.FindByID(b.ID) != nil {
		t.Error("deleted flow is still findable")
	}
	if s.FindByID(a.ID) == nil || s.FindByID(c.ID) == nil {
		t.Error("Delete removed the wrong flows")
	}
	s.Delete(99999)
	if s.Len() != 2 {
		t.Error("deleting a missing ID must not change the store")
	}
}

func TestStore_SnapshotIsolation(t *testing.T) {
	s := NewStore()
	s.Add(&Flow{Host: "a", ReqBody: []byte("body"), ReqHeaders: [][2]string{{"X", "1"}}})

	snap := s.Snapshot()[0]
	snap.ReqBody[0] = 'B'
	snap.ReqHeaders[0][1] = "mutated"
	snap.Host = "changed"

	again := s.Snapshot()[0]
	if string(again.ReqBody) != "body" || again.ReqHeaders[0][1] != "1" || again.Host != "a" {
		t.Errorf("Snapshot must deep-copy: %+v", again)
	}

	meta := s.SnapshotMeta()[0]
	if meta.ReqBody != nil || meta.RespBody != nil || meta.ReqHeaders != nil {
		t.Error("SnapshotMeta must drop bodies and headers")
	}
	if meta.Host != "a" {
		t.Errorf("SnapshotMeta must keep metadata, got %q", meta.Host)
	}
}

func TestStore_AtAndMarkAllEnded(t *testing.T) {
	s := NewStore()
	s.Add(&Flow{Host: "a"})
	s.Add(&Flow{Host: "b", Ended: time.Unix(1, 0)})

	if got := s.At(0); got == nil || got.Host != "a" {
		t.Errorf("At(0) = %+v", got)
	}
	if s.At(-1) != nil || s.At(99) != nil {
		t.Error("out-of-range At must return nil")
	}
	if !s.At(0).Live() {
		t.Error("a flow without Ended must be Live")
	}

	s.MarkAllEnded()
	for i, f := range s.Snapshot() {
		if f.Ended.IsZero() {
			t.Errorf("flow %d still has a zero Ended", i)
		}
	}
	if got := s.Snapshot()[1].Ended; !got.Equal(time.Unix(1, 0)) {
		t.Errorf("MarkAllEnded must not overwrite an existing Ended, got %v", got)
	}
}

func TestStore_ClearAndNotify(t *testing.T) {
	s := NewStore()
	var n int
	s.SetNotify(func() { n++ })
	s.Add(&Flow{Host: "a"})
	if n == 0 {
		t.Error("Add must notify")
	}
	s.Clear()
	if s.Len() != 0 {
		t.Error("Clear failed")
	}
	s.SetNotify(nil)
	before := n
	s.Add(&Flow{Host: "b"})
	if n != before {
		t.Error("SetNotify(nil) must stop notifications")
	}
}

func TestFlowAsTextAndCurl(t *testing.T) {
	f := &Flow{
		Method: "POST", Path: "/submit", Version: "HTTP/1.1",
		URL:         "https://example.com/submit",
		ReqHeaders:  [][2]string{{"Host", "example.com"}, {"X-A", "1"}},
		ReqBody:     []byte("payload"),
		Status:      "200 OK",
		RespHeaders: [][2]string{{"Content-Type", "text/plain"}},
		RespBody:    []byte("done"),
	}
	req := flowAsText(f, false)
	if !strings.HasPrefix(req, "POST /submit HTTP/1.1\n") || !strings.Contains(req, "X-A: 1") || !strings.HasSuffix(req, "payload") {
		t.Errorf("request text = %q", req)
	}
	resp := flowAsText(f, true)
	if !strings.HasPrefix(resp, "200 OK\n") || !strings.HasSuffix(resp, "done") {
		t.Errorf("response text = %q", resp)
	}

	curl := asCurl(f)
	if !strings.Contains(curl, "curl -X POST 'https://example.com/submit'") {
		t.Errorf("curl = %q", curl)
	}
	if strings.Contains(curl, "-H 'Host:") {
		t.Error("asCurl must skip the Host header")
	}
	if !strings.Contains(curl, "-H 'X-A: 1'") || !strings.Contains(curl, "--data-binary 'payload'") {
		t.Errorf("curl = %q", curl)
	}
	if got := asCurl(&Flow{Method: "GET", URL: "https://x/"}); strings.Contains(got, "--data-binary") {
		t.Errorf("a bodyless flow must not emit --data-binary: %q", got)
	}
}

func TestSortFlows(t *testing.T) {
	base := time.Unix(1700000000, 0)
	mk := func(id uint64, method, host, path, src string, code int, size int64, dur time.Duration) *Flow {
		return &Flow{ID: id, Method: method, Host: host, Path: path, Src: src,
			StatusCode: code, RespSize: size, Started: base, Ended: base.Add(dur)}
	}
	flows := []*Flow{
		mk(3, "POST", "c.test", "/z", SrcReverse, 500, 30, 3*time.Second),
		mk(1, "GET", "a.test", "/x", SrcForward, 200, 10, time.Second),
		mk(2, "DELETE", "b.test", "/y", SrcForward, 404, 20, 2*time.Second),
	}
	cases := []struct {
		col   string
		asc   bool
		first uint64
	}{
		{"#", true, 1},
		{"#", false, 3},
		{"Method", true, 2},
		{"Host / Path", true, 1},
		{"Src", true, 1},
		{"Status", true, 1},
		{"Status", false, 3},
		{"Size", true, 1},
		{"Time", true, 1},
		{"Time", false, 3},
		{"unknown", true, 1},
	}
	for _, c := range cases {
		cp := append([]*Flow(nil), flows...)
		sortFlows(cp, c.col, c.asc)
		if cp[0].ID != c.first {
			t.Errorf("sort by %q asc=%v put flow %d first, want %d", c.col, c.asc, cp[0].ID, c.first)
		}
	}
}

func TestUIEvents_ContextDeleteAndAnnotate(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 800))
	seedFlows(rig.s)
	rig.frames(2)
	first := rig.s.Store.Snapshot()[0]

	rig.s.CtxOpen = true
	rig.s.CtxFlowID = first.ID
	rig.s.CtxAnnotate.Click()
	rig.frames(2)
	if !rig.s.AnnotateOpen || rig.s.AnnotateFlowID != first.ID {
		t.Fatalf("annotate popup did not open for flow %d", first.ID)
	}
	if rig.s.AnnotateComment.Text() != "interesting" {
		t.Errorf("the existing comment must be loaded, got %q", rig.s.AnnotateComment.Text())
	}

	rig.s.AnnotateComment.SetText("edited note")
	rig.s.AnnotateColors[3].Click()
	rig.frames(2)
	if got := rig.s.Store.FindByID(first.ID); got == nil || got.Highlight != annotateColorKeys()[3] {
		t.Errorf("colour swatch did not apply: %+v", got)
	}

	rig.s.AnnotateSave.Click()
	rig.frames(2)
	if rig.s.AnnotateOpen {
		t.Error("Save must close the popup")
	}
	if got := rig.s.Store.FindByID(first.ID); got == nil || got.Comment != "edited note" {
		t.Errorf("comment not saved: %+v", got)
	}

	rig.s.Selected = first.ID
	rig.s.CtxOpen = true
	rig.s.CtxFlowID = first.ID
	rig.s.CtxDelete.Click()
	rig.frames(2)
	if rig.s.Store.FindByID(first.ID) != nil {
		t.Error("Delete did not remove the flow")
	}
	if rig.s.Selected != 0 {
		t.Errorf("deleting the selected flow must clear the selection, got %d", rig.s.Selected)
	}
}

func TestUIEvents_ContextActionsWithMissingFlow(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 800))
	rig.frames(2)
	rig.s.CtxOpen = true
	rig.s.CtxFlowID = 424242
	rig.s.StatusBanner = ""
	rig.s.CtxCopyURL.Click()
	rig.frames(2)
	if rig.s.StatusBanner != "" {
		t.Errorf("a missing flow must not set a banner, got %q", rig.s.StatusBanner)
	}
	if rig.s.CtxOpen {
		t.Error("the menu must still close")
	}
}

func TestUIEvents_SendBusAndCopy(t *testing.T) {
	rig := newUIRig(t, image.Pt(1400, 800))
	seedFlows(rig.s)
	rig.s.Selected = rig.s.Store.Snapshot()[0].ID
	rig.frames(2)

	cases := []struct {
		click func()
		want  string
	}{
		{func() { rig.s.InspCopy.Click() }, "Copied"},
	}
	for _, c := range cases {
		rig.s.StatusBanner = ""
		c.click()
		rig.frames(2)
		if !strings.Contains(rig.s.StatusBanner, c.want) {
			t.Errorf("banner = %q, want a mention of %q", rig.s.StatusBanner, c.want)
		}
	}
}

func addFlow(rig *uiRig, path string, ct string, body []byte, offset time.Duration) uint64 {
	base := time.Unix(1700000000, 0).Add(offset)
	rig.s.Store.Add(&Flow{
		Kind: FlowHTTP, Method: "GET", Host: "api.example.com", Path: path,
		URL: "https://api.example.com" + path, Version: "HTTP/1.1",
		Status: "200 OK", StatusCode: 200,
		RespHeaders: [][2]string{{"Content-Type", ct}},
		RespBody:    body,
		Started:     base, Ended: base.Add(time.Millisecond),
	})
	flows := rig.s.Store.Snapshot()
	return flows[len(flows)-1].ID
}

func TestInspectorSearch_StateIsPerFlow(t *testing.T) {
	rig := newSearchRig(t)
	first := rig.s.Selected
	second := addFlow(rig, "/second.json", "application/json", bigJSONBody(50), time.Second)

	openSearch(t, rig, "MARKER-00")
	rig.s.BodySearch.NextBtn.Click()
	rig.frames(3)
	if cur, n := rig.s.BodySearch.Position(); cur != 2 || n != 100 {
		t.Fatalf("precondition: expected 2/100 on the first flow, got %d/%d", cur, n)
	}

	rig.s.Selected = second
	rig.frames(3)
	if rig.s.BodySearch.Open {
		t.Errorf("a flow that was never searched must not inherit the open panel")
	}
	if got := rig.s.BodyViewer.SelectedText(); got != "" {
		t.Errorf("first flow's match still selected on the second flow: %q", got)
	}
	openSearch(t, rig, "MARKER-0049")
	if cur, n := rig.s.BodySearch.Position(); cur != 1 || n != 1 {
		t.Fatalf("second flow: expected 1/1, got %d/%d", cur, n)
	}

	rig.s.Selected = first
	rig.frames(3)
	if !rig.s.BodySearch.Open || rig.s.BodySearch.Editor.Text() != "MARKER-00" {
		t.Fatalf("returning to the first flow must restore its search, got open=%v query=%q", rig.s.BodySearch.Open, rig.s.BodySearch.Editor.Text())
	}
	if cur, n := rig.s.BodySearch.Position(); cur != 2 || n != 100 {
		t.Errorf("first flow must resume on 2/100, got %d/%d", cur, n)
	}
	if got := rig.s.BodyViewer.SelectedText(); got != "MARKER-00" {
		t.Errorf("restored match must be selected, got %q", got)
	}

	rig.s.Selected = second
	rig.frames(3)
	if cur, n := rig.s.BodySearch.Position(); !rig.s.BodySearch.Open || cur != 1 || n != 1 {
		t.Errorf("second flow must resume on its own 1/1, got open=%v %d/%d", rig.s.BodySearch.Open, cur, n)
	}
}

func bigJSONBody(n int) []byte {
	var sb strings.Builder
	sb.WriteString("{\n  \"items\": [\n")
	for i := 0; i < n; i++ {
		io.WriteString(&sb, "    { \"id\": "+strconv.Itoa(i)+", \"marker\": \"MARKER-"+padZero(strconv.Itoa(i), 4)+"\" },\n")
	}
	sb.WriteString("  ]\n}\n")
	return []byte(sb.String())
}

func openSearch(t *testing.T, rig *uiRig, query string) {
	t.Helper()
	rig.s.HandleSearchShortcut(rig.gtx())
	if !rig.s.BodySearch.Open {
		t.Fatal("Ctrl+F must open the search over the inspector body")
	}
	rig.s.BodySearch.Editor.SetText(query)
	rig.frames(3)
}

func TestInspectorSearch_ReRunsWhenTheFlowChanges(t *testing.T) {
	rig := newSearchRig(t)
	openSearch(t, rig, "MARKER-0100")
	if got := rig.s.BodyViewer.SelectedText(); got != "MARKER-0100" {
		t.Fatalf("precondition: selection = %q", got)
	}

	base := time.Unix(1700000000, 0)
	rig.s.Store.Add(&Flow{
		Kind: FlowHTTP, Method: "GET", Host: "other.example.com", Path: "/small",
		Status: "200 OK", StatusCode: 200,
		RespHeaders: [][2]string{{"Content-Type", "text/plain"}},
		RespBody:    []byte("nothing to find here"),
		Started:     base.Add(time.Second),
	})
	flows := rig.s.Store.Snapshot()
	rig.s.Selected = flows[len(flows)-1].ID
	rig.frames(3)

	if got := rig.s.BodyViewer.Text(); got != "nothing to find here" {
		t.Fatalf("viewer still holds the previous flow: %q", got)
	}
	if got := rig.s.BodyViewer.SelectedText(); got != "" {
		t.Errorf("stale match %q still selected after the flow changed", got)
	}
}

func TestInspectorSearch_ClosesOnABodylessFlow(t *testing.T) {
	rig := newSearchRig(t)
	openSearch(t, rig, "MARKER-0100")

	base := time.Unix(1700000000, 0)
	rig.s.Store.Add(&Flow{
		Kind: FlowHTTP, Method: "GET", Host: "empty.example.com", Path: "/none",
		Status: "204 No Content", StatusCode: 204,
		Started: base.Add(2 * time.Second),
	})
	flows := rig.s.Store.Snapshot()
	rig.s.Selected = flows[len(flows)-1].ID
	rig.frames(3)

	if rig.s.BodySearch.Open {
		t.Error("the panel must close on a flow whose pane shows no body")
	}
}

func manyHeaderFlow(rig *uiRig, host string) uint64 {
	var hdrs [][2]string
	for i := 0; i < 90; i++ {
		hdrs = append(hdrs, [2]string{"X-H-" + strings.Repeat("a", i%4), "v"})
	}
	f := rig.s.Store.Add(&Flow{Kind: FlowHTTP, Method: "GET", Host: host, Path: "/x?a=1", URL: "https://" + host + "/x?a=1",
		ReqHeaders: hdrs, RespHeaders: hdrs, Status: "200 OK", StatusCode: 200,
		Started: time.Unix(1700000000, 0), Ended: time.Unix(1700000001, 0)})
	return f.ID
}

func TestL17_ListScrollResetsWhenAnotherFlowIsSelected(t *testing.T) {
	rig := newUIRig(t, image.Pt(1400, 800))
	rig.pinFont()
	a := manyHeaderFlow(rig, "a.example.com")
	b := manyHeaderFlow(rig, "b.example.com")
	rig.s.Selected = a
	rig.s.RenderMode = 1
	rig.s.SecTab = 0
	rig.frames(2)
	rig.s.ReqHeadersList.Position.First = 40
	rig.s.ReqHeadersList.Position.BeforeEnd = true
	rig.frames(2)
	if rig.s.ReqHeadersList.Position.First != 40 {
		t.Fatalf("precondition: headers list at row %d", rig.s.ReqHeadersList.Position.First)
	}
	rig.s.Selected = b
	rig.frames(2)
	if got := rig.s.ReqHeadersList.Position.First; got != 0 {
		t.Errorf("selecting another flow left its Headers list scrolled to row %d", got)
	}
}

func TestH10_EnterConfirmsClear(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 800))
	rig.pinFont()
	seedFlows(rig.s)
	rig.frames(2)
	rig.s.ClearBtn.Click()
	rig.frames(2)
	if !rig.s.ClearConfirmOpen {
		t.Fatal("precondition: confirm did not open")
	}
	rig.pressEnter(false)
	if rig.s.ClearConfirmOpen || rig.s.Store.Len() != 0 {
		t.Errorf("Enter did not confirm \"Clear N flows?\": open=%v flows=%d", rig.s.ClearConfirmOpen, rig.s.Store.Len())
	}
}

func TestB19_ControlsWithoutEffectAreNotOffered(t *testing.T) {
	rig := newUIRig(t, image.Pt(1400, 800))
	rig.pinFont()
	seedFlows(rig.s)
	rig.s.View = ViewWebSockets
	rig.frames(2)
	if _, ok := findLabel(rig.labels(), "Hide static"); ok {
		t.Error("\"Hide static\" is shown in the WebSockets view where it filters nothing")
	}
	rig.s.View = ViewHistory
	for _, f := range rig.s.Store.Snapshot() {
		if f.Kind == FlowTunnel {
			rig.s.Selected = f.ID
		}
	}
	rig.frames(2)
	ls := rig.labels()
	mustLabel(t, ls, "Hide static")
	for _, tab := range []string{"Request", "Response"} {
		if _, ok := findLabel(ls, tab); ok {
			t.Errorf("the %s tab is offered for a CONNECT tunnel, where it changes nothing", tab)
		}
	}
}

func TestB5B6_ClickableBarsShowTheHandCursor(t *testing.T) {
	rig := newUIRig(t, image.Pt(1400, 800))
	rig.pinFont()
	seedFlows(rig.s)
	rig.s.Selected = rig.s.Store.Snapshot()[0].ID
	rig.frames(2)
	for _, name := range []string{"History", "Response", "Headers"} {
		rig.s.RenderMode = 1
		rig.frames(1)
		l := mustLabel(t, rig.labels(), name)
		rig.move(float32(l.bounds.Min.X+4), float32(l.bounds.Min.Y+5))
		rig.frames(1)
		if got := rig.r.Cursor(); got != pointer.CursorPointer {
			t.Errorf("%q: cursor is %v over a clickable tab, want the hand", name, got)
		}
	}
}

func TestP5M1_MainZoneFieldsShowTheTextCursor(t *testing.T) {
	for _, hosted := range []bool{false, true} {
		rig := newUIRig(t, image.Pt(1400, 800))
		rig.pinFont()
		seedFlows(rig.s)
		rig.s.Selected = rig.s.Store.Snapshot()[0].ID
		frame := func() { rig.frame() }
		if hosted {
			frame = rig.hostedFrame
		}
		for i := 0; i < 3; i++ {
			frame()
		}
		ls := rig.labels()
		bind := mustLabel(t, ls, "Bind:")
		if got := rig.cursorAt(frame, bind.bounds.Min.X+90, bind.bounds.Min.Y+5); got != pointer.CursorText {
			t.Errorf("hosted=%v: cursor is %v over the bind address field, want the text I-beam", hosted, got)
		}
		hint := mustLabel(t, ls, "filter flows…")
		for _, dx := range []int{-12, 8, 120} {
			if got := rig.cursorAt(frame, hint.bounds.Min.X+dx, hint.bounds.Min.Y+5); got != pointer.CursorText {
				t.Errorf("hosted=%v: cursor is %v over the flow filter (dx=%d), want the text I-beam", hosted, got, dx)
			}
		}
		for _, name := range []string{"Start", "Clear", "History", "Hide static", "Request", "Copy"} {
			l := mustLabel(t, ls, name)
			if got := rig.cursorAt(frame, l.bounds.Min.X+3, l.bounds.Min.Y+5); got != pointer.CursorPointer {
				t.Errorf("hosted=%v: cursor is %v over %q, want the hand", hosted, got, name)
			}
		}

		rig.s.CtxFlowID = rig.s.Selected
		rig.s.AnnotateFlowID = rig.s.Selected
		rig.s.AnnotateOpen = true
		for i := 0; i < 3; i++ {
			frame()
		}
		c := mustLabel(t, rig.labels(), "comment…")
		if got := rig.cursorAt(frame, c.bounds.Min.X+8, c.bounds.Min.Y+5); got != pointer.CursorText {
			t.Errorf("hosted=%v: cursor is %v over the annotate comment field, want the text I-beam", hosted, got)
		}
		save := mustLabel(t, rig.labels(), "Save")
		if got := rig.cursorAt(frame, save.bounds.Min.X+3, save.bounds.Min.Y+5); got != pointer.CursorPointer {
			t.Errorf("hosted=%v: cursor is %v over Save, want the hand", hosted, got)
		}
		rig.s.AnnotateOpen = false
	}
}

func TestP5M2_LiveFlowInInspectorIsNotCopiedEveryFrame(t *testing.T) {
	rig := newUIRig(t, image.Pt(1280, 720))
	rig.pinFont()
	const bodySize = 8 << 20
	f := rig.s.Store.Add(&Flow{Kind: FlowHTTP, Method: "POST", Host: "up.example.com", Path: "/upload", URL: "https://up.example.com/upload",
		ReqHeaders: [][2]string{{"Content-Type", "application/octet-stream"}}, ReqBody: make([]byte, bodySize)})
	rig.s.Selected = f.ID
	rig.frames(5)
	var a, b runtime.MemStats
	runtime.ReadMemStats(&a)
	rig.frames(20)
	runtime.ReadMemStats(&b)
	if perFrame := (b.TotalAlloc - a.TotalAlloc) / 20; perFrame > bodySize/8 {
		t.Errorf("a selected in-flight flow with an %d MB request body allocates %d KB per frame: the inspector copies the body on every redraw", bodySize>>20, perFrame>>10)
	}

	rig.s.Store.SetAnnotation(f.ID, "red", "note")
	if got := rig.s.inspectedFlow(); got == nil || got.Comment != "note" || len(got.ReqBody) != bodySize {
		t.Errorf("after annotating, the inspected flow is %+v, want the fresh comment and the same body", got)
	}
	rig.s.Store.Update(f, func() { f.Status = "200 OK"; f.StatusCode = 200; f.RespBody = []byte("done") })
	if got := rig.s.inspectedFlow(); got == nil || got.StatusCode != 200 || string(got.RespBody) != "done" {
		t.Errorf("after the response arrived, the inspected flow still shows the old state: %+v", got)
	}
	rig.s.Store.MarkAllEnded()
	if got := rig.s.inspectedFlow(); got == nil || got.Live() {
		t.Error("after the proxy stopped, the inspected flow still counts as in flight")
	}
	rig.s.Store.Delete(f.ID)
	if got := rig.s.inspectedFlow(); got != nil {
		t.Error("a deleted flow is still inspected")
	}
}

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

func padZero(s string, n int) string {
	if len(s) >= n {
		return s
	}
	return strings.Repeat("0", n-len(s)) + s
}

func TestH15_AnnotateFocusesAndEnterSaves(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 800))
	rig.pinFont()
	seedFlows(rig.s)
	rig.frames(2)
	id := rig.s.Store.Snapshot()[1].ID
	rig.s.CtxOpen = true
	rig.s.CtxFlowID = id
	rig.frames(1)
	rig.s.CtxAnnotate.Click()
	rig.frames(3)
	if !rig.s.AnnotateOpen {
		t.Fatal("precondition: annotate popup did not open")
	}
	if !rig.gtx().Focused(&rig.s.AnnotateComment) {
		t.Error("the comment field is not focused when the popup opens")
		rig.focus(&rig.s.AnnotateComment)
	}
	rig.s.AnnotateComment.SetText("look at this")
	rig.pressEnter(false)
	if rig.s.AnnotateOpen {
		t.Error("Enter in the comment field did not save and close the popup")
	}
	if f := rig.s.Store.FindByID(id); f == nil || f.Comment != "look at this" {
		t.Errorf("comment not saved: %+v", f)
	}
}
