package mitm

import (
	"image"
	"strings"
	"testing"

	"rete/internal/ui/theme"

	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/text"
	"github.com/nanorele/gio/unit"
)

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

func TestIsNoiseMatchesExtensionSuffixOnly(t *testing.T) {
	cases := []struct {
		path string
		want bool
	}{
		{"/api/users.json", false},
		{"/v1/data.json", false},
		{"/api/list.jsonp", false},
		{"/graphql.json?q=1", false},
		{"/assets/app.js", true},
		{"/assets/app.js?v=3", true},
		{"/assets/app.js#frag", true},
		{"/style.css", true},
		{"/logo.png", true},
		{"/fonts/x.woff2", true},
		{"/api/jsonify", false},
		{"/csset", false},
		{"/a/.js/b", false},
		{"/", false},
		{"", false},
	}
	for _, c := range cases {
		f := &Flow{Path: c.path}
		if got := isNoise(f); got != c.want {
			t.Errorf("isNoise(%q) = %v, want %v", c.path, got, c.want)
		}
	}
}

func TestAsCurlQuotesSingleQuotes(t *testing.T) {
	f := &Flow{
		Method:     "POST",
		URL:        "https://example.com/a?q=it's",
		ReqHeaders: [][2]string{{"X-Note", "it's here"}},
		ReqBody:    []byte(`{"msg":"it's"}`),
	}
	out := asCurl(f)
	if strings.Contains(out, "'it's") {
		t.Errorf("unescaped single quote leaked into curl output:\n%s", out)
	}
	for _, want := range []string{`'\''`} {
		if !strings.Contains(out, want) {
			t.Errorf("expected escaped quote %q in output:\n%s", want, out)
		}
	}
}

func TestAsCurlPlainValues(t *testing.T) {
	f := &Flow{
		Method:     "GET",
		URL:        "https://example.com/a",
		ReqHeaders: [][2]string{{"Accept", "application/json"}, {"Host", "example.com"}},
	}
	out := asCurl(f)
	if !strings.Contains(out, "curl -X GET 'https://example.com/a'") {
		t.Errorf("unexpected curl line:\n%s", out)
	}
	if strings.Contains(out, "Host:") {
		t.Errorf("host header must be omitted:\n%s", out)
	}
	if !strings.Contains(out, "-H 'Accept: application/json'") {
		t.Errorf("header missing:\n%s", out)
	}
}

func TestAsCurlQuotesMethod(t *testing.T) {
	for _, method := range []string{"X|id", "X`id`", "X&id", "X$(id)", "get"} {
		out := asCurl(&Flow{Method: method, URL: "http://example.com/"})
		want := "curl -X " + shellQuote(method) + " 'http://example.com/'"
		if !strings.HasPrefix(out, want) {
			t.Errorf("method %q must be shell-quoted, got:\n%s", method, out)
		}
	}
	if out := asCurl(&Flow{Method: "PATCH", URL: "http://example.com/"}); !strings.HasPrefix(out, "curl -X PATCH 'http://example.com/'") {
		t.Errorf("a plain upper-case method stays unquoted, got:\n%s", out)
	}
}

func TestAsCurlOmitsTruncatedBody(t *testing.T) {
	f := &Flow{
		Method:  "POST",
		URL:     "http://example.com/upload",
		ReqBody: []byte("prefix"),
		ReqSize: 4096,
	}
	out := asCurl(f)
	if strings.Contains(out, "--data-binary") {
		t.Errorf("a truncated capture must not be offered as the full body:\n%s", out)
	}
	if !strings.Contains(out, "\n# ") || !strings.Contains(out, "6 of 4096 bytes") {
		t.Errorf("expected a truncation note, got:\n%s", out)
	}
}

func TestDirNameAndHighlightColor(t *testing.T) {
	if dirName(true) != "client → server" || dirName(false) != "server → client" {
		t.Error("dirName wrong")
	}
	keys := annotateColorKeys()
	if len(keys) != 6 || keys[0] != "" {
		t.Errorf("annotateColorKeys = %v", keys)
	}
	if highlightColor("").A != 0 {
		t.Error("the empty key must yield a transparent colour")
	}
	if highlightColor("nonsense").A != 0 {
		t.Error("an unknown key must yield a transparent colour")
	}
	for _, k := range keys[1:] {
		if highlightColor(k).A == 0 {
			t.Errorf("colour %q must be opaque", k)
		}
	}
}

func TestIsNoise(t *testing.T) {
	noisy := []string{"/a/app.css", "/x.js", "/img.png", "/f.woff2", "/i.ico"}
	for _, p := range noisy {
		if !isNoise(&Flow{Path: p}) {
			t.Errorf("%q should be noise", p)
		}
	}
	quiet := []string{"/api/users", "/", "", "/graphql"}
	for _, p := range quiet {
		if isNoise(&Flow{Path: p}) {
			t.Errorf("%q should not be noise", p)
		}
	}
}

