package mitm

import (
	"image"
	"strings"
	"testing"
	"unicode/utf8"
)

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

func TestWSPreviewIsBounded(t *testing.T) {
	payload := []byte(strings.Repeat("ab\n", 1<<16))
	got := wsPreview(payload)
	if n := utf8.RuneCountInString(got); n != wsPreviewRunes {
		t.Fatalf("preview is %d runes, want %d", n, wsPreviewRunes)
	}
	if strings.Contains(got, "\n") {
		t.Fatal("preview must fold newlines into spaces")
	}
	if got := wsPreview([]byte("привет мир")); got != "привет мир" {
		t.Fatalf("short multibyte preview = %q", got)
	}
}

func TestWSMatchesKeepsFilterSemantics(t *testing.T) {
	m := &WSMessage{URL: "wss://Example.com/socket", Opcode: 0x1, Payload: []byte("Hello WORLD")}
	oldMatch := func(q string) bool {
		hay := strings.ToLower(m.URL + " " + string(m.Payload) + " " + WSOpcodeName(m.Opcode))
		return strings.Contains(hay, q)
	}
	for _, q := range []string{
		"", "example", "socket", "world", "hello world", "text",
		"socket hello", "d text", "missing", "привет",
	} {
		if got, want := wsMatches(m, q), oldMatch(q); got != want {
			t.Errorf("wsMatches(%q) = %v, want %v", q, got, want)
		}
	}
}

func TestP16_RightClickOpensWSRowMenu(t *testing.T) {
	rig := newUIRig(t, image.Pt(1400, 800))
	rig.pinFont()
	seedFlows(rig.s)
	rig.s.View = ViewWebSockets
	rig.frames(2)
	row := mustLabel(t, rig.labels(), `{"frame":1}`)
	rig.rightClick(float32(row.bounds.Min.X+30), float32(row.bounds.Min.Y+6))
	if _, ok := findLabel(rig.labels(), "Copy message"); !ok {
		t.Fatal("right-click on a WebSocket row opened no menu")
	}
}

func TestL17_WSDetailScrollResetsWhenAnotherMessageIsSelected(t *testing.T) {
	rig := newUIRig(t, image.Pt(1400, 800))
	rig.pinFont()
	long := strings.Repeat("line of text\n", 200)
	rig.s.Proxy.WS.Add(&WSMessage{URL: "wss://x/y", Opcode: 1, Payload: []byte(long)})
	rig.s.Proxy.WS.Add(&WSMessage{URL: "wss://x/y", Opcode: 1, Payload: []byte(long)})
	msgs := rig.s.Proxy.WS.Snapshot()
	rig.s.View = ViewWebSockets
	rig.s.WSSelected = msgs[0].ID
	rig.frames(2)
	rig.s.BodyList.Position.First = 50
	rig.s.BodyList.Position.BeforeEnd = true
	rig.frames(2)
	if rig.s.BodyList.Position.First != 50 {
		t.Fatalf("precondition: detail list at row %d", rig.s.BodyList.Position.First)
	}
	rig.s.WSSelected = msgs[1].ID
	rig.frames(2)
	if got := rig.s.BodyList.Position.First; got != 0 {
		t.Errorf("selecting another message left its text scrolled to line %d", got)
	}
}
