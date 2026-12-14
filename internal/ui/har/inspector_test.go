package har

import (
	"image"
	"image/color"
	"strings"
	"testing"
	"time"

	"rete/internal/ui/theme"

	"github.com/nanorele/gio/io/input"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget/material"
)

func textWidth(th *material.Theme, size unit.Sp, txt string) int {
	gtx := layout.Context{Ops: new(op.Ops), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Constraints{Max: image.Pt(1<<20, 1<<20)}}
	return material.Label(th, size, txt).Layout(gtx).Size.X
}

const harRunDoc = `{
  "log": {
    "version": "1.2",
    "entries": [
      {"request": {"method": "POST", "url": "https://api.example.com/v1/users?q=1",
        "headers": [{"name":"Content-Type","value":"application/json"},{"name":":authority","value":"api.example.com"},{"name":"Content-Length","value":"9"}],
        "postData": {"mimeType":"application/json","text":"{\"a\":1}"}},
        "response": {"status": 200, "content": {"mimeType":"application/json","text":"{}"}}},
      {"request": {"method": "GET", "url": "https://example.com/socket",
        "headers": [{"name":"Upgrade","value":"websocket"}]},
        "response": {"status": 101},
        "_webSocketMessages": [
          {"type":"send","time":1,"opcode":1,"data":"{\"hi\":1}"},
          {"type":"receive","time":2,"opcode":1,"data":"pong"}
        ]}
    ]
  }
}`

func TestHarWSText(t *testing.T) {
	st := &Section{}
	st.Ensure()
	st.ApplyLoad([]byte(harRunDoc), "x.har", nil)
	e := &st.Doc.Entries[1]

	out := string(wsText(e, false))
	if !strings.Contains(out, "→ send") || !strings.Contains(out, "← receive") {
		t.Errorf("ws transcript missing direction markers:\n%s", out)
	}
	if !strings.Contains(out, `{"hi":1}`) || !strings.Contains(out, "pong") {
		t.Errorf("ws transcript missing payloads:\n%s", out)
	}

	pretty := string(wsText(e, true))
	if !strings.Contains(pretty, "\"hi\": 1") {
		t.Errorf("pretty ws transcript should indent JSON:\n%s", pretty)
	}

	empty := wsText(&st.Doc.Entries[0], false)
	if !strings.Contains(string(empty), "No WebSocket frames") {
		t.Errorf("expected placeholder, got %q", empty)
	}
}

func TestHarDisplayMethod(t *testing.T) {
	st := &Section{}
	st.Ensure()
	st.ApplyLoad([]byte(harRunDoc), "x.har", nil)
	if got := displayMethod(&st.Doc.Entries[0]); got != "POST" {
		t.Errorf("http method display = %q", got)
	}
	if got := displayMethod(&st.Doc.Entries[1]); got != "WS" {
		t.Errorf("ws method display = %q, want WS", got)
	}
}

func TestLayout_InspectorVariants(t *testing.T) {
	cases := []struct {
		name    string
		selReq  int
		inspTab int
		pretty  bool
	}{
		{"request-tab", 0, 0, false},
		{"response-tab", 0, 1, false},
		{"response-pretty", 0, 1, true},
		{"error-status", 1, 1, false},
		{"binary-body", 2, 1, false},
		{"websocket", 3, 1, false},
		{"websocket-pretty", 3, 1, true},
		{"no-response", 4, 1, false},
		{"no-request-body", 4, 0, false},
		{"unselected", -1, 0, false},
		{"out-of-range", 999, 0, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rig := newRig(t, harBigDoc, image.Pt(1200, 700))
			rig.s.TopTab = TabRequests
			rig.s.SelReq = tc.selReq
			rig.s.InspTab = tc.inspTab
			rig.s.Pretty = tc.pretty
			if d := rig.frames(2); d.Size.Y <= 0 {
				t.Fatal("inspector produced no dimensions")
			}
		})
	}
}

func TestLayout_BodyScrollbarDrag(t *testing.T) {
	rig := newRig(t, harBigDoc, image.Pt(1200, 700))
	rig.s.TopTab = TabRequests
	rig.s.SelReq = 0
	rig.s.InspTab = 1
	rig.frames(3)

	x := float32(rig.sz.X - 4)
	for y := float32(400); y < 660; y += 10 {
		rig.press(x, y)
		rig.move(x, y+40)
		rig.release(x, y+40)
	}
	if d := rig.frames(2); d.Size.Y <= 0 {
		t.Fatal("layout broke after scrollbar drag")
	}
}

