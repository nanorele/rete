package workspace

import (
	"bufio"
	"context"
	"errors"
	"image"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"rete/pkg/errs"
	"rete/pkg/ws"
	"rete/pkg/wsproto"

	"github.com/nanorele/gio/app"
	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/io/pointer"
)

func TestP4F19ProtoFieldsFocusFromTheWholeFrame(t *testing.T) {
	rig := newWSVRig()
	s := rig.tab.EnsureWS()
	s.HeadersCollapsed = true
	s.UseMsgpackProto = true
	rig.frames(3)
	y0, _, ok := longestRun(rig.cursorRuns(600, rig.paneTop(), rig.paneTop()+s.splitPaneRec, pointer.CursorText))
	if !ok {
		t.Fatalf("setup: composer editor not found")
	}
	var hit image.Point
	found := false
	for y := y0 - 40; y < y0-2 && !found; y += 2 {
		for x := 8; x < 120; x += 3 {
			if rig.cursorAt(x, y) == pointer.CursorText {
				hit, found = image.Pt(x, y), true
				break
			}
		}
	}
	if !found {
		t.Fatalf("setup: cmd field not found above the composer")
	}
	box := rig.cursorBox(hit.X, hit.Y, pointer.CursorText)
	if box.Dx() < 48 || box.Dy() < 22 {
		t.Errorf("the cmd field takes the I-beam in a %dx%d box, its frame is 48x22", box.Dx(), box.Dy())
	}
	rig.r.Source().Execute(key.FocusCmd{})
	rig.frame()
	rig.clickXY(box.Min.X, box.Min.Y)
	if !rig.r.Source().Focused(&s.ProtoCmdEditor) {
		t.Errorf("a click in the corner of the cmd frame did not focus the field")
	}
}

func TestP4N3MessageClickSurvivesLogTrim(t *testing.T) {
	rig := newWSVRig()
	s := rig.tab.EnsureWS()
	s.HeadersCollapsed = true
	for i := 0; i < 40; i++ {
		s.appendMessage(WSDisplayMessage{Time: time.Now(), Dir: ws.DirIn, Opcode: ws.OpText, Payload: []byte("msg" + itoa(i))})
	}
	rig.frames(3)
	s.followTail = false
	s.MessagesList.Position.First = 10
	s.MessagesList.Position.Offset = 0
	s.MessagesList.Position.BeforeEnd = true
	rig.frames(3)
	if s.MessagesList.Position.First != 10 {
		t.Fatalf("setup: list at %d", s.MessagesList.Position.First)
	}
	area := image.Rect(100, rig.paneTop()+s.splitPaneRec, 101, rig.size.Y)
	row, ok := rig.hoverBox(s.RowClicks[12], area, 1, 2)
	if !ok {
		t.Fatalf("setup: row 12 not on screen")
	}
	x, y := 100, (row.Min.Y+row.Max.Y)/2
	rig.hoverAt(x, y)
	rig.r.Queue(pointerPress(x, y))
	rig.frame()

	s.sessionMu.Lock()
	rest := make([]WSDisplayMessage, len(s.Messages)-5)
	copy(rest, s.Messages[5:])
	s.Messages = rest
	s.dropped += 5
	s.sessionMu.Unlock()

	rig.r.Queue(pointerRelease(x, y))
	rig.frames(3)
	msgs := wsMessages(s)
	if s.Selected < 0 || s.Selected >= len(msgs) {
		t.Fatalf("no message selected after the click (Selected=%d)", s.Selected)
	}
	if got := string(msgs[s.Selected].Payload); got != "msg12" {
		t.Errorf("the click on the msg12 row selected %q: the log was trimmed between press and release", got)
	}
	if first := s.MessagesList.Position.First; first != 5 {
		t.Errorf("after 5 old messages were trimmed the list starts at view row %d, want 5 (the same message stays on top)", first)
	}
}

func TestP4X2DetailFollowsTheClickedRowInTheSameFrame(t *testing.T) {
	rig := newWSVRig()
	s := rig.tab.EnsureWS()
	s.HeadersCollapsed = true
	for i := 0; i < 5; i++ {
		s.appendMessage(WSDisplayMessage{Time: time.Now(), Dir: ws.DirIn, Opcode: ws.OpText, Payload: []byte("msg" + itoa(i))})
	}
	rig.frames(3)
	click := func(i int) {
		t.Helper()
		area := image.Rect(100, rig.paneTop()+s.splitPaneRec, 101, rig.size.Y)
		row, ok := rig.hoverBox(s.RowClicks[i], area, 1, 2)
		if !ok {
			t.Fatalf("setup: row %d not on screen", i)
		}
		y := (row.Min.Y + row.Max.Y) / 2
		rig.hoverAt(100, y)
		rig.r.Queue(pointerPress(100, y))
		rig.frame()
		rig.r.Queue(pointerRelease(100, y))
		rig.frame()
	}
	listH := s.lastListH
	click(1)
	if s.Selected != 1 {
		t.Fatalf("a click on row 1 selected %d", s.Selected)
	}
	if got := s.DetailEditor.Text(); got != "msg1" {
		t.Errorf("in the frame of the click Detail holds %q, want msg1", got)
	}
	if s.lastListH >= listH {
		t.Errorf("a single click did not open Detail in its own frame (the list is still %dpx tall): it only shows up on the next input", s.lastListH)
	}
	click(3)
	if got := s.DetailEditor.Text(); s.Selected != 3 || got != "msg3" {
		t.Errorf("with Detail open a single click on another row left Detail on %q (selected %d), want msg3", got, s.Selected)
	}
	s.ClearBtn.Click()
	rig.frame()
	if s.Selected != -1 {
		t.Errorf("Clear left message %d selected", s.Selected)
	}
}

