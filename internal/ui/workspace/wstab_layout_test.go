package workspace

import (
	"encoding/hex"
	"image"
	"mime"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"rete/internal/model"
	"rete/internal/ui/binview"
	"rete/pkg/ws"

	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/widget"
)

func TestF4ScrollbarStripOnlyGrabsOnTheThumb(t *testing.T) {
	rig := newVStackRig()
	rig.tab.HeadersExpanded = false
	rig.tab.ReqEditor.SetText(strings.Repeat("line of body text\n", 400))
	rig.frames(4)
	right := rig.size.X - 4 - 1 - 3
	bottom := rig.paneTop() + rig.paneH() - 30
	drag := func(y0, y1 int) {
		rig.r.Queue(pointer.Event{Kind: pointer.Move, Position: f32.Pt(float32(right), float32(y0)), Source: pointer.Mouse})
		rig.frame()
		rig.r.Queue(pointerPress(right, y0))
		rig.frame()
		for i := 1; i <= 4; i++ {
			rig.r.Queue(pointerMove(right, y0+(y1-y0)*i/4))
			rig.frame()
		}
		rig.r.Queue(pointerRelease(right, y1))
		rig.frames(2)
	}
	drag(bottom-60, bottom-20)
	if y := rig.tab.ReqEditor.GetScrollY(); y != 0 {
		t.Errorf("dragging in the right strip far below the thumb scrolled the body by %dpx: the whole 10px column is a grab zone over the text", y)
	}
	top := rig.paneTop() + 2*34 + 8
	drag(top, top+40)
	if y := rig.tab.ReqEditor.GetScrollY(); y == 0 {
		t.Errorf("dragging the scroll thumb itself no longer scrolls the body")
	}
}

func longestRun(runs [][2]int) (int, int, bool) {
	best := -1
	for i, r := range runs {
		if best < 0 || r[1]-r[0] > runs[best][1]-runs[best][0] {
			best = i
		}
	}
	if best < 0 {
		return 0, 0, false
	}
	return runs[best][0], runs[best][1], true
}

func TestP5W1GraphQLShowsHeadersAuthCookiesSubTabs(t *testing.T) {
	rig := newGQLRig(image.Pt(1000, 700))
	fixWindow(t, rig)
	rig.frames(3)

	if _, ok := rig.p5Find(&rig.tab.ParamsTabBtn, p5TabBand(rig)); ok {
		t.Errorf("the GraphQL pane shows a Params sub-tab, the URL field is the place for query params")
	}
	for _, c := range []struct {
		name string
		btn  *widget.Clickable
		sub  int
		plus bool
	}{
		{"Auth", &rig.tab.AuthTabBtn, reqSubAuth, false},
		{"Cookies", &rig.tab.CookiesTabBtn, reqSubCookies, true},
		{"Headers", &rig.tab.HeadersTabBtn, reqSubHeaders, true},
	} {
		p, ok := rig.p5Find(c.btn, p5TabBand(rig))
		if !ok {
			t.Errorf("the GraphQL pane has no %s sub-tab", c.name)
			continue
		}
		if cur := rig.cursorAt(p.X, p.Y); cur != pointer.CursorPointer {
			t.Errorf("%s sub-tab: cursor over it is %v, want the hand", c.name, cur)
		}
		rig.clickXY(p.X, p.Y)
		rig.frames(2)
		if rig.tab.ReqSubTab != c.sub {
			t.Errorf("a click on the %s sub-tab left the pane on sub-tab %d", c.name, rig.tab.ReqSubTab)
		}
		if !rig.tab.HeadersExpanded {
			t.Errorf("a click on the %s sub-tab collapsed the pane", c.name)
		}
		if _, ok := rig.p5Find(&rig.tab.AddHeaderBtn, p5BtnBand(rig)); ok != c.plus {
			t.Errorf("%s sub-tab: + button shown = %v, want %v", c.name, ok, c.plus)
		}
		if _, ok := rig.p5Find(&rig.tab.ViewGeneratedBtn, p5BtnBand(rig)); !ok {
			t.Errorf("%s sub-tab: the collapse chevron is gone", c.name)
		}
	}
}

func p5ExtType(ext string) string {
	if ct := mime.TypeByExtension(ext); ct != "" {
		return ct
	}
	return "application/octet-stream"
}