func TestLayout_InspectorTabButtonHandlers(t *testing.T) {
	rig := newRig(t, harBigDoc, image.Pt(1200, 700))
	rig.s.TopTab = TabRequests
	rig.s.SelReq = 0
	rig.frames(2)

	rig.s.InspTabResp.Click()
	rig.frame()
	if rig.s.InspTab != 1 {
		t.Errorf("InspTab = %d, want 1 after clicking Response", rig.s.InspTab)
	}
	rig.s.InspTabReq.Click()
	rig.frame()
	if rig.s.InspTab != 0 {
		t.Errorf("InspTab = %d, want 0 after clicking Request", rig.s.InspTab)
	}
}

func TestLayout_LargeBodyScrollbarAndDrag(t *testing.T) {
	body := strings.Repeat("line of response text\\n", 400)
	doc := `{"log":{"version":"1.2","entries":[
      {"request":{"method":"GET","url":"https://x/big"},
       "response":{"status":200,"content":{"mimeType":"text/plain","text":"` + body + `"}}}
    ]}}`
	rig := newRig(t, doc, image.Pt(1200, 700))
	rig.s.TopTab = TabRequests
	rig.s.SelReq = 0
	rig.s.InspTab = 1
	rig.frames(3)

	before := rig.s.ReqViewer.GetScrollY()
	x := float32(rig.sz.X - 5)
	dragged := false
	for y := float32(360); y < 690 && !dragged; y += 6 {
		rig.press(x, y)
		rig.move(x, y+120)
		rig.release(x, y+120)
		if rig.s.ReqViewer.GetScrollY() != before {
			dragged = true
		}
	}
	if !dragged {
		t.Error("dragging the body scrollbar never changed the scroll position")
	}
	if rig.s.ReqViewer.GetScrollY() < 0 {
		t.Errorf("scroll position went negative: %d", rig.s.ReqViewer.GetScrollY())
	}
	if d := rig.frames(2); d.Size.Y <= 0 {
		t.Fatal("layout broke after the scrollbar drag")
	}
}

func TestLayout_RunSelectedWithoutHostCallback(t *testing.T) {
	rig := newRig(t, harBigDoc, image.Pt(1200, 700))
	rig.frames(2)
	rig.host.RunEntry = nil
	rig.s.SelReq = 0
	rig.s.runSelected()
}

func TestStatusText_Table(t *testing.T) {
	rig := newRig(t, harBigDoc, image.Pt(800, 600))
	cases := []struct {
		idx  int
		want string
	}{
		{0, "201 Created"},
		{1, "404 Not Found"},
		{2, "500"},
		{4, "(no response)"},
	}
	for _, c := range cases {
		if got := statusText(&rig.s.Doc.Entries[c.idx]); got != c.want {
			t.Errorf("statusText(entry %d) = %q, want %q", c.idx, got, c.want)
		}
	}
}

func TestDisplayMethod_Table(t *testing.T) {
	rig := newRig(t, harBigDoc, image.Pt(800, 600))
	cases := map[int]string{0: "POST", 1: "GET", 3: "WS", 4: "DELETE"}
	for idx, want := range cases {
		if got := displayMethod(&rig.s.Doc.Entries[idx]); got != want {
			t.Errorf("displayMethod(entry %d) = %q, want %q", idx, got, want)
		}
	}
}

func TestWSText_BinaryAndSeparators(t *testing.T) {
	rig := newRig(t, harBigDoc, image.Pt(800, 600))
	out := string(wsText(&rig.s.Doc.Entries[3], false))

	if !strings.Contains(out, "→ send") || !strings.Contains(out, "← receive") {
		t.Errorf("missing direction markers:\n%s", out)
	}
	if !strings.Contains(out, "[binary]") || !strings.Contains(out, "00000000  00 01 02 03 04 05") || !strings.Contains(out, "|......|") {
		t.Errorf("binary frame not hex-dumped:\n%s", out)
	}
	if strings.Contains(out, "\n\n\n") {
		t.Errorf("hex-dumped frame must not open a double blank line:\n%q", out)
	}
	if !strings.Contains(out, "[text]") || !strings.Contains(out, "plain") {
		t.Errorf("text frame missing:\n%s", out)
	}
	if strings.HasSuffix(out, "\n\n") {
		t.Errorf("no blank separator expected after the last frame:\n%q", out)
	}

	pretty := string(wsText(&rig.s.Doc.Entries[3], true))
	if !strings.Contains(pretty, "\"op\": 1") {
		t.Errorf("pretty mode must indent JSON frames:\n%s", pretty)
	}
}

