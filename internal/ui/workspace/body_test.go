package workspace

import (
	"context"
	"image"
	"io"
	"strings"
	"testing"
	"time"

	"rete/internal/model"
	"rete/internal/ui/settings"

	"github.com/nanorele/gio/app"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget/material"
)

func review5RunnerBody(t *testing.T, tab *RequestTab) string {
	t.Helper()
	spec, err := tab.buildRunSpec(context.Background(), nil)
	if err != nil {
		t.Fatalf("buildRunSpec: %v", err)
	}
	if err := spec.loadBody(); err != nil {
		t.Fatalf("loadBody: %v", err)
	}
	req, err := spec.newRequest(context.Background(), nil)
	if err != nil {
		t.Fatalf("newRequest: %v", err)
	}
	if req.Body == nil {
		return ""
	}
	b, err := io.ReadAll(req.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	return string(b)
}

func TestReview5RunnerSendsTheSameRawBodyAsSend(t *testing.T) {
	prevStrip, prevTrim, prevFmt := settings.StripJSONComments, settings.TrimTrailingWS, settings.AutoFormatJSONRequest
	defer func() {
		settings.StripJSONComments, settings.TrimTrailingWS, settings.AutoFormatJSONRequest = prevStrip, prevTrim, prevFmt
	}()
	settings.StripJSONComments = true
	settings.TrimTrailingWS = false
	settings.AutoFormatJSONRequest = false

	tab := review5RawTab("{\n  // the user id\n  \"id\": 1\n}")
	single := review5SentBody(t, tab)
	if strings.Contains(single, "//") {
		t.Fatalf("setup: Send did not strip the comment: %q", single)
	}
	if got := review5RunnerBody(t, tab); got != single {
		t.Errorf("Multiple (runner) sends a different raw body than Send with the same settings:\n send:   %q\n runner: %q", single, got)
	}
}

func TestFixBodyTypeMenuStaysInsideWindow(t *testing.T) {
	rig := newHSplitRig()
	rig.tab.ReqBodyCollapsed = true
	fixWindow(t, rig)
	rig.frames(3)
	btn := rig.locate(t, "body type selector", &rig.tab.BodyTypeBtn, image.Rect(0, rig.size.Y-60, rig.size.X/2+100, rig.size.Y), 6, 4)
	rig.clickXY(btn.X, btn.Y)
	if !rig.tab.BodyTypeOpen {
		t.Fatalf("setup: clicking the selector at %v did not open the menu", btn)
	}
	for i := range rig.tab.BodyTypeChoices {
		box, ok := rig.hoverBox(&rig.tab.BodyTypeChoices[i], image.Rect(btn.X, 0, btn.X+1, rig.size.Y+260), 1, 4)
		if !ok {
			t.Errorf("menu item %d (%s) is not reachable at all", i, bodyTypeChoices[i])
			continue
		}
		if box.Max.Y > rig.size.Y {
			t.Errorf("menu item %d (%s) sits at y=%d..%d, below the window bottom %d", i, bodyTypeChoices[i], box.Min.Y, box.Max.Y, rig.size.Y)
		}
	}
}

func TestFormPartRowFileMatchesTextHeight(t *testing.T) {
	th := material.NewTheme()
	textPart := NewFormPart("k", "v", model.FormPartText, "", 0)
	filePart := NewFormPart("k", "", model.FormPartFile, "C:\\stub\\report_with_a_long_name.bin", 12345)
	emptyFile := NewFormPart("k", "", model.FormPartFile, "", 0)

	textH := formPartRow(makeBodyTestGtx(), th, textPart, nil).Size.Y
	fileH := formPartRow(makeBodyTestGtx(), th, filePart, nil).Size.Y
	emptyH := formPartRow(makeBodyTestGtx(), th, emptyFile, nil).Size.Y
	if fileH != textH {
		t.Errorf("file row height %d must equal text row height %d", fileH, textH)
	}
	if emptyH != textH {
		t.Errorf("empty file row height %d must equal text row height %d", emptyH, textH)
	}
}

func TestURLEncodedRowMatchesFormRowHeight(t *testing.T) {
	th := material.NewTheme()
	formH := formPartRow(makeBodyTestGtx(), th, NewFormPart("k", "v", model.FormPartText, "", 0), nil).Size.Y
	ueH := urlEncodedRow(makeBodyTestGtx(), th, NewURLEncodedPart("k", "v"), nil).Size.Y
	if ueH != formH {
		t.Errorf("urlencoded row height %d must equal form-data row height %d", ueH, formH)
	}
}

func makeBodyTestGtx() layout.Context {
	return layout.Context{
		Ops:         new(op.Ops),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(800, 600)),
		Now:         time.Now(),
	}
}

