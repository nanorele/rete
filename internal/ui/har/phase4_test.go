package har

import (
	"errors"
	"image"
	"image/color"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"rete/internal/ui/theme"

	"github.com/nanorele/gio-x/explorer"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget/material"
)

type chosenFile struct {
	io.Reader
	closed chan struct{}
}

func (c *chosenFile) Close() error {
	select {
	case <-c.closed:
	default:
		close(c.closed)
	}
	return nil
}

type brokenReader struct {
	head []byte
	err  error
	sent bool
}

func (b *brokenReader) Read(p []byte) (int, error) {
	if !b.sent {
		b.sent = true
		return copy(p, b.head), nil
	}
	return 0, b.err
}

func (rig *harRig) clickImport(t *testing.T) {
	t.Helper()
	rig.frames(2)
	l := mustLabel(t, rig.labels(), "Import")
	rig.click(float32(l.bounds.Min.X+4), float32(l.bounds.Min.Y+5))
}

func (rig *harRig) importReader(t *testing.T, r io.Reader) {
	t.Helper()
	f := &chosenFile{Reader: r, closed: make(chan struct{})}
	rig.host.ChooseHAR = func() (io.ReadCloser, error) { return f, nil }
	rig.clickImport(t)
	select {
	case <-f.closed:
	case <-time.After(30 * time.Second):
		t.Fatal("the chosen file was never read to the end and closed")
	}
	rig.frames(3)
}

func (rig *harRig) importBytes(t *testing.T, data []byte) {
	t.Helper()
	rig.importReader(t, strings.NewReader(string(data)))
}

func errorShownInFull(t *testing.T, rig *harRig, reason string) {
	t.Helper()
	if !rig.s.BannerErr || !strings.Contains(rig.s.Banner, reason) {
		t.Fatalf("banner = %q (err=%v), want an error mentioning %q", rig.s.Banner, rig.s.BannerErr, reason)
	}
	l, ok := findLabel(rig.labels(), rig.s.Banner)
	if !ok {
		t.Fatalf("the error %q is set but drawn nowhere in the HAR section", rig.s.Banner)
	}
	need := textWidth(rig.host.Theme, unit.Sp(11), rig.s.Banner)
	if got, avail := l.bounds.Dx(), rig.sz.X-24; got < min(need, avail) {
		t.Errorf("window %dpx: the error text is %dpx long and the section has %dpx, but it is squeezed into %dpx and cut off: %q", rig.sz.X, need, avail, got, rig.s.Banner)
	}
	if l.bounds.Max.X > rig.sz.X || l.bounds.Min.X < 0 {
		t.Errorf("window %dpx: the error is drawn outside the section: %v", rig.sz.X, l.bounds)
	}
}

func TestP4HARImportButtonLoadsChosenBytes(t *testing.T) {
	rig := newRig(t, "", image.Pt(1400, 800))
	rig.importBytes(t, realisticHAR())
	if rig.s.Doc == nil {
		t.Fatalf("Import did not load the chosen file: %q", rig.s.Banner)
	}
	if got := len(rig.s.Doc.Entries); got != 7 {
		t.Fatalf("entries = %d, want 7", got)
	}
	if rig.s.BannerErr {
		t.Errorf("a successful import reports an error: %q", rig.s.Banner)
	}
	ls := rig.labels()
	mustLabel(t, ls, "Requests (7)")
	mustLabel(t, ls, "Pages (2)")
	mustLabel(t, ls, "/v2/cart/items")
	mustLabel(t, ls, rig.s.Banner)
	if !strings.HasPrefix(rig.s.Banner, "Loaded ") || !strings.Contains(rig.s.Banner, "7 requests") {
		t.Errorf("banner = %q", rig.s.Banner)
	}
	row := mustLabel(t, ls, "/v2/missing")
	rig.click(float32(row.bounds.Min.X+10), float32(row.bounds.Min.Y+5))
	if rig.s.SelReq != 4 {
		t.Errorf("clicking a row of the imported archive selected entry %d, want 4", rig.s.SelReq)
	}
	rig.frames(2)
	mustLabel(t, rig.labels(), "404 Not Found")
}

func TestP4HARImportErrorsAreShown(t *testing.T) {
	full := realisticHAR()
	cases := []struct {
		name   string
		reader func() io.Reader
		reason string
	}{
		{"not-json", func() io.Reader { return strings.NewReader("this is a text file, not an archive") }, "Not a valid HAR file"},
		{"json-but-not-har", func() io.Reader { return strings.NewReader(`{"name":"package","version":"1.0.0"}`) }, "Not a valid HAR file"},
		{"empty-file", func() io.Reader { return strings.NewReader("") }, "Not a valid HAR file"},
		{"truncated-json", func() io.Reader { return strings.NewReader(string(full[:len(full)/2])) }, "Not a valid HAR file"},
		{"read-error", func() io.Reader { return &brokenReader{head: full[:100], err: errors.New("device not ready")} }, "device not ready"},
	}
	for _, c := range cases {
		for _, w := range []int{1400, 900, 443} {
			t.Run(c.name, func(t *testing.T) {
				rig := newRig(t, "", image.Pt(w, 700))
				rig.importReader(t, c.reader())
				if rig.s.Doc != nil {
					t.Fatalf("a broken file was loaded as an archive")
				}
				errorShownInFull(t, rig, c.reason)
				mustLabel(t, rig.labels(), "No HAR loaded")
			})
		}
	}
}