func TestP4X3ConnectionRowsAskForAFrameAndShowOnIt(t *testing.T) {
	url := startWSEcho(t, ws.UpgradeOptions{}, echoUntilClosed)
	rig := newWSVRig()
	rig.tab.URLInput.SetText(url)
	s := rig.tab.EnsureWS()
	s.HeadersCollapsed = true
	rig.frames(2)
	if s.notify == nil {
		t.Fatalf("setup: no debouncer")
	}
	var fired, seen atomic.Int32
	s.notify.fire = func() {
		seen.Store(int32(len(wsMessages(s))))
		fired.Add(1)
	}
	asked := func(what string) {
		t.Helper()
		time.Sleep(80 * time.Millisecond)
		if n := len(wsMessages(s)); fired.Load() == 0 || int(seen.Load()) != n {
			t.Errorf("%s: the window was last asked for a frame when the log had %d rows (asked %d times), it has %d now", what, seen.Load(), fired.Load(), n)
		}
		fired.Store(0)
	}
	tailShown := func(what, want string) {
		t.Helper()
		rig.frame()
		msgs := wsMessages(s)
		last := msgs[len(msgs)-1]
		if !strings.Contains(last.Note, want) {
			t.Fatalf("%s: last log row is %q, want %q", what, last.Note, want)
		}
		if p := s.MessagesList.Position; p.First+p.Count != len(s.viewIdx) {
			t.Errorf("%s: one frame later the %q row is not on screen (rows %d..%d of %d shown)", what, want, p.First, p.First+p.Count, len(s.viewIdx))
		}
	}

	go s.appendNote(1, "note from the connection goroutine")
	asked("a note appended by the connection goroutine")

	rig.tab.WSConnect(context.Background(), nil, nil, nil)
	waitWS(t, s, func() bool { return s.State() == WSStateOpen })
	asked("connect")
	tailShown("connect", "Connected")
	if text, _ := s.statusSnapshot(); text != "Connected" {
		t.Fatalf("setup: status %q", text)
	}

	for i := 0; i < 30; i++ {
		s.appendMessage(WSDisplayMessage{Time: time.Now(), Dir: ws.DirIn, Opcode: ws.OpText, Payload: []byte("m")})
	}
	rig.frames(3)
	s.MessagesList.Position.First = 0
	s.MessagesList.Position.Offset = 0
	s.MessagesList.Position.BeforeEnd = true
	s.followTail = false
	rig.frames(2)
	if s.followTail {
		t.Fatalf("setup: the list is still following the tail")
	}

	rig.tab.WSDisconnect()
	waitWS(t, s, func() bool { return s.State() == WSStateClosed })
	asked("disconnect")
	rig.frames(2)

	rig.tab.WSConnect(context.Background(), nil, nil, nil)
	waitWS(t, s, func() bool { return s.State() == WSStateOpen })
	asked("reconnect")
	tailShown("reconnect", "Connected")
	rig.tab.WSDisconnect()
	waitWS(t, s, func() bool { return s.State() == WSStateClosed })
}

func TestP4X4LogRowsSpanThePane(t *testing.T) {
	rig := newWSVRig()
	s := rig.tab.EnsureWS()
	s.HeadersCollapsed = true
	for i := 0; i < 3; i++ {
		s.appendMessage(WSDisplayMessage{Time: time.Now(), Dir: ws.DirIn, Opcode: ws.OpText, Payload: []byte("m")})
	}
	rig.frames(3)
	area := image.Rect(100, rig.paneTop()+s.splitPaneRec, 101, rig.size.Y)
	row, ok := rig.hoverBox(s.RowClicks[0], area, 1, 2)
	if !ok {
		t.Fatalf("setup: first row not found")
	}
	y := (row.Min.Y + row.Max.Y) / 2
	paneRight := rig.size.X - 4
	rig.hoverAt(paneRight-3, y)
	if !s.RowClicks[0].Hovered() {
		t.Errorf("3px from the pane's right edge the log row does not react: its fill stops before the edge (scrollbar gutter)")
	}
	rig.hoverAt(4+2, y)
	if !s.RowClicks[0].Hovered() {
		t.Errorf("the log row does not reach the pane's left edge")
	}
}

func TestReview5WSCopyAfterTrimTakesTheSelectedMessage(t *testing.T) {
	rig := newWSVRig()
	s := rig.tab.EnsureWS()
	s.HeadersCollapsed = true
	for i := 0; i < 40; i++ {
		s.appendMessage(WSDisplayMessage{Time: time.Now(), Dir: ws.DirIn, Opcode: ws.OpText, Payload: []byte("msg" + itoa(i))})
	}
	rig.frames(3)
	s.Selected = 20
	rig.frames(2)
	if got := s.DetailEditor.Text(); got != "msg20" {
		t.Fatalf("setup: detail shows %q", got)
	}

	s.sessionMu.Lock()
	rest := make([]WSDisplayMessage, len(s.Messages)-5)
	copy(rest, s.Messages[5:])
	s.Messages = rest
	s.dropped += 5
	s.sessionMu.Unlock()

	s.DetailCopyBtn.Click()
	rig.frame()
	_, content, ok := rig.r.WriteClipboard()
	if !ok {
		t.Fatalf("Copy wrote nothing to the clipboard")
	}
	if got := string(content); got != "msg20" {
		t.Errorf("the detail shows msg20, Copy put %q on the clipboard: the log was trimmed since the last frame and the click is handled before the selection is re-based", got)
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

func TestWSSend_NotConnectedRecordsError(t *testing.T) {
	tab := NewRequestTab("ws")
	tab.Method = MethodWS

	tab.WSSendText("hi")
	tab.WSSendBinary([]byte{1, 2})
	tab.WSSendPing()
	tab.WSSendProto(`{"a":1}`)

	s := tab.EnsureWS()
	s.sessionMu.Lock()
	msgs := append([]WSDisplayMessage(nil), s.Messages...)
	s.sessionMu.Unlock()
	if len(msgs) != 4 {
		t.Fatalf("want 4 error entries, got %d", len(msgs))
	}
	for i, m := range msgs {
		if m.Error != "Not connected" {
			t.Errorf("entry %d error = %q, want %q", i, m.Error, "Not connected")
		}
	}
}

func TestProtoHeaderFields(t *testing.T) {
	tab := NewRequestTab("ws")
	tab.Method = MethodWS
	s := tab.EnsureWS()

	s.ProtoCmdEditor.SetText("7")
	s.ProtoSeqEditor.SetText("-9")
	s.ProtoOpcodeEditor.SetText("300")
	cmd, seq, op, err := s.protoHeaderFields()
	if err != nil {
		t.Fatalf("valid fields returned an error: %v", err)
	}
	if cmd != 7 || seq != -9 || op != 300 {
		t.Fatalf("parsed (%d,%d,%d), want (7,-9,300)", cmd, seq, op)
	}

	cases := []struct {
		name   string
		cmd    string
		seq    string
		opcode string
		prefix string
	}{
		{"bad cmd", "nope", "0", "0", "cmd: "},
		{"cmd out of range", "256", "0", "0", "cmd: "},
		{"bad seq", "1", "zz", "0", "seq: "},
		{"seq out of range", "1", "32768", "0", "seq: "},
		{"bad opcode", "1", "0", "!!", "opcode: "},
		{"opcode out of range", "1", "0", "-32769", "opcode: "},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s.ProtoCmdEditor.SetText(c.cmd)
			s.ProtoSeqEditor.SetText(c.seq)
			s.ProtoOpcodeEditor.SetText(c.opcode)
			_, _, _, err := s.protoHeaderFields()
			if err == nil {
				t.Fatalf("want an error for %s", c.name)
			}
			if !strings.HasPrefix(err.Error(), c.prefix) {
				t.Fatalf("error %q should start with %q", err, c.prefix)
			}
		})
	}
}