func TestRespBody_DecodeFallback(t *testing.T) {
	const badBase64 = `{"log":{"version":"1.2","entries":[
      {"request":{"method":"GET","url":"https://x/bad"},
       "response":{"status":200,"content":{"mimeType":"image/png","encoding":"base64","text":"!!!not-base64!!!"}}}
    ]}}`
	rig := newRig(t, badBase64, image.Pt(800, 600))
	got := string(respBody(&rig.s.Doc.Entries[0]))
	if got != "!!!not-base64!!!" {
		t.Errorf("undecodable body must fall back to the raw text, got %q", got)
	}

	rig2 := newRig(t, harBigDoc, image.Pt(800, 600))
	if got := string(respBody(&rig2.s.Doc.Entries[0])); got != `{"id":7,"ok":true}` {
		t.Errorf("plain body = %q", got)
	}
}

func TestCopySelectedReqBodyNilDoc(t *testing.T) {
	var s Section
	var r input.Router
	gtx := testGtx(&r, image.Pt(800, 600), time.Unix(1700000000, 0))
	for _, sel := range []int{-1, 0, 5} {
		s.Doc = nil
		s.SelReq = sel
		s.copySelectedReqBody(gtx)
	}
}

func TestRunSelectedNilDoc(t *testing.T) {
	var s Section
	for _, sel := range []int{-1, 0, 5} {
		s.Doc = nil
		s.SelReq = sel
		s.runSelected()
	}
}

func TestHARInspector_BinaryBodyShowsHexWithModes(t *testing.T) {
	rig := newRig(t, harBigDoc, image.Pt(1100, 700))
	rig.s.TopTab = TabRequests
	rig.s.SelReq = 2
	rig.s.InspTab = 1
	rig.frames(3)

	text := rig.s.ReqViewer.Text()
	if !strings.HasPrefix(text, "00000000  00 01 02 03 04 05 06 07  08 09 00 00 00 00") {
		t.Fatalf("binary response must render as a hex dump, got %q", text)
	}

	gtx := testGtx(&rig.r, rig.sz, rig.now)
	rig.s.HandleSearchShortcut(gtx)
	if !rig.s.BodySearch.Open {
		t.Error("Ctrl+F must work over the hex dump")
	}
	rig.s.BodySearch.Editor.SetText("08 09")
	rig.frames(3)
	if got := rig.s.ReqViewer.SelectedText(); got != "08 09" {
		t.Errorf("search over the hex dump landed on %q", got)
	}

	rig.s.BodyBin.Btn(2).Click()
	rig.frames(3)
	if got := rig.s.ReqViewer.Text(); got != "AAECAwQFBgcICQAAAAA=" {
		t.Errorf("Base64 chip must re-render the body, got %q", got)
	}
	rig.s.BodyBin.Btn(1).Click()
	rig.frames(3)
	if got := rig.s.ReqViewer.Text(); got != "0001020304050607080900000000" {
		t.Errorf("Hex chip must re-render the body, got %q", got)
	}
}

const harLongMimeDoc = `{"log":{"version":"1.2","entries":[
  {"request":{"method":"POST","url":"https://x.example.com/a","headers":[],
     "postData":{"mimeType":"application/vnd.example.very-long-vendor-specific-type+json","text":"{\"a\":1}"}},
   "response":{"status":200,"headers":[],"content":{"mimeType":"application/vnd.example.very-long-vendor-specific-type+json","text":"{\"b\":2}"}}},
  {"request":{"method":"GET","url":"https://x.example.com/empty","headers":[]},
   "response":{"status":200,"headers":[],"content":{"mimeType":"image/png","encoding":"base64","text":"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg=="}}}
]}}`

