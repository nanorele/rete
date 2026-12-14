package workspace

import (
	"context"
	"image"
	"strings"
	"testing"
	"time"

	"rete/internal/model"
	"rete/internal/persist"
	"rete/internal/ui/binview"
	"rete/pkg/syntax"
	"rete/pkg/ws"

	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/widget"
	"github.com/uorg-saver/easyjson"
)

func TestH19EnterInURLWhileConnectedDoesNotSubmit(t *testing.T) {
	rig := newWSVRig()
	s := rig.tab.EnsureWS()
	rig.frames(2)
	rig.focusTag(&rig.tab.URLInput)
	s.setState(WSStateOpen)
	rig.pressKey(key.NameReturn, 0)
	if rig.tab.URLSubmitted {
		t.Errorf("Enter in the URL field of a connected WS tab raised a submit (the app sends the composer on it)")
	}
	s.setState(WSStateClosed)
	rig.pressKey(key.NameReturn, 0)
	if !rig.tab.URLSubmitted {
		t.Errorf("Enter in the URL field of a disconnected WS tab must still connect")
	}
}

func TestP4F19SubprotocolListHasScrollbar(t *testing.T) {
	rig := newWSRig()
	s := rig.tab.EnsureWS()
	for i := 0; i < 9; i++ {
		s.AddSubprotocol("proto" + itoa(i))
	}
	rig.frames(3)
	area := image.Rect(rig.size.X-80, rig.paneTop(), rig.size.X, rig.paneTop()+s.splitPaneRec)
	first, ok := rig.hoverBox(&s.Subprotocols[0].DelBtn, area, 2, 2)
	if !ok {
		t.Fatalf("setup: first subprotocol row not found")
	}
	listRight := rig.size.X - 4 - 1 - 4
	rig.clickXY(listRight-3, first.Min.Y+70)
	rig.frames(3)
	if n := len(s.Subprotocols); n != 10 {
		t.Fatalf("a click at the right edge of the overflowing Subprotocols list deleted a row (%d left): there is no scrollbar there", n)
	}
	if pos := s.SubprotosList.Position; pos.First == 0 && pos.Offset == 0 {
		t.Errorf("a click on the Subprotocols scrollbar track did not scroll the list")
	}
}

func TestDoubleClickSelectsWholeJSONStringValue(t *testing.T) {
	resp := "{\n  \"type\": \"qrCode\",\n  \"message\": \"hello big/wide world\"\n}"
	rig := newRespRig(resp, false)
	rig.size = image.Pt(700, 300)
	got := rig.doubleClickSelections(syntax.LangJSON, 2)
	if !got["hello big/wide world"] {
		t.Errorf("double-click inside a JSON string value must select everything between the quotes; got %q", keysOf(got))
	}
	if !got["message"] {
		t.Errorf("double-click on the key must select the key; got %q", keysOf(got))
	}
	for _, part := range []string{"hello", "big", "wide", "world", "/"} {
		if got[part] {
			t.Errorf("double-click selected only %q of the string value", part)
		}
	}
}