func TestWSConnectCancelClosesSilentConnection(t *testing.T) {
	url := startWSEcho(t, ws.UpgradeOptions{}, func(conn *ws.Conn) {
		select {}
	})

	tab := NewRequestTab("t")
	tab.URLInput.SetText(url)
	s := tab.EnsureWS()

	ctx, cancel := context.WithCancel(context.Background())
	tab.WSConnect(ctx, nil, nil, nil)
	waitWS(t, s, func() bool { return s.State() == WSStateOpen })

	cancel()
	waitWS(t, s, func() bool { return s.State() == WSStateClosed })
}

func TestWSHeadersSliderOpensCollapsedHeaders(t *testing.T) {
	rig := newWSVRig()
	s := rig.tab.EnsureWS()
	s.HeadersCollapsed = true
	s.ComposerRatio = 0.5
	for i := 0; i < 3; i++ {
		rig.frame()
	}
	paneBefore := rig.wsPaneH()

	sliderY := rig.paneTop() + s.wsRowH + 1 + s.wsRowH + 2
	rig.drag(400, sliderY, sliderY+90)
	if s.HeadersCollapsed {
		t.Fatalf("dragging the slider down while WS headers are hidden must open the section")
	}
	if got := s.HeadersAbsHeight; !near(got, 90, 4) {
		t.Errorf("opened WS headers should follow the drag distance: got %d, want ~90", got)
	}
	if got := rig.wsPaneH(); !near(got, paneBefore+91, 5) {
		t.Errorf("opening WS headers must push Compose down: pane %d, want ~%d", got, paneBefore+91)
	}
}

func newWSVRig() *vstackRig {
	rig := newVStackRig()
	rig.tab.Method = MethodWS
	rig.tab.URLInput.SetText("wss://example.com/socket")
	s := rig.tab.EnsureWS()
	s.OptionsExpanded = false
	return rig
}

func TestWSHeadersComposeSlider(t *testing.T) {
	rig := newWSVRig()
	s := rig.tab.EnsureWS()
	s.ComposerRatio = 0.5
	for i := 0; i < 3; i++ {
		rig.frame()
	}
	if got := s.headersRenderH; !near(got, 120, 4) {
		t.Fatalf("setup: WS headers should render at ~120, got %d", got)
	}

	rig.drag(400, rig.wsHeadersSliderY(), rig.wsHeadersSliderY()+50)
	if got := s.HeadersAbsHeight; !near(got, 170, 4) {
		t.Errorf("slider down should grow WS headers to ~170, got %d", got)
	}

	rig.drag(400, rig.wsHeadersSliderY(), rig.wsHeadersSliderY()+500)
	extent := int(rig.wsExtent())
	if got := extent - rig.wsPaneH(); !near(got, 120, 6) {
		t.Errorf("over-dragging the slider must stop when WS Body hits its minimum, got body %dpx", got)
	}

	before := s.HeadersAbsHeight
	rig.drag(400, rig.wsHeadersSliderY(), rig.wsHeadersSliderY()-40)
	if got := s.HeadersAbsHeight; !near(got, before-40, 4) {
		t.Errorf("slider up must respond immediately after an over-drag: got %d, want ~%d", got, before-40)
	}
}

func TestWSHandshakeHeaders(t *testing.T) {
	rt := &RequestTab{}

	origin := &HeaderItem{}
	origin.Key.SetText("Origin")
	origin.Value.SetText("https://app.example.com")

	templated := &HeaderItem{}
	templated.Key.SetText("X-Token")
	templated.Value.SetText("{{tok}}")

	gen := &HeaderItem{IsGenerated: true}
	gen.Key.SetText("Content-Length")
	gen.Value.SetText("0")

	empty := &HeaderItem{}
	empty.Key.SetText("   ")
	empty.Value.SetText("ignored")

	rt.Headers = []*HeaderItem{origin, templated, gen, empty}

	h := rt.wsHandshakeHeaders(map[string]string{"tok": "abc"}, http.Header{"User-Agent": {"rete/1"}})

	if got := h.Get("Origin"); got != "https://app.example.com" {
		t.Fatalf("Origin = %q, want https://app.example.com", got)
	}
	if got := h.Get("X-Token"); got != "abc" {
		t.Fatalf("X-Token = %q, want abc (templated)", got)
	}
	if got := h.Get("User-Agent"); got != "rete/1" {
		t.Fatalf("User-Agent = %q, want rete/1 (merged extra)", got)
	}
	if _, ok := h["Content-Length"]; ok {
		t.Fatal("generated header should be skipped")
	}
	if len(h) != 3 {
		t.Fatalf("header count = %d, want 3 (empty-key row dropped)", len(h))
	}
}

func TestWSHandshakeHeadersEmpty(t *testing.T) {
	rt := &RequestTab{}
	if h := rt.wsHandshakeHeaders(nil, nil); h != nil {
		t.Fatalf("expected nil for no headers, got %v", h)
	}
}