func TestP4HARImportErrorKeepsTheLoadedArchive(t *testing.T) {
	for _, w := range []int{1400, 900, 443} {
		rig := newRig(t, harBigDoc, image.Pt(w, 700))
		rig.importBytes(t, []byte(`{"log":`))
		if rig.s.Doc == nil || len(rig.s.Doc.Entries) != 5 {
			t.Fatalf("window %dpx: a failed import dropped the archive that was open", w)
		}
		errorShownInFull(t, rig, "Not a valid HAR file")
		ls := rig.labels()
		mustLabel(t, ls, "Requests (5)")
		if _, ok := findLabel(ls, "/static/app.css"); !ok {
			t.Errorf("window %dpx: the rows of the open archive are gone after a failed import", w)
		}
		rig.importBytes(t, realisticHAR())
		if rig.s.BannerErr || rig.s.Doc == nil || len(rig.s.Doc.Entries) != 7 {
			t.Fatalf("window %dpx: a good import after a failed one: err=%v banner=%q", w, rig.s.BannerErr, rig.s.Banner)
		}
		if _, ok := findLabel(rig.labels(), "Not a valid HAR file: har: unexpected end of JSON input"); ok {
			t.Errorf("window %dpx: the old error is still drawn after a successful import", w)
		}
	}
}

func TestP4HARImportHugeEntry(t *testing.T) {
	const bodyLen = 6 << 20
	var sb strings.Builder
	sb.WriteString(`{"log":{"version":"1.2","entries":[`)
	sb.WriteString(`{"request":{"method":"GET","url":"https://x.example.com/small","headers":[]},"response":{"status":200,"headers":[],"content":{"mimeType":"text/plain","text":"tiny"}}},`)
	sb.WriteString(`{"request":{"method":"GET","url":"https://x.example.com/huge.txt","headers":[]},"response":{"status":200,"headers":[],"content":{"mimeType":"text/plain","text":"`)
	line := strings.Repeat("0123456789abcdef", 6) + `\n`
	for sb.Len() < bodyLen {
		sb.WriteString(line)
	}
	sb.WriteString(`TAIL-MARKER"}}}]}}`)
	rig := newRig(t, "", image.Pt(1400, 800))
	rig.importBytes(t, []byte(sb.String()))
	if rig.s.Doc == nil || len(rig.s.Doc.Entries) != 2 {
		t.Fatalf("an archive with one %d MB entry did not load: %q", bodyLen>>20, rig.s.Banner)
	}
	if rig.s.BannerErr {
		t.Fatalf("error after loading a big entry: %q", rig.s.Banner)
	}
	ls := rig.labels()
	row := mustLabel(t, ls, "/huge.txt")
	start := time.Now()
	rig.click(float32(row.bounds.Min.X+10), float32(row.bounds.Min.Y+5))
	if rig.s.SelReq != 1 {
		t.Fatalf("clicking the huge row selected entry %d", rig.s.SelReq)
	}
	rig.s.InspTab = 1
	rig.frames(3)
	if d := time.Since(start); d > 20*time.Second {
		t.Errorf("showing a %d MB body took %v", bodyLen>>20, d)
	}
	if got := rig.s.ReqViewer.Len(); got < bodyLen/2 {
		t.Errorf("the huge body is not in the viewer: %d bytes of about %d", got, bodyLen)
	}
	if !strings.HasSuffix(rig.s.ReqViewer.Text(), "TAIL-MARKER") {
		t.Error("the end of the huge body is missing from the viewer")
	}
	if _, ok := findLabelPrefixHAR(rig.labels(), "Body — text/plain  (5."); !ok {
		if _, ok := findLabelPrefixHAR(rig.labels(), "Body — text/plain  (6."); !ok {
			t.Error("the body header does not report the size of the huge body")
		}
	}
	start = time.Now()
	rig.frames(5)
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("five idle frames over a %d MB body took %v", bodyLen>>20, d)
	}
}

func findLabelPrefixHAR(ls []semLabel, prefix string) (semLabel, bool) {
	for _, l := range ls {
		if strings.HasPrefix(l.text, prefix) {
			return l, true
		}
	}
	return semLabel{}, false
}