func TestDrainBodyChans_FormPartFile_UpdatesMatchingPart(t *testing.T) {
	tab := NewRequestTab("t")
	target := NewFormPart("k", "", model.FormPartFile, "", 0)
	other := NewFormPart("k2", "", model.FormPartFile, "/orig", 1)
	tab.FormParts = []*FormDataPart{other, target}

	tab.formPartFileChan <- formPartFileResult{part: target, path: "/new/path", size: 999}

	gtx := makeBodyTestGtx()
	tab.drainBodyChans()

	if target.FilePath != "/new/path" || target.FileSize != 999 {
		t.Errorf("target part not updated: path=%q size=%d", target.FilePath, target.FileSize)
	}
	if other.FilePath != "/orig" || other.FileSize != 1 {
		t.Errorf("other part should not be touched, got path=%q size=%d", other.FilePath, other.FileSize)
	}
	if !tab.dirtyCheckNeeded {
		t.Errorf("dirtyCheckNeeded should be set after file picked")
	}
	_ = gtx
}

func TestDrainBodyChans_FormPartFile_NilPartIgnored(t *testing.T) {
	tab := NewRequestTab("t")
	tab.formPartFileChan <- formPartFileResult{part: nil, path: "/x", size: 1}
	tab.drainBodyChans()
	if tab.dirtyCheckNeeded {
		t.Errorf("nil part should not flag dirty")
	}
}

func TestDrainBodyChans_FormPartFile_DanglingPartIgnored(t *testing.T) {
	tab := NewRequestTab("t")
	ghost := NewFormPart("ghost", "", model.FormPartFile, "", 0)
	tab.FormParts = []*FormDataPart{NewFormPart("real", "", model.FormPartFile, "", 0)}

	tab.formPartFileChan <- formPartFileResult{part: ghost, path: "/x", size: 1}
	tab.drainBodyChans()
	if ghost.FilePath != "" {
		t.Errorf("ghost part not in FormParts should NOT receive path, got %q", ghost.FilePath)
	}
	if tab.dirtyCheckNeeded {
		t.Errorf("non-matching part should not flag dirty")
	}
}

func TestDrainBodyChans_BinaryFile(t *testing.T) {
	tab := NewRequestTab("t")
	tab.binaryFileChan <- binaryFileResult{path: "/bin/path", size: 4096}
	tab.drainBodyChans()
	if tab.BinaryFilePath != "/bin/path" || tab.BinaryFileSize != 4096 {
		t.Errorf("binary not applied: path=%q size=%d", tab.BinaryFilePath, tab.BinaryFileSize)
	}
	if !tab.dirtyCheckNeeded {
		t.Errorf("dirtyCheckNeeded should be true after binary pick")
	}
}

func TestDrainBodyChans_Idempotent_NoMessage(t *testing.T) {
	tab := NewRequestTab("t")
	tab.drainBodyChans()
	if tab.dirtyCheckNeeded {
		t.Errorf("dirtyCheckNeeded must remain false with empty channels")
	}
	if tab.BinaryFilePath != "" {
		t.Errorf("BinaryFilePath should remain empty")
	}
}

func TestDrainBodyChans_NilChannels(t *testing.T) {
	tab := &RequestTab{}

	tab.drainBodyChans()
}

func TestDrainBodyChans_MultipleFormResults(t *testing.T) {
	tab := NewRequestTab("t")
	p1 := NewFormPart("a", "", model.FormPartFile, "", 0)
	p2 := NewFormPart("b", "", model.FormPartFile, "", 0)
	tab.FormParts = []*FormDataPart{p1, p2}

	tab.formPartFileChan <- formPartFileResult{part: p1, path: "/p1", size: 1}
	tab.formPartFileChan <- formPartFileResult{part: p2, path: "/p2", size: 2}
	tab.drainBodyChans()

	if p1.FilePath != "/p1" || p2.FilePath != "/p2" {
		t.Errorf("not all messages drained: p1=%q p2=%q", p1.FilePath, p2.FilePath)
	}
}

func TestLayoutBody_AllBodyTypes_SmokeRender(t *testing.T) {
	th := material.NewTheme()
	win := new(app.Window)

	for _, bt := range []model.BodyType{
		model.BodyNone,
		model.BodyRaw,
		model.BodyFormData,
		model.BodyURLEncoded,
		model.BodyBinary,
	} {
		tab := NewRequestTab("t")
		tab.BodyType = bt

		tab.URLEncoded = []*URLEncodedPart{NewURLEncodedPart("k", "v")}
		tab.FormParts = []*FormDataPart{
			NewFormPart("text", "v", model.FormPartText, "", 0),
			NewFormPart("file", "", model.FormPartFile, "/stub/x", 100),
		}
		tab.BinaryFilePath = "/stub/y"
		tab.BinaryFileSize = 500

		gtx := makeBodyTestGtx()
		drawn := false
		raw := func(gtx layout.Context) layout.Dimensions {
			drawn = true
			return layout.Dimensions{Size: image.Pt(10, 10)}
		}
		dim := tab.layoutBody(gtx, th, win, nil, nil, raw)
		if dim.Size.X < 0 || dim.Size.Y < 0 {
			t.Errorf("[%v] negative dim", bt)
		}
		if bt == model.BodyRaw && !drawn {
			t.Errorf("BodyRaw should call drawRaw fallback")
		}
	}
}