func TestDefaultOrigin(t *testing.T) {
	cases := map[string]string{
		"wss://ws.example.com/websocket": "https://ws.example.com",
		"ws://localhost:8080/ws":         "http://localhost:8080",
		"wss://ws.example.com:443/ws":    "https://ws.example.com",
		"ws://example.com:80/ws":         "http://example.com",
		"wss://example.com:8443/ws":      "https://example.com:8443",
		"https://example.com/x":          "https://example.com",
		"not a url with spaces":          "",
		"":                               "",
		"/relative/path":                 "",
	}
	for in, want := range cases {
		if got := defaultOrigin(in); got != want {
			t.Errorf("defaultOrigin(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParseProtoInt(t *testing.T) {
	cases := []struct {
		in      string
		lo, hi  int
		want    int
		wantErr bool
	}{
		{"", 0, 255, 0, false},
		{"  42 ", 0, 255, 42, false},
		{"-5", -32768, 32767, -5, false},
		{"256", 0, 255, 0, true},
		{"x", 0, 255, 0, true},
	}
	for _, c := range cases {
		got, err := parseProtoInt(c.in, c.lo, c.hi)
		if c.wantErr {
			if err == nil {
				t.Fatalf("parseProtoInt(%q) expected error", c.in)
			}
			continue
		}
		if err != nil || got != c.want {
			t.Fatalf("parseProtoInt(%q) = %d, %v; want %d", c.in, got, err, c.want)
		}
	}
}

func TestDecodeProtoViewRoundTrip(t *testing.T) {
	raw, _, err := wsproto.Encode(wsproto.Frame{
		Cmd:     5,
		Seq:     17,
		Opcode:  3,
		Payload: map[string]any{"hello": "world", "n": int64(9)},
	})
	if err != nil {
		t.Fatal(err)
	}
	view := decodeProtoView(raw)
	if view.DecodeErr != "" {
		t.Fatalf("unexpected decode error: %s", view.DecodeErr)
	}
	if view.Cmd != 5 || view.Seq != 17 || view.Opcode != 3 {
		t.Fatalf("header mismatch: %+v", view)
	}
	if !strings.Contains(view.JSON, "\"hello\": \"world\"") {
		t.Fatalf("json missing field: %s", view.JSON)
	}
	if !strings.Contains(previewProto(view), "cmd=5 seq=17 op=3") {
		t.Fatalf("preview mismatch: %s", previewProto(view))
	}
	detail := protoDetailText(view)
	if !strings.Contains(detail, "cmd=5") || !strings.Contains(detail, "\"hello\": \"world\"") {
		t.Fatalf("detail mismatch: %s", detail)
	}
}

func TestDecodeProtoViewBadFrame(t *testing.T) {
	view := decodeProtoView([]byte{1, 2, 3})
	if view.DecodeErr == "" {
		t.Fatal("expected decode error for short frame")
	}
	if !strings.Contains(previewProto(view), "⚠") {
		t.Fatalf("preview should flag error: %s", previewProto(view))
	}
}

func TestWSMessageAppendersAndClear(t *testing.T) {
	s := newWSSession()
	s.sessionCount = 3
	s.appendMessage(WSDisplayMessage{Payload: []byte("a"), Session: 3})
	s.appendError("bad things")
	s.appendNote(3, "note")
	if len(s.Messages) != 3 {
		t.Fatalf("Messages = %d, want 3", len(s.Messages))
	}
	if s.Messages[1].Error != "bad things" || s.Messages[1].Session != 3 {
		t.Errorf("error entry = %+v", s.Messages[1])
	}
	if s.Messages[2].Note != "note" {
		t.Errorf("note entry = %+v", s.Messages[2])
	}
	s.ClearMessages()
	if len(s.Messages) != 0 {
		t.Errorf("ClearMessages left %d entries", len(s.Messages))
	}
}

func TestWSMenuOpenAndClose(t *testing.T) {
	tab := NewRequestTab("t")
	if tab.WSMenuOpen() {
		t.Error("a tab with no WS session must report no open menu")
	}
	tab.CloseWSMenus()

	s := tab.EnsureWS()
	s.OpcodeMenuOpen = true
	if !tab.WSMenuOpen() {
		t.Error("WSMenuOpen must see the opcode menu")
	}
	s.OpcodeMenuOpen = false
	s.FilterMenuOpen = true
	if !tab.WSMenuOpen() {
		t.Error("WSMenuOpen must see the filter menu")
	}
	tab.CloseWSMenus()
	if tab.WSMenuOpen() {
		t.Error("CloseWSMenus must close both menus")
	}
}

func TestFormatDialError(t *testing.T) {
	base := errors.New("dial tcp: refused")
	if got := formatDialError(base, nil); got != "Dial failed: dial tcp: refused" {
		t.Errorf("nil result = %q", got)
	}
	if got := formatDialError(base, &ws.DialResult{}); !strings.HasPrefix(got, "Dial failed: ") {
		t.Errorf("result without a response = %q", got)
	}

	mk := func(status string, code int, ct string, body string) string {
		res := &ws.DialResult{
			Response:     &http.Response{Status: status, StatusCode: code, Header: http.Header{}},
			ResponseBody: []byte(body),
		}
		if ct != "" {
			res.Response.Header.Set("Content-Type", ct)
		}
		return formatDialError(base, res)
	}

	if got := mk("200 OK", 200, "text/html; charset=utf-8", ""); !strings.Contains(got, "returned HTML") {
		t.Errorf("html hint missing: %q", got)
	}
	if got := mk("200 OK", 200, "application/json", ""); !strings.Contains(got, "returned JSON") {
		t.Errorf("json hint missing: %q", got)
	}
	if got := mk("403 Forbidden", 403, "text/plain", ""); !strings.Contains(got, "refused the upgrade") {
		t.Errorf("4xx hint missing: %q", got)
	}
	if got := mk("200 OK", 200, "text/plain", ""); strings.Contains(got, " — ") {
		t.Errorf("a plain 200 must get no hint: %q", got)
	}
	if got := mk("500 Err", 500, "", "  boom  "); !strings.HasSuffix(got, "\nboom") {
		t.Errorf("body must be trimmed and appended: %q", got)
	}
	long := mk("500 Err", 500, "", strings.Repeat("x", 400))
	body := long[strings.Index(long, "\n")+1:]
	if len([]rune(body)) != 241 || !strings.HasSuffix(body, "…") {
		t.Errorf("long body must be truncated to 240 chars plus an ellipsis, got %d runes", len([]rune(body)))
	}
}

func TestSuffixFromExt(t *testing.T) {
	cases := []struct {
		name string
		res  ws.DialResult
		want []string
		none bool
	}{
		{name: "empty", res: ws.DialResult{}, none: true},
		{name: "subprotocol", res: ws.DialResult{Subprotocol: "chat"}, want: []string{"subprotocol=chat"}},
		{
			name: "deflate",
			res:  ws.DialResult{Extensions: ws.ExtParams{Negotiated: true}},
			want: []string{"permessage-deflate"},
		},
		{
			name: "deflate with takeovers",
			res: ws.DialResult{Extensions: ws.ExtParams{
				Negotiated:              true,
				ServerNoContextTakeover: true,
				ClientNoContextTakeover: true,
			}},
			want: []string{"server_no_context_takeover", "client_no_context_takeover"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := suffixFromExt(&c.res)
			if c.none {
				if got != "" {
					t.Errorf("suffixFromExt = %q, want empty", got)
				}
				return
			}
			for _, w := range c.want {
				if !strings.Contains(got, w) {
					t.Errorf("suffixFromExt = %q, want it to mention %q", got, w)
				}
			}
		})
	}
}

func TestIsNormalCloseErr(t *testing.T) {
	ctx := context.Background()
	normal := []error{
		nil,
		context.Canceled,
		ws.ErrConnClosed,
		io.EOF,
		io.ErrUnexpectedEOF,
		net.ErrClosed,
		errs.Wrap("wrapped", io.EOF),
		errors.New("read tcp: use of closed network connection"),
		errors.New("read tcp: connection reset by peer"),
		errors.New("write tcp: broken pipe"),
	}
	for _, err := range normal {
		if !isNormalCloseErr(ctx, err) {
			t.Errorf("isNormalCloseErr(%v) = false, want true", err)
		}
	}
	if isNormalCloseErr(ctx, errors.New("protocol error: bad opcode")) {
		t.Error("a protocol error must not count as a normal close")
	}

	done, cancel := context.WithCancel(context.Background())
	cancel()
	if !isNormalCloseErr(done, errors.New("protocol error: bad opcode")) {
		t.Error("any error must count as normal once the context is done")
	}
}

func TestIsAbnormalCloseCode(t *testing.T) {
	for _, c := range []ws.CloseCode{ws.CloseNormal, ws.CloseGoingAway, ws.CloseNoStatusRcvd} {
		if isAbnormalCloseCode(c) {
			t.Errorf("close code %d must be treated as normal", c)
		}
	}
	for _, c := range []ws.CloseCode{ws.CloseProtocolError, ws.CloseInternalErr, ws.CloseCode(4999)} {
		if !isAbnormalCloseCode(c) {
			t.Errorf("close code %d must be treated as abnormal", c)
		}
	}
}

func TestFormatPeerClose(t *testing.T) {
	if got := formatPeerClose(ws.CloseNormal, ""); got != "Closed by peer (code=1000)" {
		t.Errorf("formatPeerClose = %q", got)
	}
	if got := formatPeerClose(ws.CloseGoingAway, "bye"); got != "Closed by peer (code=1001, reason=bye)" {
		t.Errorf("formatPeerClose = %q", got)
	}
}

func TestWSSendWithoutConnectionReportsError(t *testing.T) {
	sends := []struct {
		name string
		fn   func(*RequestTab)
	}{
		{"text", func(tab *RequestTab) { tab.WSSendText("hi") }},
		{"binary", func(tab *RequestTab) { tab.WSSendBinary([]byte{1}) }},
		{"ping", func(tab *RequestTab) { tab.WSSendPing() }},
		{"proto", func(tab *RequestTab) { tab.WSSendProto(`{"a":1}`) }},
	}
	for _, c := range sends {
		t.Run(c.name, func(t *testing.T) {
			tab := NewRequestTab("t")
			c.fn(tab)
			s := tab.EnsureWS()
			if len(s.Messages) != 1 || s.Messages[0].Error != "Not connected" {
				t.Errorf("messages = %+v, want a single 'Not connected' error", s.Messages)
			}
		})
	}
}

func TestWSSendProtoRejectsBadHeaderFieldsAndJSON(t *testing.T) {
	cases := []struct {
		name   string
		setup  func(*WSSession)
		json   string
		prefix string
	}{
		{"bad cmd", func(s *WSSession) { s.ProtoCmdEditor.SetText("300") }, "{}", "cmd: "},
		{"bad seq", func(s *WSSession) { s.ProtoSeqEditor.SetText("99999") }, "{}", "seq: "},
		{"bad opcode", func(s *WSSession) { s.ProtoOpcodeEditor.SetText("abc") }, "{}", "opcode: "},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := newWSSession()
			c.setup(s)
			_, _, _, err := s.protoHeaderFields()
			if err == nil {
				t.Fatal("protoHeaderFields must reject the value")
			}
			if !strings.HasPrefix(err.Error(), c.prefix) {
				t.Errorf("error = %q, want prefix %q", err, c.prefix)
			}
		})
	}

	s := newWSSession()
	cmd, seq, op, err := s.protoHeaderFields()
	if err != nil {
		t.Fatalf("default proto fields: %v", err)
	}
	if cmd != 0 || seq != 0 || op != 0 {
		t.Errorf("default proto fields = %d/%d/%d, want zeros", cmd, seq, op)
	}
}

func TestWSConnectRejectsBadURLs(t *testing.T) {
	cases := []struct {
		name string
		url  string
		env  map[string]string
		want string
	}{
		{"empty", "   ", nil, "URL is empty"},
		{"unresolved", "ws://{{host}}/s", nil, "unresolved variables"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tab := NewRequestTab("t")
			tab.URLInput.SetText(c.url)
			tab.WSConnect(context.Background(), nil, c.env, nil)
			s := tab.EnsureWS()
			if len(s.Messages) != 1 || !strings.Contains(s.Messages[0].Error, c.want) {
				t.Fatalf("messages = %+v, want an error mentioning %q", s.Messages, c.want)
			}
			if s.State() != WSStateIdle {
				t.Errorf("state = %v, want Idle after a rejected URL", s.State())
			}
		})
	}
}

