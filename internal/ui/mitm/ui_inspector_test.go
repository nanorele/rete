package mitm

import (
	"image"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/nanorele/gio/font"
	"github.com/nanorele/gio/font/gofont"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/text"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget/material"
)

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

func TestSplitPaneLinesPreservesContent(t *testing.T) {
	cases := []string{
		"short\nlines\nhere",
		strings.Repeat("x", paneLineChunk*3+7),
		strings.Repeat("привет", paneLineChunk),
		"head\n" + strings.Repeat("y", paneLineChunk+1) + "\ntail",
	}
	for _, txt := range cases {
		lines := splitPaneLines(txt)
		for i, ln := range lines {
			if len(ln) > paneLineChunk {
				t.Fatalf("line %d is %d bytes, over the %d chunk", i, len(ln), paneLineChunk)
			}
			if !utf8.ValidString(ln) {
				t.Fatalf("line %d split mid-rune", i)
			}
		}
		var b strings.Builder
		for i, ln := range strings.Split(txt, "\n") {
			if i > 0 {
				b.WriteString("\n")
			}
			b.WriteString(ln)
		}
		if joinPaneLines(lines, txt) != b.String() {
			t.Fatalf("chunking lost content for a %d byte input", len(txt))
		}
	}
}

func joinPaneLines(lines []string, orig string) string {
	want := strings.Split(orig, "\n")
	var b strings.Builder
	li := 0
	for i, w := range want {
		if i > 0 {
			b.WriteString("\n")
		}
		n := 0
		for n < len(w) && li < len(lines) {
			b.WriteString(lines[li])
			n += len(lines[li])
			li++
		}
		if len(w) == 0 && li < len(lines) && lines[li] == "" {
			li++
		}
	}
	return b.String()
}

func TestTunnelStatusText(t *testing.T) {
	if got := tunnelStatusText(&Flow{}); got != "…" {
		t.Errorf("empty: got %q", got)
	}
	if got := tunnelStatusText(&Flow{Status: "200 OK"}); got != "200 OK" {
		t.Errorf("status only: got %q", got)
	}
	got := tunnelStatusText(&Flow{Status: "200 OK", Error: "boom"})
	if !strings.Contains(got, "200 OK") || !strings.Contains(got, "boom") {
		t.Errorf("status+err: got %q", got)
	}
}

func TestUILayout_InspectorTabsAndModes(t *testing.T) {
	rig := newUIRig(t, image.Pt(1400, 800))
	seedFlows(rig.s)
	rig.frames(2)
	flows := rig.s.Store.Snapshot()

	for _, f := range flows {
		for actTab := 0; actTab < 2; actTab++ {
			for mode := 0; mode < 4; mode++ {
				for sec := 0; sec < 4; sec++ {
					rig.s.Selected = f.ID
					rig.s.ActTab = actTab
					rig.s.RenderMode = mode
					rig.s.SecTab = sec
					if d := rig.frames(1); d.Size.Y <= 0 {
						t.Fatalf("flow %d tab %d mode %d sec %d produced no dimensions", f.ID, actTab, mode, sec)
					}
				}
			}
		}
	}
}

func TestUILayout_InspectorCollapsed(t *testing.T) {
	rig := newUIRig(t, image.Pt(1400, 800))
	seedFlows(rig.s)
	rig.s.InspectorCollapsed = true
	if d := rig.frames(2); d.Size.Y <= 0 {
		t.Fatal("collapsed inspector produced no dimensions")
	}
	rig.s.InspectorToggle.Click()
	rig.frames(2)
	if rig.s.InspectorCollapsed {
		t.Error("toggle must expand the inspector")
	}
	rig.s.InspectorToggle.Click()
	rig.frames(2)
	if !rig.s.InspectorCollapsed {
		t.Error("toggle must collapse the inspector again")
	}
}