func TestFilteredFlows_TokenFilters(t *testing.T) {
	rig := newUIRig(t, image.Pt(1200, 700))
	seedFlows(rig.s)

	cases := []struct {
		filter string
		want   int
	}{
		{"", 6},
		{"src:rev", 1},
		{"src:fwd", 5},
		{"status:500", 1},
		{"status:304", 1},
		{"status:101", 1},
		{"mime:.css", 1},
		{"checkout", 1},
		{"example.com", 6},
		{"shop checkout", 1},
		{"shop nomatch", 0},
		{"interesting", 1},
		{"src:rev checkout", 1},
		{"src:rev users", 0},
	}
	for _, c := range cases {
		rig.s.Filter.SetText(c.filter)
		if got := len(rig.s.filteredFlows()); got != c.want {
			t.Errorf("filter %q matched %d flows, want %d", c.filter, got, c.want)
		}
	}
}

func TestFilteredFlows_HideNoise(t *testing.T) {
	rig := newUIRig(t, image.Pt(1200, 700))
	seedFlows(rig.s)
	rig.s.HideNoiseSw.Value = true
	for _, f := range rig.s.filteredFlows() {
		if isNoise(f) {
			t.Errorf("noisy flow %q survived the filter", f.Path)
		}
	}
}

func TestP4N5_HistoryHeaderSortsFromItsWholeHeight(t *testing.T) {
	rig := newUIRig(t, image.Pt(1400, 800))
	rig.pinFont()
	seedFlows(rig.s)
	rig.frames(2)
	hdr := mustLabel(t, rig.labels(), "Method")
	first := mustLabel(t, rig.labels(), "GET")
	id := flowByPath(t, rig.s, "/v1/users?page=2&sort=name").ID
	rowTop, _ := rig.hoverRange(60, hdr.bounds.Min.Y, first.bounds.Min.Y+10, func() bool { w := rig.s.rowLive[id]; return w != nil && w.Click.Hovered() })
	if rowTop < 0 {
		t.Fatal("first row not found")
	}
	x := float32(hdr.bounds.Min.X + 10)
	top, bottom := rig.hoverRange(x, hdr.bounds.Min.Y-20, rowTop+4, func() bool { return rig.s.SortClicks[1].Hovered() })
	if top < 0 {
		t.Fatal("the Method column title is not hoverable")
	}
	if bottom != rowTop-1 {
		t.Errorf("the sortable column title reacts in %d..%d but the header ends at %d: its lower part is dead", top, bottom, rowTop-1)
	}
	lineH := labelLineHeight(rig, 10)
	above := hdr.bounds.Min.Y - top
	below := bottom - (hdr.bounds.Min.Y + lineH)
	if d := above - below; d < -2 || d > 2 {
		t.Errorf("the column title has %dpx of its click area above and %dpx below: the click area is shifted off the header strip", above, below)
	}
	rig.click(x, float32(top+1))
	if rig.s.SortColumn != "Method" {
		t.Errorf("a click at the top edge of the \"Method\" title did not sort (sorted by %q)", rig.s.SortColumn)
	}
	rig.move(x, float32(bottom-1))
	rig.frame()
	if got := rig.r.Cursor(); got != pointer.CursorPointer {
		t.Errorf("cursor %v at the bottom edge of a sortable column title, want the hand", got)
	}
	rig.click(x, float32(bottom-1))
	if rig.s.SortAsc {
		t.Error("a click at the bottom edge of the sorted column title did not flip the order")
	}
}

func TestP5M3_FixedColumnsFollowTheTextSize(t *testing.T) {
	rig := newUIRig(t, image.Pt(1400, 800))
	rig.pinFont()
	th := rig.host.Theme
	bg := theme.Bg
	for _, scale := range []float32{1, 1.3, 1.6, 2} {
		gtx := rig.gtx()
		gtx.Metric = unit.Metric{PxPerDp: 1, PxPerSp: scale}
		gtx.Constraints = layout.Constraints{Max: image.Pt(1<<20, 1<<20)}
		natural := func(w layout.Widget) int {
			m := op.Record(gtx.Ops)
			d := w(gtx)
			m.Stop()
			return d.Size.X
		}
		cols := []struct {
			name string
			col  int
			w    layout.Widget
		}{
			{"#", 0, textCell(th, "2000", text.Start, bg, false)},
			{"Method", 1, methodCell(th, "OPTIONS", bg)},
			{"Src", 3, srcCell(th, &Flow{Src: SrcReverse}, bg)},
			{"Status", 4, statusCell(th, &Flow{StatusCode: 503}, bg)},
			{"Size", 5, textCell(th, humanSize(1023*1024), text.End, bg, true)},
			{"Time", 6, textCell(th, "999ms", text.End, bg, true)},
		}
		for _, c := range cols {
			if need, have := natural(c.w), colPx(gtx, histColWidth(c.col)); need > have {
				t.Errorf("text scale %.1f: history column %q is %dpx wide but its content needs %dpx: the text is cut", scale, c.name, have, need)
			}
		}
		ws := []struct {
			name string
			col  int
			txt  string
		}{{"Dir", 0, "▶ c→s"}, {"Type", 1, "binary"}, {"Len", 3, "65535"}, {"Time", 4, "15:04:05.000"}}
		for _, c := range ws {
			need := natural(textCell(th, c.txt, text.Start, bg, true))
			if have := colPx(gtx, wsColWidths[c.col]); need > have {
				t.Errorf("text scale %.1f: websocket column %q is %dpx wide but %q needs %dpx: the text is cut", scale, c.name, have, c.txt, need)
			}
		}
	}
}