func TestWSConnectIgnoredWhenAlreadyOpen(t *testing.T) {
	for _, st := range []WSState{WSStateConnecting, WSStateOpen} {
		tab := NewRequestTab("t")
		tab.URLInput.SetText("ws://127.0.0.1:1/s")
		s := tab.EnsureWS()
		s.setState(st)
		tab.WSConnect(context.Background(), nil, nil, nil)
		if len(s.Messages) != 0 {
			t.Errorf("state %v: WSConnect must be a no-op, got %+v", st, s.Messages)
		}
	}
}

func TestWSDisconnectNoopWhenNotConnected(t *testing.T) {
	tab := NewRequestTab("t")
	tab.WSDisconnect()

	s := tab.EnsureWS()
	for _, st := range []WSState{WSStateIdle, WSStateClosed, WSStateClosing} {
		s.setState(st)
		s.setStatus("keep", false)
		tab.WSDisconnect()
		if s.State() != st {
			t.Errorf("state %v changed to %v", st, s.State())
		}
		if s.StatusText() != "keep" {
			t.Errorf("status = %q, want untouched", s.StatusText())
		}
	}
}

func TestWSConnectHandshakeFailureReportsBanner(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(404)
		_, _ = w.Write([]byte("<html>nope</html>"))
	}))
	defer srv.Close()

	tab := NewRequestTab("t")
	tab.URLInput.SetText("ws://" + strings.TrimPrefix(srv.URL, "http://") + "/s")
	s := tab.EnsureWS()
	tab.WSConnect(context.Background(), nil, nil, nil)

	waitWS(t, s, func() bool { return s.State() == WSStateClosed })
	if !s.StatusIsError() {
		t.Errorf("status = %q, want an error flag", s.StatusText())
	}
	msgs := wsMessages(s)
	if len(msgs) == 0 || !strings.Contains(msgs[0].Error, "Handshake rejected") {
		t.Errorf("messages = %+v, want a handshake rejection", msgs)
	}
}