func TestParseParams(t *testing.T) {
	f := &Flow{
		Path:       "/search?q=go&page=2",
		ReqHeaders: [][2]string{{"Content-Type", "application/x-www-form-urlencoded"}},
		ReqBody:    []byte("extra=1"),
	}
	got := parseParams(f)
	keys := map[string]string{}
	for _, kv := range got {
		keys[kv[0]] = kv[1]
	}
	if keys["q"] != "go" || keys["page"] != "2" {
		t.Errorf("query params missing: %+v", got)
	}
	if keys["(body) extra"] != "1" {
		t.Errorf("form body params missing: %+v", got)
	}

	if got := parseParams(&Flow{Path: "/no-query"}); len(got) != 0 {
		t.Errorf("a path with no query must yield nothing, got %+v", got)
	}
	if got := parseParams(&Flow{Path: "/x", ReqBody: []byte("a=1")}); len(got) != 0 {
		t.Errorf("a body without a form content-type must be ignored, got %+v", got)
	}
}

func TestParseCookies(t *testing.T) {
	req := parseCookies([][2]string{{"Cookie", "sid=abc; theme=dark; broken"}}, false)
	if len(req) != 2 || req[0][0] != "sid" || req[1][1] != "dark" {
		t.Errorf("request cookies = %+v", req)
	}
	resp := parseCookies([][2]string{
		{"Set-Cookie", "sid=xyz; Path=/; HttpOnly"},
		{"Set-Cookie", "other=2"},
	}, true)
	if len(resp) != 2 || resp[0][0] != "sid" || resp[0][1] != "xyz" || resp[1][1] != "2" {
		t.Errorf("response cookies = %+v", resp)
	}
	if got := parseCookies([][2]string{{"Cookie", "a=1"}}, true); len(got) != 0 {
		t.Error("Cookie headers must be ignored in response mode")
	}
	if got := parseCookies(nil, false); len(got) != 0 {
		t.Errorf("nil headers = %+v", got)
	}
}

func TestHexDump(t *testing.T) {
	got := hexDump([]byte("AB\x00"))
	if !strings.HasPrefix(got, "00000000  41 42 00 ") {
		t.Errorf("hex bytes wrong: %q", got)
	}
	if !strings.Contains(got, "|AB.|") {
		t.Errorf("ascii gutter wrong: %q", got)
	}
	if !strings.HasSuffix(got, "\n") {
		t.Errorf("must end with a newline: %q", got)
	}
	if hexDump(nil) != "" {
		t.Error("empty input must produce empty output")
	}

	long := hexDump(make([]byte, 40*1024))
	lines := strings.Count(long, "\n")
	if lines != 32*1024/16 {
		t.Errorf("hexDump must truncate at 32K: %d lines", lines)
	}
}