func TestB3_BodyHeaderKeepsPrettyAndCopy(t *testing.T) {
	const w = 526
	rig := newRig(t, harLongMimeDoc, image.Pt(w, 600))
	rig.s.TopTab = TabRequests
	rig.s.SelReq = 0
	rig.s.InspTab = 0
	rig.s.SplitRatio = 0.9
	rig.frames(3)
	ls := rig.labels()
	for _, name := range []string{"Pretty", "Copy"} {
		l := mustLabel(t, ls, name)
		need := textWidth(rig.host.Theme, unit.Sp(12), name)
		if l.bounds.Dx() < need || l.bounds.Min.X+need > w {
			t.Errorf("%s is pushed out of a 280px inspector by the body title: %dpx at x=%d, needs %dpx of %d", name, l.bounds.Dx(), l.bounds.Min.X, need, w)
		}
	}
}

func TestP4X1_StatusTextColoursAreReadable(t *testing.T) {
	seen := map[color.NRGBA]int{}
	for _, code := range []int{0, 101, 200, 204, 301, 304, 404, 418, 500, 503} {
		c := statusColor(code)
		if c.A != 255 {
			t.Errorf("status %d is drawn with the translucent colour %v (alpha %d): the text is nearly invisible on the dark background", code, c, c.A)
		}
		if code >= 200 && code < 300 || code >= 400 {
			if c == theme.FgMuted {
				t.Errorf("status %d is drawn in the muted text colour, indistinguishable from \"no response\"", code)
			}
		}
		seen[c] = code / 100
	}
	if statusColor(200) == statusColor(404) || statusColor(404) == statusColor(500) || statusColor(200) == statusColor(500) || statusColor(301) == statusColor(200) {
		t.Errorf("status classes share a colour: 2xx %v 3xx %v 4xx %v 5xx %v", statusColor(200), statusColor(301), statusColor(404), statusColor(500))
	}
	if statusColor(0) != theme.FgMuted || statusColor(101) != theme.FgMuted {
		t.Errorf("no-response / 1xx must stay muted: %v %v", statusColor(0), statusColor(101))
	}
	for _, fill := range []color.NRGBA{theme.VarFound, theme.VarMissing, theme.AccentDim, theme.Selection} {
		if _, bad := seen[fill]; bad {
			t.Errorf("a status text uses the translucent fill colour %v", fill)
		}
	}
}

func TestP5M2_TrimKeepsTheInspectorAndScrollOfTheSurvivingSelection(t *testing.T) {
	rig := newLiveRig(60)
	rig.s.SelReq = 37
	rig.s.InspTab = 1
	rig.frame()
	rig.s.ReqList.Position.First = 30
	rig.s.ReqList.Position.Offset = 0
	rig.s.ReqList.Position.BeforeEnd = true
	rig.frame()
	rig.frame()
	if got := rig.s.ReqViewer.Text(); got != `{"i":37}` {
		t.Fatalf("precondition: viewer shows %q", got)
	}
	gen := rig.s.ReqViewer.TextGen()
	first := rig.s.ReqList.Position.First

	rig.doc.Entries = append(rig.doc.Entries[:0:0], rig.doc.Entries[3:]...)
	rig.s.SyncLive(rig.doc, true, 3, nil)
	rig.frame()
	rig.frame()
	if rig.s.SelReq != 34 {
		t.Fatalf("selection after a trim of 3 = %d, want 34", rig.s.SelReq)
	}
	if got := rig.s.ReqViewer.Text(); got != `{"i":37}` {
		t.Errorf("after the trim the inspector shows %q, want the body of the request that stayed selected", got)
	}
	if rig.s.ReqViewer.TextGen() != gen {
		t.Error("trimming old requests reloaded the body of the selected request: its scroll position, text selection and search are lost on every trim")
	}
	if got := rig.s.ReqList.Position.First; got != first-3 {
		t.Errorf("after 3 requests were trimmed the list shows row %d first, want %d: the list jumped away from the rows the user was reading", got, first-3)
	}

	rig.doc.Entries = append(rig.doc.Entries[:0:0], rig.doc.Entries[2:]...)
	rig.doc.Entries[32].Response.Content.Text = `{"late":true}`
	rig.s.SyncLive(rig.doc, true, 2, nil)
	rig.frame()
	rig.frame()
	if got := rig.s.ReqViewer.Text(); got != `{"late":true}` {
		t.Errorf("a response that arrived together with a trim is not shown: viewer has %q", got)
	}

	rig.s.SyncLive(rig.doc, true, -1, nil)
	rig.frame()
	if rig.s.SelReq != -1 {
		t.Errorf("a reloaded journal kept selection %d", rig.s.SelReq)
	}
}