func wsMessages(s *WSSession) []WSDisplayMessage {
	s.sessionMu.Lock()
	defer s.sessionMu.Unlock()
	out := make([]WSDisplayMessage, len(s.Messages))
	copy(out, s.Messages)
	return out
}

func waitWS(t *testing.T, s *WSSession, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		s.sessionMu.Lock()
		ok := cond()
		s.sessionMu.Unlock()
		if ok {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("condition not met within the deadline (state=%v status=%q msgs=%d)",
		s.State(), s.StatusText(), len(wsMessages(s)))
}

func startWSEcho(t *testing.T, opts ws.UpgradeOptions, handle func(*ws.Conn)) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer func() { _ = c.Close() }()
				br := bufio.NewReader(c)
				req, err := http.ReadRequest(br)
				if err != nil {
					return
				}
				res, err := ws.Upgrade(c, br, req, opts)
				if err != nil {
					return
				}
				defer func() { _ = res.Conn.Close() }()
				handle(res.Conn)
			}(c)
		}
	}()
	t.Cleanup(func() {
		_ = l.Close()
		wg.Wait()
	})
	return "ws://" + l.Addr().String() + "/socket"
}

func echoUntilClosed(conn *ws.Conn) {
	for {
		op, payload, err := conn.ReadMessage()
		if err != nil {
			return
		}
		switch op {
		case ws.OpText, ws.OpBinary:
			if err := conn.WriteMessage(op, payload); err != nil {
				return
			}
		case ws.OpClose:
			_ = conn.WriteClose(ws.CloseNormal, "")
			return
		}
	}
}

func TestWSConnectSendReceiveDisconnect(t *testing.T) {
	url := startWSEcho(t, ws.UpgradeOptions{Subprotocols: []string{"chat"}}, echoUntilClosed)

	tab := NewRequestTab("t")
	tab.URLInput.SetText(url)
	s := tab.EnsureWS()
	s.AddSubprotocol("chat")

	tab.WSConnect(context.Background(), nil, nil, nil)
	waitWS(t, s, func() bool { return s.State() == WSStateOpen })
	if s.Subprotocol() != "chat" {
		t.Errorf("Subprotocol = %q, want chat", s.Subprotocol())
	}
	if s.StatusText() != "Connected" || s.StatusIsError() {
		t.Errorf("status = %q/%v", s.StatusText(), s.StatusIsError())
	}

	tab.WSSendText("hello")
	waitWS(t, s, func() bool {
		for _, m := range s.Messages {
			if m.Dir == ws.DirIn && string(m.Payload) == "hello" {
				return true
			}
		}
		return false
	})

	tab.WSSendBinary([]byte{1, 2, 3})
	waitWS(t, s, func() bool {
		for _, m := range s.Messages {
			if m.Dir == ws.DirIn && m.Opcode == ws.OpBinary && len(m.Payload) == 3 {
				return true
			}
		}
		return false
	})

	tab.WSDisconnect()
	waitWS(t, s, func() bool { return s.State() == WSStateClosed })
	if s.StatusIsError() {
		t.Errorf("a clean disconnect must not flag an error: %q", s.StatusText())
	}
}

func TestWSAutoPongOnPing(t *testing.T) {
	url := startWSEcho(t, ws.UpgradeOptions{}, func(conn *ws.Conn) {
		_ = conn.WriteMessage(ws.OpPing, []byte("hi"))
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	})

	tab := NewRequestTab("t")
	tab.URLInput.SetText(url)
	s := tab.EnsureWS()
	tab.WSConnect(context.Background(), nil, nil, nil)
	waitWS(t, s, func() bool {
		var sawPing, sawPong bool
		for _, m := range s.Messages {
			if m.Opcode == ws.OpPing && m.Dir == ws.DirIn {
				sawPing = true
			}
			if m.Opcode == ws.OpPong && m.Dir == ws.DirOut && m.Note == "auto-pong" {
				sawPong = true
			}
		}
		return sawPing && sawPong
	})
	tab.MarkClosed()
}