func TestStripHTML(t *testing.T) {
	cases := map[string]string{
		"<html><body>Hello <b>world</b></body></html>": "Hello  world",
		"plain":            "plain",
		"":                 "",
		"<p>a</p><p>b</p>": "a  b",
		"<style>b{color:red}</style><h1>Hi</h1><script>var a = 1;</script>": "Hi",
		"<SCRIPT type=\"x\">if (a<b) {}</SCRIPT>ok":                         "ok",
		"a<!-- <b>hidden</b> -->b":                                          "ab",
		"<styles>kept</styles>":                                             "kept",
		"<p>tail<script>never closed":                                       "tail",
		"İ<STYLE>x</STYLE>İ<script >y</script>z":                            "İ İ z",
		"x <unclosed": "x",
	}
	for in, want := range cases {
		if got := stripHTML(in); got != want {
			t.Errorf("stripHTML(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestUIEvents_InspectorTabsAndModeButtons(t *testing.T) {
	rig := newUIRig(t, image.Pt(1400, 800))
	seedFlows(rig.s)
	rig.s.Selected = rig.s.Store.Snapshot()[0].ID
	rig.frames(2)

	rig.s.TabResp.Click()
	rig.frames(2)
	if rig.s.ActTab != 1 {
		t.Errorf("ActTab = %d, want 1", rig.s.ActTab)
	}
	rig.s.TabReq.Click()
	rig.frames(2)
	if rig.s.ActTab != 0 {
		t.Errorf("ActTab = %d, want 0", rig.s.ActTab)
	}

	modes := []struct {
		click func()
		want  int
	}{
		{func() { rig.s.ViewPretty.Click() }, 1},
		{func() { rig.s.ViewHex.Click() }, 2},
		{func() { rig.s.ViewRender.Click() }, 3},
		{func() { rig.s.ViewRaw.Click() }, 0},
	}
	for _, m := range modes {
		m.click()
		rig.frames(2)
		if rig.s.RenderMode != m.want {
			t.Errorf("RenderMode = %d, want %d", rig.s.RenderMode, m.want)
		}
	}

	secs := []struct {
		click func()
		want  int
	}{
		{func() { rig.s.SecBody.Click() }, 1},
		{func() { rig.s.SecParams.Click() }, 2},
		{func() { rig.s.SecCookies.Click() }, 3},
		{func() { rig.s.SecHeaders.Click() }, 0},
	}
	for _, m := range secs {
		m.click()
		rig.frames(2)
		if rig.s.SecTab != m.want {
			t.Errorf("SecTab = %d, want %d", rig.s.SecTab, m.want)
		}
	}
}

func TestInspector_BinaryBodyShowsHexWithModes(t *testing.T) {
	rig := newSearchRig(t)
	png := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")
	id := addFlow(rig, "/logo.png", "image/png", png, time.Second)
	rig.s.Selected = id
	rig.frames(3)

	if got := rig.s.BodyViewer.Text(); !strings.HasPrefix(got, "00000000  89 50 4e 47 0d 0a 1a 0a  00 00 00 0d 49 48 44 52  |.PNG........IHDR|") {
		t.Fatalf("binary body must render as a hex dump in the Body pane, got %q", got)
	}
	rig.s.BodyBin.Btn(2).Click()
	rig.frames(3)
	if got := rig.s.BodyViewer.Text(); got != "iVBORw0KGgoAAAANSUhEUg==" {
		t.Errorf("Base64 chip must re-render the body, got %q", got)
	}

	rig.s.RenderMode = 0
	rig.frames(3)
	if got := rig.s.BodyViewer.Text(); !strings.Contains(got, "00000000  89 50 4e 47") || strings.Contains(got, "\x89PNG") {
		t.Errorf("Raw pane must hex-dump a binary body instead of pasting its bytes, got %q", got)
	}
}

func newSearchRig(t *testing.T) *uiRig {
	t.Helper()
	rig := newUIRig(t, image.Pt(1200, 800))
	rig.host.Theme.Shaper = text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection()))

	base := time.Unix(1700000000, 0)
	rig.s.Store.Add(&Flow{
		Kind: FlowHTTP, Method: "GET", Host: "api.example.com", Path: "/big.json",
		URL: "https://api.example.com/big.json", Version: "HTTP/1.1",
		ReqHeaders: [][2]string{{"Accept", "*/*"}},
		Status:     "200 OK", StatusCode: 200,
		RespHeaders: [][2]string{{"Content-Type", "application/json"}},
		RespBody:    bigJSONBody(400),
		Started:     base, Ended: base.Add(time.Millisecond),
	})
	rig.s.Selected = rig.s.Store.Snapshot()[0].ID
	rig.s.ActTab = 1
	rig.s.RenderMode = 1
	rig.s.SecTab = 1
	rig.frames(3)
	return rig
}

func TestInspectorSearch_RevealsDeepMatch(t *testing.T) {
	rig := newSearchRig(t)
	openSearch(t, rig, "MARKER-0350")

	v := rig.s.BodyViewer
	if got := v.SelectedText(); got != "MARKER-0350" {
		t.Fatalf("search landed on %q", got)
	}
	if v.GetScrollY() <= 0 {
		t.Errorf("a match 350 entries down must scroll the viewer, scrollY = %d", v.GetScrollY())
	}
	if y, ok := v.RevealScreenY(); !ok || y < 0 || y >= rig.sz.Y {
		t.Errorf("match revealed at row %d, outside the pane", y)
	}
}

func TestInspectorSearch_FollowsRawAndHexPanes(t *testing.T) {
	for _, tc := range []struct {
		name  string
		mode  int
		query string
	}{
		{"raw", 0, "MARKER-0200"},
		{"hex", 2, "4d 41 52"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig := newSearchRig(t)
			rig.s.RenderMode = tc.mode
			rig.frames(3)

			openSearch(t, rig, tc.query)
			if got := rig.s.BodyViewer.SelectedText(); !strings.EqualFold(got, tc.query) {
				t.Errorf("%s pane search landed on %q, want %q", tc.name, got, tc.query)
			}
		})
	}
}