func keysOf(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func review5Restart(t *testing.T, tab *RequestTab) *RequestTab {
	t.Helper()
	data, err := easyjson.Marshal(persist.AppState{Tabs: []persist.TabState{StateFromTab(tab)}})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var back persist.AppState
	if err := easyjson.Unmarshal(data, &back); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	return TabFromState(back.Tabs[0])
}

func TestReview5WSPaneStateSurvivesRestart(t *testing.T) {
	tab := NewRequestTab("ws")
	tab.Method = MethodWS
	tab.URLInput.SetText("wss://example.com/socket")
	s := tab.EnsureWS()
	s.HeadersAbsHeight = 77
	s.ComposerEditor.SetText("{\"op\":\"subscribe\"}")
	s.OpcodeText = false

	got := review5Restart(t, tab).EnsureWS()
	if got.HeadersAbsHeight != 77 {
		t.Errorf("the WS headers pane was dragged to 77dp (the drag asks for a layout save), after a restart it is %ddp", got.HeadersAbsHeight)
	}
	if txt := got.ComposerEditor.Text(); txt != "{\"op\":\"subscribe\"}" {
		t.Errorf("the WS composer text is lost on restart (got %q): an HTTP tab keeps its body, a WS tab loses the message being written", txt)
	}
	if got.OpcodeText {
		t.Errorf("the composer opcode BIN comes back as TEXT after a restart: the hex draft would be sent as text")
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

func TestWSCollapseStateSurvivesRestart(t *testing.T) {
	src := NewRequestTab("Socket")
	src.Method = MethodWS
	s := src.EnsureWS()
	s.OptionsExpanded = true
	s.HeadersCollapsed = true
	s.ComposeCollapsed = true
	s.MessagesCollapsed = true
	s.composeSavedRatio = 0.38
	s.msgsSavedRatio = 0.62

	ts := marshalTab(t, src)
	if ts.WS == nil {
		t.Fatal("WS state missing")
	}
	if !ts.WS.HeadersCollapsed || !ts.WS.ComposeCollapsed || !ts.WS.MessagesCollapsed {
		t.Fatalf("WS collapse flags missing from the saved state: %+v", ts.WS)
	}

	d := TabFromState(ts).WS
	if d == nil {
		t.Fatal("WS session not restored")
	}
	if !d.OptionsExpanded || !d.HeadersCollapsed || !d.ComposeCollapsed || !d.MessagesCollapsed {
		t.Errorf("WS collapse state lost: options=%v headers=%v compose=%v messages=%v",
			d.OptionsExpanded, d.HeadersCollapsed, d.ComposeCollapsed, d.MessagesCollapsed)
	}
	if d.composeSavedRatio != 0.38 || d.msgsSavedRatio != 0.62 {
		t.Errorf("saved WS reopen ratios = %v/%v, want 0.38/0.62", d.composeSavedRatio, d.msgsSavedRatio)
	}
}

func TestExampleStatusText(t *testing.T) {
	cases := []struct {
		name string
		ex   model.ParsedExample
		want string
	}{
		{"code and status", model.ParsedExample{Code: 200, Status: "OK", RespBody: "abc"}, "200 OK"},
		{"code only", model.ParsedExample{Code: 404, RespBody: ""}, "404"},
		{"status only", model.ParsedExample{Status: "Created"}, "Created"},
		{"neither", model.ParsedExample{}, "Example"},
	}
	for _, c := range cases {
		got := exampleStatusText(c.ex)
		if !strings.HasPrefix(got, c.want+"  ") {
			t.Errorf("%s: exampleStatusText = %q, want prefix %q", c.name, got, c.want)
		}
		if !strings.Contains(got, formatSize(int64(len(c.ex.RespBody)))) {
			t.Errorf("%s: exampleStatusText = %q, want the body size appended", c.name, got)
		}
	}
}

func TestOpcodeStringRoundTrip(t *testing.T) {
	if got := opcodeToString(ws.OpBinary); got != "BIN" {
		t.Errorf("opcodeToString(OpBinary) = %q, want BIN", got)
	}
	if got := opcodeToString(ws.OpText); got != "TEXT" {
		t.Errorf("opcodeToString(OpText) = %q, want TEXT", got)
	}
	if got := opcodeToString(ws.OpPing); got != "TEXT" {
		t.Errorf("opcodeToString(OpPing) = %q, want the TEXT fallback", got)
	}
	for _, s := range []string{"BIN", "binary"} {
		if got := opcodeFromString(s); got != ws.OpBinary {
			t.Errorf("opcodeFromString(%q) = %v, want OpBinary", s, got)
		}
	}
	for _, s := range []string{"TEXT", "text", "", "nonsense"} {
		if got := opcodeFromString(s); got != ws.OpText {
			t.Errorf("opcodeFromString(%q) = %v, want OpText", s, got)
		}
	}
}

func TestStateFromTabWebSocketRoundTrip(t *testing.T) {
	src := NewRequestTab("Socket")
	src.Method = MethodWS
	src.URLInput.SetText("wss://echo.test/ws")
	s := src.EnsureWS()
	s.AddSubprotocol("chat")
	s.AddSubprotocol("   ")
	s.OptionsExpanded = true
	s.SubprotosAbsHeight = 90
	s.OfferDeflate = true
	s.UseMsgpackProto = true
	s.ProtoCmdEditor.SetText("7")
	s.ProtoSeqEditor.SetText("-3")
	s.ProtoOpcodeEditor.SetText("12")
	s.InsecureSkipVerify = true
	s.UseReteCA = true
	s.SplitRatio = 0.3
	s.ComposerRatio = 0.7
	s.AppendSavedSend("hello", "hi", ws.OpText)
	s.AppendSavedSend("blob", "00ff", ws.OpBinary)

	ts := StateFromTab(src)
	if ts.Kind != TabKindWebSocket {
		t.Fatalf("Kind = %q, want websocket", ts.Kind)
	}
	if ts.WS == nil {
		t.Fatal("WS state missing")
	}
	if len(ts.WS.Subprotocols) != 1 || ts.WS.Subprotocols[0] != "chat" {
		t.Errorf("Subprotocols = %#v, want blank entries dropped", ts.WS.Subprotocols)
	}

	dst := TabFromState(ts)
	if dst.Method != MethodWS {
		t.Errorf("Method = %q", dst.Method)
	}
	d := dst.WS
	if d == nil {
		t.Fatal("WS session not restored")
	}
	if got := d.SubprotocolList(); len(got) != 1 || got[0] != "chat" {
		t.Errorf("SubprotocolList = %#v", got)
	}
	if !d.OptionsExpanded || d.SubprotosAbsHeight != 90 {
		t.Errorf("options = %v/%d", d.OptionsExpanded, d.SubprotosAbsHeight)
	}
	if !d.OfferDeflate || !d.UseMsgpackProto || !d.InsecureSkipVerify || !d.UseReteCA {
		t.Error("WS toggles did not survive the round trip")
	}
	if d.ProtoCmdEditor.Text() != "7" || d.ProtoSeqEditor.Text() != "-3" || d.ProtoOpcodeEditor.Text() != "12" {
		t.Errorf("proto fields = %q/%q/%q", d.ProtoCmdEditor.Text(), d.ProtoSeqEditor.Text(), d.ProtoOpcodeEditor.Text())
	}
	if d.SplitRatio != 0.3 || d.ComposerRatio != 0.7 {
		t.Errorf("ws ratios = %v/%v", d.SplitRatio, d.ComposerRatio)
	}
	if len(d.SavedSends) != 2 {
		t.Fatalf("SavedSends = %d, want 2", len(d.SavedSends))
	}
	if d.SavedSends[0].Opcode != ws.OpText || d.SavedSends[1].Opcode != ws.OpBinary {
		t.Errorf("saved-send opcodes = %v/%v", d.SavedSends[0].Opcode, d.SavedSends[1].Opcode)
	}
	if d.SavedSends[0].Name != "hello" || d.SavedSends[1].Text != "00ff" {
		t.Errorf("saved sends = %+v", d.SavedSends)
	}
}

func TestWSStateString(t *testing.T) {
	cases := []struct {
		st   WSState
		want string
	}{
		{WSStateIdle, "Idle"},
		{WSStateConnecting, "Connecting"},
		{WSStateOpen, "Open"},
		{WSStateClosing, "Closing"},
		{WSStateClosed, "Closed"},
		{WSState(99), "?"},
	}
	for _, c := range cases {
		if got := c.st.String(); got != c.want {
			t.Errorf("WSState(%d).String() = %q, want %q", c.st, got, c.want)
		}
	}
}

func TestTrimSpaceLocal(t *testing.T) {
	cases := []struct{ in, want string }{
		{"", ""},
		{"   ", ""},
		{"\t\n\r ", ""},
		{"a", "a"},
		{"  a  ", "a"},
		{"\ta b\n", "a b"},
		{"a  ", "a"},
		{"  a", "a"},
	}
	for _, c := range cases {
		if got := trimSpaceLocal(c.in); got != c.want {
			t.Errorf("trimSpaceLocal(%q) = %q, want %q", c.in, got, c.want)
		}
	}
	for b := 0; b < 256; b++ {
		want := b == ' ' || b == '\t' || b == '\n' || b == '\r'
		if got := isSpaceByte(byte(b)); got != want {
			t.Errorf("isSpaceByte(%d) = %v, want %v", b, got, want)
		}
	}
}

func TestWSSessionStateAndStatus(t *testing.T) {
	s := newWSSession()
	if s.State() != WSStateIdle {
		t.Errorf("fresh state = %v, want Idle", s.State())
	}
	s.setState(WSStateOpen)
	if s.State() != WSStateOpen {
		t.Errorf("state = %v, want Open", s.State())
	}
	s.setStatus("Connected", false)
	if s.StatusText() != "Connected" || s.StatusIsError() {
		t.Errorf("status = %q/%v", s.StatusText(), s.StatusIsError())
	}
	s.setStatus("Boom", true)
	if s.StatusText() != "Boom" || !s.StatusIsError() {
		t.Errorf("status = %q/%v", s.StatusText(), s.StatusIsError())
	}
}

func TestWSSessionConnInfoAndGetConn(t *testing.T) {
	s := newWSSession()
	if s.getConn() != nil {
		t.Error("a fresh session must have no connection")
	}
	if s.Subprotocol() != "" {
		t.Errorf("Subprotocol = %q, want empty", s.Subprotocol())
	}
	ext := ws.ExtParams{Negotiated: true, ServerNoContextTakeover: true}
	s.setConnInfo(nil, "chat", ext)
	if s.Subprotocol() != "chat" {
		t.Errorf("Subprotocol = %q", s.Subprotocol())
	}
	if got := s.NegotiatedExtensions(); got != ext {
		t.Errorf("NegotiatedExtensions = %+v, want %+v", got, ext)
	}
}

func TestWSSubprotocolListDropsBlanks(t *testing.T) {
	s := newWSSession()
	s.AddSubprotocol("  chat  ")
	s.AddSubprotocol("")
	s.AddSubprotocol("\t\n")
	s.AddSubprotocol("json")
	got := s.SubprotocolList()
	if len(got) != 2 || got[0] != "chat" || got[1] != "json" {
		t.Errorf("SubprotocolList = %#v, want [chat json]", got)
	}
}

func TestWSSessionMarkClosedIsIdempotent(t *testing.T) {
	s := newWSSession()
	var cancels int
	s.cancel = func() { cancels++ }
	s.markClosed()
	s.markClosed()
	if cancels != 1 {
		t.Errorf("cancel called %d times, want exactly 1", cancels)
	}
}

func TestWSPeerCloseIsReported(t *testing.T) {
	url := startWSEcho(t, ws.UpgradeOptions{}, func(conn *ws.Conn) {
		_ = conn.WriteClose(ws.CloseProtocolError, "bad frame")
		time.Sleep(50 * time.Millisecond)
	})

	tab := NewRequestTab("t")
	tab.URLInput.SetText(url)
	s := tab.EnsureWS()
	tab.WSConnect(context.Background(), nil, nil, nil)
	waitWS(t, s, func() bool {
		for _, m := range s.Messages {
			if strings.Contains(m.Note, "Closed by peer") && strings.Contains(m.Note, "bad frame") {
				return true
			}
		}
		return false
	})
	waitWS(t, s, func() bool { return s.State() == WSStateClosed })
	if !s.StatusIsError() {
		t.Errorf("an abnormal peer close must flag an error, status=%q", s.StatusText())
	}
}

func newWSRig() *vstackRig {
	rig := newVStackRig()
	rig.tab.Method = MethodWS
	rig.tab.URLInput.SetText("wss://echo.test/socket")
	rig.size = image.Pt(1200, 800)
	s := rig.tab.EnsureWS()
	s.OptionsExpanded = true
	s.AddSubprotocol("chat")
	s.ComposerEditor.SetText("hello")
	return rig
}

func TestWSToggleButtons(t *testing.T) {
	cases := []struct {
		name  string
		click func(*WSSession)
		check func(*WSSession) bool
	}{
		{"options", func(s *WSSession) { s.OptionsBtn.Click() }, func(s *WSSession) bool { return !s.OptionsExpanded }},
		{"deflate", func(s *WSSession) { s.OfferDeflateBtn.Click() }, func(s *WSSession) bool { return !s.OfferDeflate }},
		{"msgpack", func(s *WSSession) { s.MsgpackProtoBtn.Click() }, func(s *WSSession) bool { return s.UseMsgpackProto }},
		{"insecure", func(s *WSSession) { s.InsecureBtn.Click() }, func(s *WSSession) bool { return s.InsecureSkipVerify }},
		{"rete ca", func(s *WSSession) { s.UseReteCABtn.Click() }, func(s *WSSession) bool { return s.UseReteCA }},
		{"headers collapse", func(s *WSSession) { s.HeadersCollapseBtn.Click() }, func(s *WSSession) bool { return s.HeadersCollapsed }},
		{"composer wrap", func(s *WSSession) { s.ComposerWrapBtn.Click() }, func(s *WSSession) bool { return !s.ComposerWrap }},
		{"opcode menu", func(s *WSSession) { s.OpcodeMenuBtn.Click() }, func(s *WSSession) bool { return s.OpcodeMenuOpen }},
		{"filter menu", func(s *WSSession) { s.FilterMenuBtn.Click() }, func(s *WSSession) bool { return s.FilterMenuOpen }},
		{"hide ping", func(s *WSSession) { s.FilterPingBtn.Click() }, func(s *WSSession) bool { return s.Filter.HidePing }},
		{"hide pong", func(s *WSSession) { s.FilterPongBtn.Click() }, func(s *WSSession) bool { return s.Filter.HidePong }},
		{"hide close", func(s *WSSession) { s.FilterCloseBtn.Click() }, func(s *WSSession) bool { return s.Filter.HideClose }},
		{"detail hex", func(s *WSSession) { s.DetailBin.Btn(binview.ModeHexDump).Click() }, func(s *WSSession) bool { return s.DetailBin.Mode == binview.ModeHexDump }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rig := newWSRig()
			s := rig.tab.EnsureWS()
			rig.frame()
			c.click(s)
			rig.frame()
			rig.frame()
			if !c.check(s) {
				t.Errorf("%s button did not take effect", c.name)
			}
		})
	}
}

func TestWSAddAndDeleteSubprotocols(t *testing.T) {
	rig := newWSRig()
	s := rig.tab.EnsureWS()
	rig.frame()

	before := len(s.Subprotocols)
	s.AddSubprotoBtn.Click()
	rig.frame()
	rig.frame()
	if len(s.Subprotocols) != before+1 {
		t.Fatalf("subprotocols = %d, want %d", len(s.Subprotocols), before+1)
	}
	if !s.OptionsExpanded {
		t.Error("adding a subprotocol must expand the options area")
	}

	s.Subprotocols[0].DelBtn.Click()
	rig.frame()
	rig.frame()
	if len(s.Subprotocols) != before {
		t.Errorf("subprotocols = %d after delete, want %d", len(s.Subprotocols), before)
	}
}

func TestWSMessageListRendersEveryOpcode(t *testing.T) {
	rig := newWSRig()
	s := rig.tab.EnsureWS()
	now := time.Unix(1700000000, 0)
	s.Messages = []WSDisplayMessage{
		{Time: now, Dir: ws.DirOut, Opcode: ws.OpText, Payload: []byte("out")},
		{Time: now, Dir: ws.DirIn, Opcode: ws.OpBinary, Payload: []byte{0, 1, 2}},
		{Time: now, Dir: ws.DirIn, Opcode: ws.OpPing, Payload: []byte("p")},
		{Time: now, Dir: ws.DirOut, Opcode: ws.OpPong, Payload: []byte("p")},
		{Time: now, Dir: ws.DirIn, Opcode: ws.OpClose, Payload: []byte{0x03, 0xe8, 'x'}},
		{Time: now, Note: "Connected"},
		{Time: now, Error: "Read: boom"},
		{Time: now, Dir: ws.DirOut, Opcode: ws.OpBinary, Payload: []byte{9},
			Proto: &ProtoView{Cmd: 1, Seq: 2, Opcode: 3, JSON: `{"k":1}`}},
	}

	for _, sel := range []int{-1, 0, 4, 5, 6, 7} {
		s.Selected = sel
		for i := 0; i < 2; i++ {
			rig.frame()
		}
	}

	s.Filter.HidePing = true
	s.Filter.HidePong = true
	s.Filter.HideClose = true
	s.Selected = 0
	for i := 0; i < 2; i++ {
		rig.frame()
	}
}

func TestWSStatusBarReflectsSessionState(t *testing.T) {
	rig := newWSRig()
	s := rig.tab.EnsureWS()
	for _, st := range []WSState{WSStateIdle, WSStateConnecting, WSStateOpen, WSStateClosing, WSStateClosed} {
		s.setState(st)
		s.setStatus(st.String(), st == WSStateClosed)
		for i := 0; i < 2; i++ {
			rig.frame()
		}
	}
	s.setState(WSStateOpen)
	s.setConnInfo(nil, "chat", ws.ExtParams{Negotiated: true})
	rig.frame()
	if got := s.formatNegotiated(); got == "" {
		t.Error("an open negotiated session must describe its handshake")
	}
}

func TestP4N2FilterHidingTheSelectedMessageClosesDetail(t *testing.T) {
	rig := newWSVRig()
	s := rig.tab.EnsureWS()
	s.HeadersCollapsed = true
	s.appendMessage(WSDisplayMessage{Time: time.Now(), Dir: ws.DirIn, Opcode: ws.OpText, Payload: []byte("one")})
	s.appendMessage(WSDisplayMessage{Time: time.Now(), Dir: ws.DirIn, Opcode: ws.OpPing, Payload: []byte("ping")})
	s.appendMessage(WSDisplayMessage{Time: time.Now(), Dir: ws.DirIn, Opcode: ws.OpText, Payload: []byte("two")})
	rig.frames(3)
	s.Selected = 1
	rig.frames(2)
	if s.DetailEditor.Text() != "ping" {
		t.Fatalf("setup: detail shows %q", s.DetailEditor.Text())
	}
	s.FilterPingBtn.Click()
	rig.frames(3)
	if !s.Filter.HidePing {
		t.Fatalf("setup: filter not applied")
	}
	if s.Selected != -1 {
		t.Errorf("hiding PING left the hidden message %d selected: the detail shows a row that is not in the list", s.Selected)
	}

	s.Selected = 2
	rig.frames(2)
	s.FilterPongBtn.Click()
	rig.frames(3)
	if s.Selected != 2 {
		t.Errorf("a filter change that keeps the selected message visible moved the selection to %d", s.Selected)
	}
}

func TestP4F19EditorBoxesFocusFromThePaddingRing(t *testing.T) {
	t.Run("ws composer", func(t *testing.T) {
		rig := newWSVRig()
		s := rig.tab.EnsureWS()
		s.HeadersCollapsed = true
		rig.frames(3)
		y0, y1, ok := longestRun(rig.cursorRuns(300, rig.paneTop(), rig.paneTop()+s.splitPaneRec, pointer.CursorText))
		if !ok {
			t.Fatalf("setup: composer editor not found")
		}
		rig.checkRingFocuses(t, "Compose", &s.ComposerEditor, y0, y1)
	})
	t.Run("ws detail", func(t *testing.T) {
		rig := newWSVRig()
		s := rig.tab.EnsureWS()
		s.HeadersCollapsed = true
		s.appendMessage(WSDisplayMessage{Time: time.Now(), Dir: ws.DirIn, Opcode: ws.OpText, Payload: []byte("hello")})
		s.Selected = 0
		rig.frames(3)
		y0, y1, ok := longestRun(rig.cursorRuns(300, rig.paneTop()+s.splitPaneRec, rig.size.Y, pointer.CursorText))
		if !ok {
			t.Fatalf("setup: detail editor not found")
		}
		rig.checkRingFocuses(t, "Detail", &s.DetailEditor, y0, y1)
	})
	t.Run("graphql", func(t *testing.T) {
		rig := newGQLRig(image.Pt(1000, 700))
		rig.tab.HeadersExpanded = false
		g := rig.tab.EnsureGQL()
		rig.frames(3)
		runs := rig.cursorRuns(300, rig.paneTop(), rig.paneTop()+rig.tab.splitPaneRec, pointer.CursorText)
		if len(runs) != 2 {
			t.Fatalf("setup: found %d text areas in the GraphQL composer, want Query and Variables", len(runs))
		}
		rig.checkRingFocuses(t, "Query", &g.Query, runs[0][0], runs[0][1])
		rig.checkRingFocuses(t, "Variables", &g.Variables, runs[1][0], runs[1][1])
	})
}

func TestP4F19EditorBoxesHaveScrollThumb(t *testing.T) {
	long := strings.Repeat("line of text\n", 300)
	check := func(t *testing.T, rig *vstackRig, name string, ed *widget.Editor, y0, y1 int) {
		t.Helper()
		x := rig.size.X - 4 - 1 - 4
		rig.dragXY(x, y1-50, y1-20)
		if y := ed.GetScrollY(); y != 0 {
			t.Errorf("%s: dragging in the right strip far below the thumb scrolled by %dpx", name, y)
		}
		rig.dragXY(x, y0+4, y0+44)
		if y := ed.GetScrollY(); y == 0 {
			t.Errorf("%s: no scroll thumb: dragging at the top of the right edge did not scroll the text", name)
		}
	}
	t.Run("ws composer", func(t *testing.T) {
		rig := newWSVRig()
		s := rig.tab.EnsureWS()
		s.HeadersCollapsed = true
		s.ComposerEditor.SetText(long)
		rig.frames(3)
		y0, y1, ok := longestRun(rig.cursorRuns(300, rig.paneTop(), rig.paneTop()+s.splitPaneRec, pointer.CursorText))
		if !ok {
			t.Fatalf("setup: composer editor not found")
		}
		check(t, rig, "Compose", &s.ComposerEditor, y0, y1)
	})
	t.Run("ws detail", func(t *testing.T) {
		rig := newWSVRig()
		s := rig.tab.EnsureWS()
		s.HeadersCollapsed = true
		s.appendMessage(WSDisplayMessage{Time: time.Now(), Dir: ws.DirIn, Opcode: ws.OpText, Payload: []byte(long)})
		s.Selected = 0
		rig.frames(3)
		y0, y1, ok := longestRun(rig.cursorRuns(300, rig.paneTop()+s.splitPaneRec, rig.size.Y, pointer.CursorText))
		if !ok {
			t.Fatalf("setup: detail editor not found")
		}
		check(t, rig, "Detail", &s.DetailEditor, y0, y1)
	})
	t.Run("graphql query", func(t *testing.T) {
		rig := newGQLRig(image.Pt(1000, 700))
		rig.tab.HeadersExpanded = false
		g := rig.tab.EnsureGQL()
		g.Query.SetText(long)
		rig.frames(3)
		runs := rig.cursorRuns(300, rig.paneTop(), rig.paneTop()+rig.tab.splitPaneRec, pointer.CursorText)
		if len(runs) != 2 {
			t.Fatalf("setup: found %d text areas, want 2", len(runs))
		}
		check(t, rig, "Query", &g.Query, runs[0][0], runs[0][1])
	})
}