func TestWSDebouncerTriggerCoalesces(t *testing.T) {
	d := newWSDebouncer(new(app.Window))
	d.trigger()
	if !d.armed.Load() {
		t.Fatal("the first trigger must arm the debouncer")
	}
	d.trigger()
	if !d.armed.Load() {
		t.Error("a second trigger while armed must stay armed")
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && d.armed.Load() {
		time.Sleep(2 * time.Millisecond)
	}
	if d.armed.Load() {
		t.Error("the debouncer never disarmed")
	}
	d.trigger()

	var nilD *wsDebouncer
	nilD.trigger()
	(&wsDebouncer{}).trigger()
}

func TestAttachWSWindowIsIdempotent(t *testing.T) {
	tab := NewRequestTab("t")
	win := new(app.Window)
	tab.AttachWSWindow(win)
	s := tab.EnsureWS()
	if s.notify == nil {
		t.Fatal("AttachWSWindow must install a notifier")
	}
	first := s.notify
	tab.AttachWSWindow(new(app.Window))
	if s.notify != first {
		t.Error("AttachWSWindow must not replace an existing notifier")
	}
	s.appendMessage(WSDisplayMessage{Payload: []byte("x")})
}

func TestWSSendProtoOverConnection(t *testing.T) {
	received := make(chan []byte, 4)
	url := startWSEcho(t, ws.UpgradeOptions{}, func(conn *ws.Conn) {
		for {
			op, payload, err := conn.ReadMessage()
			if err != nil {
				return
			}
			if op == ws.OpBinary {
				cp := make([]byte, len(payload))
				copy(cp, payload)
				select {
				case received <- cp:
				default:
				}
				_ = conn.WriteMessage(ws.OpBinary, payload)
			}
		}
	})

	tab := NewRequestTab("t")
	tab.URLInput.SetText(url)
	s := tab.EnsureWS()
	s.UseMsgpackProto = true
	s.ProtoCmdEditor.SetText("5")
	s.ProtoSeqEditor.SetText("11")
	s.ProtoOpcodeEditor.SetText("2")

	tab.WSConnect(context.Background(), nil, nil, nil)
	waitWS(t, s, func() bool { return s.State() == WSStateOpen })

	s.ComposerEditor.SetText(`{"hello":"world"}`)
	tab.SendFromComposer()

	select {
	case <-received:
	case <-time.After(10 * time.Second):
		t.Fatal("the server never received the encoded frame")
	}

	waitWS(t, s, func() bool {
		for _, m := range s.Messages {
			if m.Dir == ws.DirIn && m.Proto != nil {
				return true
			}
		}
		return false
	})
	for _, m := range wsMessages(s) {
		if m.Dir == ws.DirOut && m.Proto != nil {
			if m.Proto.Cmd != 5 || m.Proto.Seq != 11 || m.Proto.Opcode != 2 {
				t.Errorf("outgoing proto header = %+v, want cmd=5 seq=11 op=2", m.Proto)
			}
			if !strings.Contains(m.Proto.JSON, "hello") {
				t.Errorf("outgoing proto JSON = %q", m.Proto.JSON)
			}
		}
	}
	tab.MarkClosed()
}

func TestWSSendProtoRejectsInvalidJSON(t *testing.T) {
	url := startWSEcho(t, ws.UpgradeOptions{}, echoUntilClosed)
	tab := NewRequestTab("t")
	tab.URLInput.SetText(url)
	s := tab.EnsureWS()
	tab.WSConnect(context.Background(), nil, nil, nil)
	waitWS(t, s, func() bool { return s.State() == WSStateOpen })

	tab.WSSendProto(`{"broken":`)
	waitWS(t, s, func() bool {
		for _, m := range s.Messages {
			if strings.HasPrefix(m.Error, "JSON parse: ") {
				return true
			}
		}
		return false
	})
	tab.MarkClosed()
}

func TestWSSendProtoEmptyPayloadIsAllowed(t *testing.T) {
	url := startWSEcho(t, ws.UpgradeOptions{}, echoUntilClosed)
	tab := NewRequestTab("t")
	tab.URLInput.SetText(url)
	s := tab.EnsureWS()
	tab.WSConnect(context.Background(), nil, nil, nil)
	waitWS(t, s, func() bool { return s.State() == WSStateOpen })

	tab.WSSendProto("   ")
	waitWS(t, s, func() bool {
		for _, m := range s.Messages {
			if m.Dir == ws.DirOut && m.Proto != nil {
				return true
			}
		}
		return false
	})
	for _, m := range wsMessages(s) {
		if m.Error != "" {
			t.Errorf("an empty proto payload must not error: %q", m.Error)
		}
	}
	tab.MarkClosed()
}

func TestWSOpcodeChoicesSwitchMode(t *testing.T) {
	rig := newWSRig()
	s := rig.tab.EnsureWS()
	s.OpcodeMenuOpen = true
	rig.frame()

	s.OpcodeBinChoice.Click()
	rig.frame()
	rig.frame()
	if s.OpcodeText {
		t.Error("picking BIN must clear OpcodeText")
	}
	if s.OpcodeMenuOpen {
		t.Error("picking an opcode must close the menu")
	}

	s.OpcodeMenuOpen = true
	rig.frame()
	s.OpcodeTextChoice.Click()
	rig.frame()
	rig.frame()
	if !s.OpcodeText {
		t.Error("picking TEXT must set OpcodeText")
	}
}

func TestWSHeaderAddAndDelete(t *testing.T) {
	rig := newWSRig()
	s := rig.tab.EnsureWS()
	s.HeadersCollapsed = true
	rig.frame()

	before := len(rig.tab.Headers)
	s.HeadersAddBtn.Click()
	rig.frame()
	rig.frame()
	if len(rig.tab.Headers) != before+1 {
		t.Fatalf("headers = %d, want %d", len(rig.tab.Headers), before+1)
	}
	if s.HeadersCollapsed {
		t.Error("adding a header must expand the headers area")
	}

	rig.tab.Headers[0].DelBtn.Click()
	rig.frame()
	rig.frame()
	if len(rig.tab.Headers) != before {
		t.Errorf("headers = %d after delete, want %d", len(rig.tab.Headers), before)
	}
}

func TestWSDisconnectButtonUsesHostHook(t *testing.T) {
	rig := newWSRig()
	s := rig.tab.EnsureWS()
	s.setState(WSStateOpen)
	var called int
	rig.tab.WSHost.OnDisconnect = func(*RequestTab) { called++ }
	rig.frame()

	s.DisconnectBtn.Click()
	rig.frame()
	rig.frame()
	if called != 1 {
		t.Errorf("OnDisconnect called %d times, want 1", called)
	}
	if s.State() != WSStateOpen {
		t.Errorf("the host hook must own the teardown, state = %v", s.State())
	}
}

func TestWSComposerSendIgnoredWhileDisconnected(t *testing.T) {
	rig := newWSRig()
	s := rig.tab.EnsureWS()
	rig.frame()
	s.ComposerSendBtn.Click()
	rig.frame()
	rig.frame()
	if len(wsMessages(s)) != 0 {
		t.Errorf("Send must be inert while disconnected, got %+v", wsMessages(s))
	}
}

func TestWSCopyButtonsRunWithoutPanic(t *testing.T) {
	rig := newWSRig()
	s := rig.tab.EnsureWS()
	s.DetailEditor.SetText("detail")
	rig.frame()
	s.ComposerCopyBtn.Click()
	rig.frame()
	s.DetailCopyBtn.Click()
	rig.frame()
	rig.frame()
}

func TestH20WSEditorsUseAppShortcuts(t *testing.T) {
	rig := newWSVRig()
	s := rig.tab.EnsureWS()
	s.HeadersCollapsed = true
	s.UseMsgpackProto = true
	s.ComposerEditor.SetText("foo.bar")
	rig.frames(3)

	rig.focusTag(&s.ProtoSeqEditor)
	s.ProtoSeqEditor.SetText("12")
	s.ProtoSeqEditor.SetCaret(2, 2)
	rig.frames(2)
	rig.pressKey(key.NameReturn, 0)
	rig.pressKey(key.NameReturn, key.ModShift)
	if got := s.ProtoSeqEditor.Text(); got != "12" {
		t.Errorf("Enter in the single-line seq field changed it to %q", got)
	}

	rig.focusTag(&s.ComposerEditor)
	s.ComposerEditor.SetCaret(7, 7)
	rig.frames(2)
	rig.pressKey(key.NameLeftArrow, key.ModShortcut)
	if caret, _ := s.ComposerEditor.Selection(); caret != 4 {
		t.Errorf("Ctrl+Left in the composer from the end of foo.bar landed at %d, want 4 (the app's word rules)", caret)
	}
}

func TestP4X6ProtocolSwitchClosesTheSocket(t *testing.T) {
	url := startWSEcho(t, ws.UpgradeOptions{}, echoUntilClosed)
	rig := newWSVRig()
	rig.tab.URLInput.SetText(url)
	s := rig.tab.EnsureWS()
	rig.frames(2)
	rig.tab.WSConnect(context.Background(), nil, nil, nil)
	waitWS(t, s, func() bool { return s.State() == WSStateOpen })
	rig.tab.ProtocolClickables[2].Click()
	rig.frames(2)
	if rig.tab.Method != MethodGraphQL {
		t.Fatalf("setup: protocol not switched (%q)", rig.tab.Method)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && s.State() != WSStateClosed {
		time.Sleep(5 * time.Millisecond)
	}
	if st := s.State(); st != WSStateClosed {
		t.Errorf("the socket is still %v behind a tab that now shows GraphQL", st)
		rig.tab.WSDisconnect()
	}
}

type detachedCtx struct {
	context.Context
	done chan struct{}
}

func (c detachedCtx) Done() <-chan struct{} { return c.done }

func (c detachedCtx) Err() error {
	select {
	case <-c.done:
		return context.Canceled
	default:
		return nil
	}
}

func pendingCancelWatchers() int {
	buf := make([]byte, 4<<20)
	n := runtime.Stack(buf, true)
	return strings.Count(string(buf[:n]), "context.(*cancelCtx).propagateCancel")
}

func TestWSConnectCancelsContextOnPeerClose(t *testing.T) {
	url := startWSEcho(t, ws.UpgradeOptions{}, func(conn *ws.Conn) {
		_ = conn.WriteClose(ws.CloseNormal, "bye")
	})
	root := detachedCtx{Context: context.Background(), done: make(chan struct{})}
	defer close(root.done)

	tab := NewRequestTab("t")
	tab.URLInput.SetText(url)
	s := tab.EnsureWS()
	before := pendingCancelWatchers()
	const rounds = 5
	for i := 0; i < rounds; i++ {
		tab.WSConnect(root, nil, nil, nil)
		waitWS(t, s, func() bool { return s.State() == WSStateClosed })
	}
	deadline := time.Now().Add(3 * time.Second)
	for pendingCancelWatchers() > before && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if leaked := pendingCancelWatchers() - before; leaked > 0 {
		t.Errorf("%d dial contexts are still registered with the root context after %d peer-closed sessions", leaked, rounds)
	}
	s.sessionMu.Lock()
	stale := s.cancel != nil
	s.sessionMu.Unlock()
	if stale {
		t.Error("the session keeps the cancel func of a finished connection")
	}
}

func TestWSConnectFailureReleasesCancel(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	_ = l.Close()
	tab := NewRequestTab("t")
	tab.URLInput.SetText("ws://" + addr + "/socket")
	s := tab.EnsureWS()
	tab.WSConnect(context.Background(), nil, nil, nil)
	waitWS(t, s, func() bool { return s.State() == WSStateClosed })
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		s.sessionMu.Lock()
		released := s.cancel == nil
		s.sessionMu.Unlock()
		if released {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Error("the session keeps the cancel func of a failed connection")
}