func TestInspectorSearch_InertOnRowPanes(t *testing.T) {
	rig := newSearchRig(t)
	for _, sec := range []int{0, 2, 3} {
		rig.s.SecTab = sec
		rig.frames(2)
		rig.s.HandleSearchShortcut(rig.gtx())
		if rig.s.BodySearch.Open {
			t.Errorf("SecTab %d has no searchable text, but Ctrl+F opened the panel", sec)
			rig.s.BodySearch.Close(rig.s.BodyViewer)
		}
	}
}

func pngFlow(rig *uiRig) uint64 {
	f := rig.s.Store.Add(&Flow{
		Kind: FlowHTTP, Method: "GET", Host: "img.example.com", Path: "/image/png", URL: "https://img.example.com/image/png",
		Version: "HTTP/1.1", Status: "200 OK", StatusCode: 200,
		RespHeaders: [][2]string{{"Content-Type", "image/png"}},
		RespBody:    []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 13, 'I', 'H', 'D', 'R', 0xff, 0xfe},
		Started:     time.Unix(1700000000, 0), Ended: time.Unix(1700000001, 0),
	})
	return f.ID
}

func TestP19_HideStaticUsesContentType(t *testing.T) {
	rig := newUIRig(t, image.Pt(1400, 800))
	pngFlow(rig)
	rig.s.Store.Add(&Flow{Kind: FlowHTTP, Method: "GET", Host: "a.example.com", Path: "/bundle", StatusCode: 200,
		RespHeaders: [][2]string{{"Content-Type", "application/javascript; charset=utf-8"}}})
	rig.s.Store.Add(&Flow{Kind: FlowHTTP, Method: "GET", Host: "a.example.com", Path: "/theme", StatusCode: 200,
		RespHeaders: [][2]string{{"Content-Type", "text/css"}}})
	rig.s.Store.Add(&Flow{Kind: FlowHTTP, Method: "GET", Host: "a.example.com", Path: "/f", StatusCode: 200,
		RespHeaders: [][2]string{{"Content-Type", "font/woff2"}}})
	rig.s.Store.Add(&Flow{Kind: FlowHTTP, Method: "GET", Host: "a.example.com", Path: "/api/users", StatusCode: 200,
		RespHeaders: [][2]string{{"Content-Type", "application/json"}}})
	rig.s.HideNoiseSw.Value = true
	var left []string
	for _, f := range rig.s.filteredFlows() {
		left = append(left, f.Path)
	}
	if strings.Join(left, ",") != "/api/users" {
		t.Errorf("Hide static left %v, want only /api/users", left)
	}
}

func TestB11_ModeChipGapBelongsToNoChip(t *testing.T) {
	rig := newUIRig(t, image.Pt(1400, 800))
	rig.pinFont()
	rig.s.Selected = htmlFlow(rig)
	rig.s.RenderMode = 2
	rig.frames(2)
	raw := mustLabel(t, rig.labels(), "Raw")
	edge := raw.bounds.Min.X + textWidth(rig.host.Theme, unit.Sp(11), "Raw", false) + 8
	rig.click(float32(edge+2), float32(raw.bounds.Min.Y+5))
	if rig.s.RenderMode != 2 {
		t.Errorf("a click in the gap after the Raw chip switched the mode to %d", rig.s.RenderMode)
	}
}
