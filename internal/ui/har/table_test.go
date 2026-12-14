package har

import (
	"image"
	"image/color"
	"testing"
	"time"

	"rete/internal/ui/theme"
	"rete/internal/ui/widgets"

	"github.com/nanorele/gio/io/input"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/unit"
)

func TestAudit16_SplitMinimumsScaleWithDPI(t *testing.T) {
	rig := newRig(t, harBigDoc, image.Pt(2400, 1400))
	frame := func() {
		rig.now = rig.now.Add(16 * time.Millisecond)
		gtx := testGtx(&rig.r, rig.sz, rig.now)
		gtx.Metric = unit.Metric{PxPerDp: 2, PxPerSp: 2}
		rig.s.Layout(gtx, rig.host)
		rig.r.Frame(gtx.Ops)
	}
	rig.s.SplitRatio = 0.01
	frame()
	frame()
	if rig.s.leftDrawn < 480 {
		t.Errorf("at 200%% scale the request list can shrink to %dpx (%ddp); the 240 minimum is applied in raw pixels", rig.s.leftDrawn, rig.s.leftDrawn/2)
	}
	rig.s.SplitRatio = 0.99
	frame()
	frame()
	if right := 2400 - rig.s.leftDrawn; right < 560 {
		t.Errorf("at 200%% scale the inspector can shrink to %dpx (%ddp); the 280 minimum is applied in raw pixels", right, right/2)
	}
}

func TestAudit09_RequestTableKeepsFileColumn(t *testing.T) {
	for _, w := range []int{1243, 1000, 760, 560} {
		rig := newRig(t, harBigDoc, image.Pt(w, 700))
		rig.s.TopTab = TabRequests
		rig.frames(3)
		ls := rig.labels()
		file := mustLabel(t, ls, "/v1/users?page=2")
		if file.bounds.Dx() < 100 {
			t.Errorf("window %dpx: File column is %dpx wide", w, file.bounds.Dx())
		}
		hdr := mustLabel(t, ls, "File")
		if hdr.bounds.Min.X != file.bounds.Min.X || hdr.bounds.Max.X != file.bounds.Max.X {
			t.Errorf("window %dpx: File header spans x=%d..%d, cells x=%d..%d", w, hdr.bounds.Min.X, hdr.bounds.Max.X, file.bounds.Min.X, file.bounds.Max.X)
		}
		if size, ok := findLabel(ls, "42B"); ok {
			sh := mustLabel(t, ls, "Size")
			if sh.bounds.Min.X != size.bounds.Min.X || sh.bounds.Max.X != size.bounds.Max.X {
				t.Errorf("window %dpx: Size header spans x=%d..%d, cells x=%d..%d", w, sh.bounds.Min.X, sh.bounds.Max.X, size.bounds.Min.X, size.bounds.Max.X)
			}
		}
	}
}

func TestStatusColor_Buckets(t *testing.T) {
	cases := []struct {
		code int
		want color.NRGBA
	}{
		{-1, theme.FgMuted},
		{0, theme.FgMuted},
		{100, theme.FgMuted},
		{199, theme.FgMuted},
		{200, theme.MethodGet},
		{204, theme.MethodGet},
		{299, theme.MethodGet},
		{301, theme.Accent},
		{399, theme.Accent},
		{404, theme.MethodPost},
		{499, theme.MethodPost},
		{500, theme.Danger},
		{599, theme.Danger},
	}
	for _, c := range cases {
		if got := statusColor(c.code); got != c.want {
			t.Errorf("statusColor(%d) = %+v, want %+v", c.code, got, c.want)
		}
	}
}

func TestSplitURL_Table(t *testing.T) {
	cases := []struct {
		in           string
		domain, file string
	}{
		{"https://example.com/app/main.js?x=1", "example.com", "/app/main.js?x=1"},
		{"https://host/", "host", "/"},
		{"https://host", "host", "/"},
		{"http://host:8080/a/b", "host:8080", "/a/b"},
		{"https://host/?q=1", "host", "/?q=1"},
		{"", "", "/"},
		{"not a url", "", "not a url"},
		{"http://a\nb/", "", "http://a\nb/"},
		{"://missing-scheme", "", "://missing-scheme"},
		{"wss://ws.example.com/socket", "ws.example.com", "/socket"},
	}
	for _, c := range cases {
		d, f := SplitURL(c.in)
		if d != c.domain || f != c.file {
			t.Errorf("SplitURL(%q) = %q,%q, want %q,%q", c.in, d, f, c.domain, c.file)
		}
	}
}