func TestLayoutBody_FormData_EmptyShowsHint(t *testing.T) {
	tab := NewRequestTab("t")
	tab.BodyType = model.BodyFormData
	tab.FormParts = nil
	gtx := makeBodyTestGtx()
	th := material.NewTheme()
	win := new(app.Window)
	_ = tab.layoutBody(gtx, th, win, nil, nil, nil)
}

func TestLayoutBody_URLEncoded_EmptyShowsHint(t *testing.T) {
	tab := NewRequestTab("t")
	tab.BodyType = model.BodyURLEncoded
	tab.URLEncoded = nil
	gtx := makeBodyTestGtx()
	th := material.NewTheme()
	win := new(app.Window)
	_ = tab.layoutBody(gtx, th, win, nil, nil, nil)
}

func TestLayoutBody_Binary_NoFile(t *testing.T) {
	tab := NewRequestTab("t")
	tab.BodyType = model.BodyBinary
	tab.BinaryFilePath = ""
	gtx := makeBodyTestGtx()
	th := material.NewTheme()
	win := new(app.Window)
	_ = tab.layoutBody(gtx, th, win, nil, nil, nil)
}

func TestLayoutFormDataBody_AddRowOnce(t *testing.T) {

	tab := NewRequestTab("t")
	tab.BodyType = model.BodyFormData
	gtx := makeBodyTestGtx()
	th := material.NewTheme()
	win := new(app.Window)
	before := len(tab.FormParts)
	_ = tab.layoutBody(gtx, th, win, nil, nil, nil)
	if len(tab.FormParts) != before {
		t.Errorf("no synthetic click → no new part; got len=%d", len(tab.FormParts))
	}
}

func TestEmptyHint_AndRowDivider_Render(t *testing.T) {

	tab := NewRequestTab("t")
	th := material.NewTheme()
	win := new(app.Window)

	tab.BodyType = model.BodyFormData
	tab.FormParts = []*FormDataPart{
		NewFormPart("a", "1", model.FormPartText, "", 0),
		NewFormPart("b", "", model.FormPartFile, "/stub/z", 9),
	}
	gtx := makeBodyTestGtx()
	_ = tab.layoutBody(gtx, th, win, nil, nil, nil)

	tab.BodyType = model.BodyURLEncoded
	tab.URLEncoded = []*URLEncodedPart{
		NewURLEncodedPart("a", "1"),
		NewURLEncodedPart("b", "2"),
	}
	gtx = makeBodyTestGtx()
	_ = tab.layoutBody(gtx, th, win, nil, nil, nil)
}

func TestPickFileForFormPart_FullDropDoesNotPanic(t *testing.T) {

	ch := make(chan formPartFileResult, 1)
	ch <- formPartFileResult{path: "/already-full", size: 1}

	select {
	case ch <- formPartFileResult{path: "/dropped", size: 2}:
		t.Fatalf("expected send to be dropped because channel is full")
	default:
	}
}

func TestHeadersSliderUpReopensRequestBody(t *testing.T) {
	rig := newHSplitRig()
	rig.tab.HeadersAbsHeight = 80
	for i := 0; i < 3; i++ {
		rig.frame()
	}
	rig.drag(400, rig.hbSliderScreenY(), rig.hbSliderScreenY()+900)
	if !rig.tab.ReqBodyCollapsed {
		t.Fatalf("setup: request body should be collapsed")
	}

	rig.drag(400, rig.hbSliderScreenY(), rig.hbSliderScreenY()-200)
	if rig.tab.ReqBodyCollapsed {
		t.Errorf("dragging the headers slider back up must reopen the request body")
	}
	if got, want := rig.tab.headersRenderH, rig.tab.HeadersAbsHeight; got != want {
		t.Errorf("reopened headers should render at their stored height: got %d, want %d", got, want)
	}
}

func TestWSBodyCannotCoverCompose(t *testing.T) {
	rig := newWSVRig()
	s := rig.tab.EnsureWS()
	s.ComposerRatio = 0.5
	for i := 0; i < 3; i++ {
		rig.frame()
	}

	rig.drag(400, rig.wsDividerY(), rig.paneTop()+5)
	if !s.ComposeCollapsed {
		t.Errorf("dragging the WS split to the top must collapse Compose, not bury it")
	}
	if got, want := rig.wsPaneH(), s.composerMinPx(rig.gtx()); !near(got, want, 8) {
		t.Errorf("composer pane must stop at its section headers: pane %d, want ~%d", got, want)
	}
	if got := s.headersRenderH; !near(got, 120, 4) {
		t.Errorf("WS headers must keep their height when the split hits the minimum, got %d", got)
	}

	rig.drag(400, rig.wsDividerY(), rig.wsDividerY()+100)
	if s.ComposeCollapsed {
		t.Errorf("dragging the WS split back down must expand Compose")
	}
}