func TestP4HARCancelledDialogsAreNotErrors(t *testing.T) {
	rig := newRig(t, harBigDoc, image.Pt(1400, 700))
	rig.frames(2)
	loaded := rig.s.Banner
	returned := make(chan struct{}, 2)
	rig.host.ChooseHAR = func() (io.ReadCloser, error) {
		defer func() { returned <- struct{}{} }()
		return nil, explorer.ErrUserDecline
	}
	rig.clickImport(t)
	<-returned
	for i := 0; i < 20; i++ {
		time.Sleep(5 * time.Millisecond)
		rig.frame()
	}
	if rig.s.BannerErr || rig.s.Banner != loaded {
		t.Errorf("closing the Import dialog without a file reports %q (err=%v)", rig.s.Banner, rig.s.BannerErr)
	}

	rig.host.CreateFile = func(string) (io.WriteCloser, error) {
		defer func() { returned <- struct{}{} }()
		return nil, explorer.ErrUserDecline
	}
	l := mustLabel(t, rig.labels(), "ZIP")
	rig.click(float32(l.bounds.Min.X+4), float32(l.bounds.Min.Y+5))
	<-returned
	for i := 0; i < 20; i++ {
		time.Sleep(5 * time.Millisecond)
		rig.frame()
	}
	if rig.s.BannerErr || rig.s.Banner != loaded {
		t.Errorf("closing the ZIP export dialog without a file reports %q (err=%v)", rig.s.Banner, rig.s.BannerErr)
	}
}

func TestP4HARImportIgnoresClicksWhileItsDialogIsOpen(t *testing.T) {
	rig := newRig(t, "", image.Pt(1400, 700))
	var calls atomic.Int32
	release := make(chan struct{})
	done := make(chan struct{}, 8)
	rig.host.ChooseHAR = func() (io.ReadCloser, error) {
		calls.Add(1)
		<-release
		done <- struct{}{}
		return nil, nil
	}
	rig.clickImport(t)
	deadline := time.Now().Add(5 * time.Second)
	for calls.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(2 * time.Millisecond)
	}
	rig.clickImport(t)
	rig.clickImport(t)
	time.Sleep(50 * time.Millisecond)
	close(release)
	<-done
	time.Sleep(50 * time.Millisecond)
	if n := calls.Load(); n != 1 {
		t.Errorf("clicking Import while its file dialog is open asked for %d dialogs, want 1", n)
	}
	rig.frames(2)
	var again atomic.Int32
	rig.host.ChooseHAR = func() (io.ReadCloser, error) {
		again.Add(1)
		return nil, nil
	}
	deadline = time.Now().Add(5 * time.Second)
	for again.Load() == 0 && time.Now().Before(deadline) {
		rig.clickImport(t)
		time.Sleep(5 * time.Millisecond)
	}
	if again.Load() == 0 {
		t.Error("Import stays dead after its dialog was closed")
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

func (rig *harRig) hoverRange(x float32, y0, y1 int, hovered func() bool) (top, bottom int) {
	top, bottom = -1, -1
	for y := y0; y < y1; y++ {
		rig.move(x, float32(y))
		rig.frame()
		if hovered() {
			if top < 0 {
				top = y
			}
			bottom = y + 1
		}
	}
	return top, bottom
}

func TestP4N7_RowTextIsCentredInItsClickArea(t *testing.T) {
	rig := newRig(t, harBigDoc, image.Pt(1400, 700))
	rig.frames(2)
	check := func(name string, size unit.Sp, label semLabel, top, bottom int) {
		t.Helper()
		if top < 0 {
			t.Fatalf("%s: row not found under the pointer", name)
		}
		lineH := textLineHeight(rig, size)
		above := label.bounds.Min.Y - top
		below := bottom - (label.bounds.Min.Y + lineH)
		if d := above - below; d < -1 || d > 1 {
			t.Errorf("%s: the row reacts in %d..%d (%dpx) but its text has %dpx above and %dpx below: the hover and selection fill covers only the top of the row", name, top, bottom, bottom-top, above, below)
		}
	}
	row := mustLabel(t, rig.labels(), "/static/app.css")
	top, bottom := rig.hoverRange(20, row.bounds.Min.Y-20, row.bounds.Min.Y+40, func() bool { c := rig.s.ReqRows[1]; return c != nil && c.Hovered() })
	check("Requests", 11, row, top, bottom)

	rig.s.TopTab = TabFiles
	rig.frames(2)
	file := mustLabel(t, rig.labels(), "cdn.example.com/static/app.css")
	top, bottom = rig.hoverRange(20, file.bounds.Min.Y-20, file.bounds.Min.Y+40, func() bool { c := rig.s.FileRows[1]; return c != nil && c.Hovered() })
	check("Files", 11, file, top, bottom)

	rig.s.TopTab = TabPages
	rig.frames(2)
	page := mustLabel(t, rig.labels(), "Home")
	top, bottom = rig.hoverRange(40, page.bounds.Min.Y-30, page.bounds.Min.Y+50, func() bool { c := rig.s.PageRows[1]; return c != nil && c.Hovered() })
	check("Pages", 12, page, top, bottom)
}

func textLineHeight(rig *harRig, size unit.Sp) int {
	gtx := layout.Context{Ops: new(op.Ops), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Constraints{Max: image.Pt(1<<20, 1<<20)}}
	return material.Label(rig.host.Theme, size, "Ag").Layout(gtx).Size.Y
}