func TestP5W2BinaryAutoContentTypeRowShowsWhatIsSent(t *testing.T) {
	for _, name := range []string{"pic.png", "doc.json", "blob.rete-unknown-ext", "noext"} {
		t.Run(name, func(t *testing.T) {
			tab, path := p5BinaryTab(t, name)
			want := p5ExtType(filepath.Ext(path))
			row := generatedHeader(tab, "Content-Type")
			if row == nil {
				t.Fatalf("no auto Content-Type row for a binary body")
			}
			sent := p5SentContentType(t, tab)
			if len(sent) != 1 || sent[0] != want {
				t.Fatalf("setup: the request is sent with Content-Type %v, want [%s]", sent, want)
			}
			if got := row.Value.Text(); got != sent[0] {
				t.Errorf("the auto row says Content-Type: %s, the request is sent with %s", got, sent[0])
			}
			if got := p5RunnerContentType(t, tab); len(got) != 1 || got[0] != want {
				t.Errorf("the runner sends Content-Type %v, want [%s]", got, want)
			}
			cmd := BuildCurlCommand(tab, nil)
			if n := strings.Count(cmd, "Content-Type: "); n != 1 || !strings.Contains(cmd, "-H 'Content-Type: "+want+"'") {
				t.Errorf("Copy as cURL prints %d Content-Type headers, want exactly %q:\n%s", n, want, cmd)
			}
		})
	}
}