func TestShortType_Table(t *testing.T) {
	cases := map[string]string{
		"application/javascript": "javascript",
		"image/png":              "png",
		"text/html":              "html",
		"":                       "",
		"json":                   "json",
		"a/b/c":                  "b/c",
	}
	for in, want := range cases {
		if got := shortType(in); got != want {
			t.Errorf("shortType(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestEntrySize_Precedence(t *testing.T) {
	rig := newRig(t, harBigDoc, image.Pt(800, 600))
	e := &rig.s.Doc.Entries[0]
	if got := entrySize(e); got != 42 {
		t.Errorf("Content.Size must win: got %d, want 42", got)
	}
	e.Response.Content.Size = 0
	e.Response.BodySize = 17
	if got := entrySize(e); got != 17 {
		t.Errorf("BodySize fallback: got %d, want 17", got)
	}
	e.Response.BodySize = 0
	if got := entrySize(e); got != int64(len(e.Response.Content.Text)) {
		t.Errorf("text-length fallback: got %d, want %d", got, len(e.Response.Content.Text))
	}
}

func TestTableColumns_Shape(t *testing.T) {
	cols := tableColumns()
	want := []string{"#", "Method", "Status", "Domain", "File", "Type", "Size"}
	if len(cols) != len(want) {
		t.Fatalf("column count = %d, want %d", len(cols), len(want))
	}
	for i, w := range want {
		if cols[i].Title != w {
			t.Errorf("column %d = %q, want %q", i, cols[i].Title, w)
		}
	}
	if cols[4].Width != 0 {
		t.Errorf("the File column must flex (width 0), got %v", cols[4].Width)
	}
}

func TestSplitNeverProducesNegativeWidths(t *testing.T) {
	widths := []int{0, 1, 50, 100, 200, 300, 400, 526, 527, 600, 1000, 1920}
	for _, w := range widths {
		var s Section
		var r input.Router
		gtx := testGtx(&r, image.Pt(w, 600), time.Unix(1700000000, 0))
		leftW, handleW, rightW := s.split(gtx)

		if leftW < 0 {
			t.Errorf("totalW=%d: leftW = %d, want >= 0", w, leftW)
		}
		if rightW < 0 {
			t.Errorf("totalW=%d: rightW = %d, want >= 0", w, rightW)
		}
		if handleW < 0 {
			t.Errorf("totalW=%d: handleW = %d, want >= 0", w, handleW)
		}
		if leftW+handleW+rightW > w && w > 0 {
			t.Errorf("totalW=%d: panes sum to %d, wider than the window", w, leftW+handleW+rightW)
		}
	}
}

func TestSplitKeepsMinimumWidthWhenRoomAllows(t *testing.T) {
	var s Section
	var r input.Router
	gtx := testGtx(&r, image.Pt(1920, 600), time.Unix(1700000000, 0))
	leftW, _, rightW := s.split(gtx)
	if leftW < 240 {
		t.Errorf("leftW = %d, want at least the 240 minimum on a wide window", leftW)
	}
	if rightW < 280 {
		t.Errorf("rightW = %d, want at least 280 reserved on a wide window", rightW)
	}
}

func TestHarSplitURL(t *testing.T) {
	d, f := SplitURL("https://example.com/app/main.js?x=1")
	if d != "example.com" || f != "/app/main.js?x=1" {
		t.Errorf("split = %q,%q", d, f)
	}
	d, f = SplitURL("https://host/")
	if d != "host" || f != "/" {
		t.Errorf("root split = %q,%q", d, f)
	}
}

func TestHarShortType(t *testing.T) {
	if got := shortType("application/javascript"); got != "javascript" {
		t.Errorf("shortType = %q", got)
	}
	if got := shortType("image/png"); got != "png" {
		t.Errorf("shortType = %q", got)
	}
	if got := shortType(""); got != "" {
		t.Errorf("shortType empty = %q", got)
	}
}

func TestBuildRowCache_PopulatedOnLoad(t *testing.T) {
	st := &Section{}
	st.Ensure()
	st.ApplyLoad([]byte(harTestDoc), "x.har", nil)

	if len(st.rowCache) != len(st.Doc.Entries) {
		t.Fatalf("rowCache len = %d, want %d", len(st.rowCache), len(st.Doc.Entries))
	}
	r0 := st.rowCache[0]
	if r0.index != "1" {
		t.Errorf("row 0 index = %q, want \"1\"", r0.index)
	}
	if r0.domain != "example.com" || r0.file != "/app.js" {
		t.Errorf("row 0 domain/file = %q,%q", r0.domain, r0.file)
	}
	if r0.typ != "javascript" {
		t.Errorf("row 0 type = %q, want javascript", r0.typ)
	}
	if st.rowCache[1].index != "2" {
		t.Errorf("row 1 index = %q, want \"2\"", st.rowCache[1].index)
	}
}

func TestColumnSetIsChosenFromTheWidthsTheTableReallyUses(t *testing.T) {
	for _, sp := range []float32{1, 1.5, 2} {
		gtx := layout.Context{
			Ops:         new(op.Ops),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: sp},
			Constraints: layout.Exact(image.Pt(4000, 600)),
		}
		for contentW := 200; contentW <= 2400; contentW += 40 {
			s := &Section{}
			tbl, kinds := s.tableFor(gtx, contentW)
			fixed := 0
			for _, c := range columnsFor(kinds) {
				fixed += widgets.TableColPx(gtx, c.Width)
			}
			if len(kinds) == len(tableKindsTiny) {
				continue
			}
			if fixed+tableFlexMin > contentW {
				t.Fatalf("text scale %.1f, table %dpx wide: %d columns were chosen whose fixed widths need %dpx, leaving the name column under %ddp", sp, contentW, len(kinds), fixed, tableFlexMin)
			}
			_ = tbl
		}
	}
}