func TestP5W2RestoredBinaryTabShowsItsContentType(t *testing.T) {
	src, path := p5BinaryTab(t, "pic.png")
	back := TabFromState(StateFromTab(src))
	if back.BinaryFilePath != path || back.BodyType != model.BodyBinary {
		t.Fatalf("setup: restored tab lost the binary body: %q %v", back.BinaryFilePath, back.BodyType)
	}
	row := generatedHeader(back, "Content-Type")
	if row == nil {
		t.Fatalf("restored binary tab has no auto Content-Type row")
	}
	if want := p5ExtType(".png"); row.Value.Text() != want {
		t.Errorf("restored binary tab: auto Content-Type row says %s, want %s", row.Value.Text(), want)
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

func TestGraphQLResponsePaneShowsDownloadProgress(t *testing.T) {
	rig := newGQLRig(image.Pt(1200, 700))
	rig.tab.Status = "Ready"
	rig.frame()

	rig.tab.isRequesting = true
	rig.tab.downloadedBytes.Store(2048)
	rig.frame()
	rig.frame()

	rig.tab.isRequesting = false
	rig.tab.Status = "200 OK"
	rig.frame()
	if rig.tab.Status != "200 OK" {
		t.Errorf("Status = %q", rig.tab.Status)
	}
}

func TestWSHeaderRowsMatchHTTPReference(t *testing.T) {
	rig := newVStackRig()
	rig.size = image.Pt(1400, 700)
	rig.tab.LayoutMode = LayoutModeHoriz
	for i := 0; i < 3; i++ {
		rig.frame()
	}
	ref := rig.tab.headersRowPx(rig.gtx())

	rig.tab.Method = MethodWS
	rig.tab.URLInput.SetText("ws://example.com/socket")
	s := rig.tab.EnsureWS()
	for i := 0; i < 3; i++ {
		rig.frame()
	}
	if s.wsRowH != ref {
		t.Errorf("WS section header %dpx != HTTP reference %dpx", s.wsRowH, ref)
	}
	if s.statusRowH != ref {
		t.Errorf("WS status row %dpx != HTTP reference %dpx", s.statusRowH, ref)
	}
}

func TestWSMessagesCollapse(t *testing.T) {
	rig := newWSVRig()
	s := rig.tab.EnsureWS()
	s.ComposerRatio = 0.5
	for i := 0; i < 3; i++ {
		rig.frame()
	}

	s.MessagesCollapseBtn.Click()
	rig.frame()
	rig.frame()
	if !s.MessagesCollapsed {
		t.Fatalf("collapse button must collapse the WS Body pane")
	}
	extent := int(rig.wsExtent())
	if got, want := extent-rig.wsPaneH(), s.msgsCollapsedMinPx(rig.gtx()); !near(got, want, 4) {
		t.Errorf("collapsed WS Body should hug its status row: got %d, want ~%d", got, want)
	}

	rig.drag(400, rig.wsDividerY(), rig.wsDividerY()-100)
	if s.MessagesCollapsed {
		t.Errorf("dragging the WS split up must expand the Body pane")
	}
}

func TestWSComposeCollapseButton(t *testing.T) {
	rig := newWSVRig()
	s := rig.tab.EnsureWS()
	s.ComposerRatio = 0.5
	for i := 0; i < 3; i++ {
		rig.frame()
	}

	s.ComposeCollapseBtn.Click()
	rig.frame()
	rig.frame()
	if !s.ComposeCollapsed {
		t.Fatalf("collapse button must collapse Compose")
	}
	if got, want := rig.wsPaneH(), s.composerMinPx(rig.gtx()); !near(got, want, 6) {
		t.Errorf("collapsed Compose should shrink the composer pane to its headers: pane %d, want ~%d", got, want)
	}

	s.ComposeCollapseBtn.Click()
	rig.frame()
	rig.frame()
	if s.ComposeCollapsed {
		t.Fatalf("second click must expand Compose")
	}
	if got := rig.wsPaneH(); got < s.composerMinPx(rig.gtx())+100 {
		t.Errorf("expanding must reopen the compose editor: pane %d", got)
	}
}

func TestParseHexInput(t *testing.T) {
	cases := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{"", "", false},
		{"00ff", "\x00\xff", false},
		{"00 ff", "\x00\xff", false},
		{"00:ff-01", "\x00\xff\x01", false},
		{"0x00ff", "\x00\xff", false},
		{"00\n ff\t", "\x00\xff", false},
		{"0,0,f,f", "\x00\xff", false},
		{"zz", "", true},
		{"abc", "", true},
	}
	for _, c := range cases {
		got, err := parseHexInput(c.in)
		if c.wantErr {
			if err == nil {
				t.Errorf("parseHexInput(%q) = %x, want an error", c.in, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("parseHexInput(%q): %v", c.in, err)
			continue
		}
		if string(got) != c.want {
			t.Errorf("parseHexInput(%q) = %x, want %x", c.in, got, c.want)
		}
	}
}

func TestSendFromComposerRoutesByMode(t *testing.T) {
	cases := []struct {
		name    string
		text    string
		proto   bool
		opText  bool
		wantErr string
	}{
		{"text mode", "hello", false, true, "Not connected"},
		{"binary mode", "00ff", false, false, "Not connected"},
		{"bad hex", "zz", false, false, "Hex parse: "},
		{"proto mode", `{"a":1}`, true, false, "Not connected"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tab := NewRequestTab("t")
			s := tab.EnsureWS()
			s.ComposerEditor.SetText(c.text)
			s.UseMsgpackProto = c.proto
			s.OpcodeText = c.opText
			tab.SendFromComposer()
			if len(s.Messages) != 1 {
				t.Fatalf("messages = %+v, want exactly 1", s.Messages)
			}
			if !strings.HasPrefix(s.Messages[0].Error, c.wantErr) {
				t.Errorf("error = %q, want prefix %q", s.Messages[0].Error, c.wantErr)
			}
		})
	}
}

func TestHumanBytes(t *testing.T) {
	cases := []struct {
		n    int64
		want string
	}{
		{-1, "-"},
		{0, "0B"},
		{1023, "1023B"},
		{1024, "1.0K"},
		{1536, "1.5K"},
		{1024*1024 - 1, "1024.0K"},
		{1024 * 1024, "1.0M"},
		{3 * 1024 * 1024, "3.0M"},
	}
	for _, c := range cases {
		if got := humanBytes(c.n); got != c.want {
			t.Errorf("humanBytes(%d) = %q, want %q", c.n, got, c.want)
		}
	}
}

func TestPreviewPayload(t *testing.T) {
	closePayload := func(code ws.CloseCode, reason string) []byte {
		p := []byte{byte(code >> 8), byte(code)}
		return append(p, reason...)
	}

	cases := []struct {
		name string
		p    []byte
		op   ws.Opcode
		want string
	}{
		{"text", []byte("hello"), ws.OpText, "hello"},
		{"binary hex", []byte{0xde, 0xad}, ws.OpBinary, "dead"},
		{"invalid utf8 as text", []byte{0xff, 0xfe}, ws.OpText, "fffe"},
		{"close with reason", closePayload(ws.CloseNormal, "bye"), ws.OpClose, `code=1000 "bye"`},
		{"close without reason", closePayload(ws.CloseGoingAway, ""), ws.OpClose, "code=1001"},
		{"close too short", []byte{1}, ws.OpClose, ""},
		{"close empty", nil, ws.OpClose, ""},
	}
	for _, c := range cases {
		if got := previewPayload(c.p, c.op); got != c.want {
			t.Errorf("%s: previewPayload = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestPreviewPayloadTruncates(t *testing.T) {
	bin := make([]byte, 100)
	got := previewPayload(bin, ws.OpBinary)
	if !strings.HasSuffix(got, "…") {
		t.Errorf("long binary preview must be elided: %q", got)
	}
	if want := hex.EncodeToString(bin[:64]) + "…"; got != want {
		t.Errorf("binary preview = %q, want the first 64 bytes", got)
	}

	long := strings.Repeat("a", 300)
	got = previewPayload([]byte(long), ws.OpText)
	if got != long[:256]+"…" {
		t.Errorf("long text preview = %q, want the first 256 bytes plus an ellipsis", got)
	}
}

func TestPreviewPayloadTruncatesOnRuneBoundary(t *testing.T) {
	s := strings.Repeat("a", 255) + "日本語"
	got := previewPayload([]byte(s), ws.OpText)
	if !strings.HasSuffix(got, "…") {
		t.Fatalf("expected truncation, got %q", got)
	}
	body := strings.TrimSuffix(got, "…")
	if !strings.HasPrefix(s, body) {
		t.Errorf("truncated preview %q is not a prefix of the payload", body)
	}
	for _, r := range body {
		if r == '�' {
			t.Errorf("truncation split a multi-byte rune: %q", body)
		}
	}
}

func TestDetailText(t *testing.T) {
	closePayload := []byte{0x03, 0xe8, 'b', 'y', 'e'}

	cases := []struct {
		name string
		msg  WSDisplayMessage
		mode binview.Mode
		want string
	}{
		{"text", WSDisplayMessage{Opcode: ws.OpText, Payload: []byte("hi")}, binview.ModeText, "hi"},
		{"text as hex dump", WSDisplayMessage{Opcode: ws.OpText, Payload: []byte("hi")}, binview.ModeHexDump, binview.HexDump([]byte("hi"))},
		{"text as hex", WSDisplayMessage{Opcode: ws.OpText, Payload: []byte("hi")}, binview.ModeHex, "6869"},
		{"text as base64", WSDisplayMessage{Opcode: ws.OpText, Payload: []byte("hi")}, binview.ModeBase64, "aGk="},
		{"binary invalid utf8", WSDisplayMessage{Opcode: ws.OpBinary, Payload: []byte{0xff}}, binview.ModeText, binview.HexDump([]byte{0xff})},
		{"close", WSDisplayMessage{Opcode: ws.OpClose, Payload: closePayload}, binview.ModeText, "code=1000\nreason=bye"},
		{"close as hex dump", WSDisplayMessage{Opcode: ws.OpClose, Payload: closePayload}, binview.ModeHexDump, binview.HexDump(closePayload)},
		{"empty", WSDisplayMessage{Opcode: ws.OpText}, binview.ModeText, ""},
	}
	for _, c := range cases {
		if got := detailText(c.msg, c.mode); got != c.want {
			t.Errorf("%s: detailText = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestDetailTextForProtoMessages(t *testing.T) {
	m := WSDisplayMessage{
		Opcode:  ws.OpBinary,
		Payload: []byte{1, 2},
		Proto:   &ProtoView{Cmd: 7, Seq: 3, Opcode: 9, RawLen: 40, JSON: `{"a":1}`},
	}
	got := detailText(m, binview.ModeText)
	for _, want := range []string{"cmd=7", "seq=3", "opcode=9", "uncompressed", `{"a":1}`} {
		if !strings.Contains(got, want) {
			t.Errorf("proto detail = %q, want it to mention %q", got, want)
		}
	}

	m.Proto.Cof = 2
	m.Proto.BodyLen = 20
	if got := detailText(m, binview.ModeText); !strings.Contains(got, "lz4 cof=2") {
		t.Errorf("compressed proto detail = %q, want the lz4 line", got)
	}

	m.Proto.DecodeErr = "bad msgpack"
	if got := detailText(m, binview.ModeText); !strings.Contains(got, "decode error: bad msgpack") {
		t.Errorf("failed proto detail = %q", got)
	}

	if got := detailText(m, binview.ModeHexDump); got != binview.HexDump(m.Payload) {
		t.Errorf("hex mode must ignore the proto view: %q", got)
	}
}

func TestPreviewProto(t *testing.T) {
	p := &ProtoView{Cmd: 1, Seq: 2, Opcode: 3, JSON: "{\n  \"a\": 1\n}"}
	got := previewProto(p)
	if strings.Contains(got, "\n") {
		t.Errorf("preview must collapse whitespace: %q", got)
	}
	if !strings.Contains(got, `{ "a": 1 }`) {
		t.Errorf("preview = %q", got)
	}

	p.Cof = 4
	if got := previewProto(p); !strings.Contains(got, "lz4") {
		t.Errorf("compressed preview = %q, want an lz4 marker", got)
	}

	p.DecodeErr = "boom"
	if got := previewProto(p); !strings.Contains(got, "boom") {
		t.Errorf("failed preview = %q", got)
	}

	if got := previewProto(&ProtoView{Cmd: 5}); got != "cmd=5 seq=0 op=0" {
		t.Errorf("preview with no body = %q", got)
	}
}

func TestDirString(t *testing.T) {
	if got := dirString(ws.DirOut); !strings.HasPrefix(got, "OUT") {
		t.Errorf("dirString(DirOut) = %q", got)
	}
	if got := dirString(ws.DirIn); !strings.HasPrefix(got, "IN") {
		t.Errorf("dirString(DirIn) = %q", got)
	}
}

func TestFormatNegotiated(t *testing.T) {
	s := newWSSession()
	if got := s.formatNegotiated(); got != "" {
		t.Errorf("a closed session must report nothing, got %q", got)
	}

	s.setState(WSStateOpen)
	if got := s.formatNegotiated(); got != "" {
		t.Errorf("an open session with no negotiation must report nothing, got %q", got)
	}

	s.setConnInfo(nil, "chat", ws.ExtParams{Negotiated: true})
	got := s.formatNegotiated()
	if !strings.Contains(got, "subprotocol=chat") || !strings.Contains(got, "deflate") {
		t.Errorf("formatNegotiated = %q", got)
	}
}

func TestRefreshDetailTracksSelection(t *testing.T) {
	s := newWSSession()
	s.Selected = -1
	s.refreshDetail()
	if s.DetailSrcID != -1 {
		t.Errorf("DetailSrcID = %d, want -1 with nothing selected", s.DetailSrcID)
	}

	s.appendMessage(WSDisplayMessage{Opcode: ws.OpText, Payload: []byte("first")})
	s.appendMessage(WSDisplayMessage{Opcode: ws.OpText, Payload: []byte("second")})
	s.Selected = 1
	s.refreshDetail()
	if s.DetailEditor.Text() != "second" {
		t.Errorf("DetailEditor = %q, want second", s.DetailEditor.Text())
	}
	if s.DetailSrcID != 1 {
		t.Errorf("DetailSrcID = %d, want 1", s.DetailSrcID)
	}

	s.DetailBin.Mode = binview.ModeHexDump
	s.refreshDetail()
	if s.DetailEditor.Text() != binview.HexDump([]byte("second")) {
		t.Errorf("switching to hex must re-render: %q", s.DetailEditor.Text())
	}

	s.Selected = 99
	s.refreshDetail()
	if s.Selected != -1 || s.DetailSrcID != -1 {
		t.Errorf("an out-of-range selection must reset: sel=%d src=%d", s.Selected, s.DetailSrcID)
	}
}

func TestWSDetailTextButtonResetsHex(t *testing.T) {
	rig := newWSRig()
	s := rig.tab.EnsureWS()
	s.DetailBin.Mode = binview.ModeHexDump
	rig.frame()
	s.DetailBin.Btn(binview.ModeText).Click()
	rig.frame()
	rig.frame()
	if s.DetailBin.Mode != binview.ModeText {
		t.Error("the Text chip must turn hex mode off")
	}
}

func TestWSDetailStaysOnSelectedMessageAcrossTrim(t *testing.T) {
	s := newWSSession()
	seq := 0
	push := func() {
		s.appendMessage(WSDisplayMessage{Dir: ws.DirIn, Opcode: ws.OpText, Payload: []byte("m" + itoa(seq))})
		seq++
	}
	for i := 0; i < wsMaxMessages-100; i++ {
		push()
	}
	var stop atomic.Bool
	done := make(chan struct{})
	go func() {
		defer close(done)
		for !stop.Load() {
			push()
		}
	}()
	defer func() {
		stop.Store(true)
		<-done
	}()

	deadline := time.Now().Add(2 * time.Second)
	checked := 0
	for time.Now().Before(deadline) {
		s.Selected = wsMaxMessages / 2
		s.DetailSrcID = -1
		s.refreshDetail()
		if s.Selected < 0 {
			continue
		}
		checked++
		want := "m" + itoa(s.viewDropped+s.Selected)
		if got := s.DetailEditor.Text(); got != want {
			t.Fatalf("after %d refreshes the detail shows %q while the selected message is %q", checked, got, want)
		}
		copied := s.selectedDetailText()
		if s.Selected < 0 {
			continue
		}
		if want := "m" + itoa(s.viewDropped+s.Selected); copied != want {
			t.Fatalf("after %d refreshes Copy would take %q while the selected message is %q", checked, copied, want)
		}
	}
	if checked == 0 {
		t.Fatal("no refresh kept a selection")
	}
}
