package workspace

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"runtime"
	"strings"
	"testing"
	"time"

	"rete/internal/persist"

	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/io/pointer"
	"github.com/uorg-saver/easyjson"
)

func partFlags(tab *RequestTab) []bool {
	var out []bool
	for _, p := range tab.FormParts {
		out = append(out, p.Disabled)
	}
	return out
}

func ueFlags(tab *RequestTab) []bool {
	var out []bool
	for _, p := range tab.URLEncoded {
		out = append(out, p.Disabled)
	}
	return out
}

func TestP5W4ContextMenuClosesWhenTheResponseIsReplaced(t *testing.T) {
	b64 := testPNGBase64(t, 20, 12, false)
	rig := newRespBodyRig(t, "{\n  \"message\": \""+b64+"\"\n}")
	x, y := rig.linePos(1, 300)
	rig.press(pointer.ButtonSecondary, x, y)
	if !rig.tab.RespCtx.Open || previewItem(t, rig.tab).Disabled {
		t.Fatalf("setup: the context menu is not open with Preview enabled")
	}
	rig.tab.RespEditor.SetText("{\n  \"other\": \"a different response that is long enough to cover the old selection offsets, padded: " + strings.Repeat("x", 200) + "\"\n}")
	rig.frame()
	if rig.tab.RespCtx.Open {
		items := rig.tab.RespCtx.items()
		t.Errorf("the context menu stays open over a new response body; Copy (disabled=%v) and Preview (disabled=%v) still point at the old one and do nothing", items[0].Disabled, previewItem(t, rig.tab).Disabled)
	}
}

func testPNGBase64(t *testing.T, w, h int, transparent bool) string {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			a := uint8(255)
			if transparent && (x+y)%3 == 0 {
				a = 0
			}
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(x * 37), G: uint8(y * 91), B: uint8(x*y + 13), A: a})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes())
}

func TestDecodePreviewImage(t *testing.T) {
	b64 := testPNGBase64(t, 20, 12, false)
	for name, in := range map[string]string{
		"plain":    b64,
		"quoted":   `"` + b64 + `"`,
		"data-uri": "data:image/png;base64," + b64,
		"escaped":  strings.ReplaceAll(b64, "/", `\/`),
		"unpadded": strings.TrimRight(b64, "="),
		"urlsafe":  strings.NewReplacer("+", "-", "/", "_").Replace(b64),
	} {
		if f := imagePayloadFormat([]byte(in)); f != "PNG" {
			t.Errorf("%s: imagePayloadFormat = %q, want PNG", name, f)
		}
		res := decodePreviewImage([]byte(in))
		if res.err != "" || res.img == nil {
			t.Errorf("%s: decode failed: %q", name, res.err)
			continue
		}
		if res.natural != image.Pt(20, 12) || res.format != "PNG" {
			t.Errorf("%s: got %v %s, want 20x12 PNG", name, res.natural, res.format)
		}
	}

	res := decodePreviewImage([]byte(testPNGBase64(t, 20, 12, true)))
	if res.err != "" {
		t.Fatalf("transparent png: %s", res.err)
	}
	if o, ok := res.img.(interface{ Opaque() bool }); !ok || !o.Opaque() {
		t.Errorf("a transparent image must be flattened onto an opaque backdrop")
	}

	if f := imagePayloadFormat([]byte(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte("plain text "), 20)))); f != "" {
		t.Errorf("text payload sniffed as %q", f)
	}
	if res := decodePreviewImage([]byte("not base64 at all !!!")); res.err == "" {
		t.Errorf("garbage must report an error")
	}
	if res := decodePreviewImage([]byte(base64.StdEncoding.EncodeToString([]byte("hello hello hello hello")))); res.err == "" {
		t.Errorf("non-image payload must report an error")
	}
}

func TestImagePreviewFitStaysInsideZone(t *testing.T) {
	p := imagePreview{natural: image.Pt(276, 276)}
	if got := p.fit(image.Pt(800, 600), 1); got != image.Pt(276, 276) {
		t.Errorf("an image that fits keeps its natural size, got %v", got)
	}
	if got := p.fit(image.Pt(800, 600), 1.5); got != image.Pt(414, 414) {
		t.Errorf("natural size follows the display scale, got %v", got)
	}
	if got := p.fit(image.Pt(800, 100), 1); got != image.Pt(100, 100) {
		t.Errorf("a tall image shrinks to the zone height, got %v", got)
	}
	p.natural = image.Pt(4000, 1000)
	if got := p.fit(image.Pt(400, 300), 2); got != image.Pt(400, 100) {
		t.Errorf("a wide image shrinks to the zone width keeping its ratio, got %v", got)
	}
	if got := p.fit(image.Pt(0, 300), 1); got != (image.Point{}) {
		t.Errorf("no room means nothing is drawn, got %v", got)
	}
}

func TestR3SupersededPreviewDecodeIsDroppedAndDecodesDoNotOverlap(t *testing.T) {
	first := []byte(testPNGBase64(t, 40, 30, false))
	second := []byte(testPNGBase64(t, 20, 12, false))

	if res, ok := decodePreviewImageWhile(first, func() bool { return true }); ok || res.img != nil {
		t.Errorf("a decode that is already superseded still produced an image")
	}
	calls := 0
	if res, ok := decodePreviewImageWhile(first, func() bool { calls++; return calls > 1 }); ok || res.img != nil {
		t.Errorf("a decode superseded after the size check still produced an image")
	}

	var p imagePreview
	p.reset()
	p.decoder.gate.Lock()
	p.Start(first, 1, nil)
	p.Start(second, 1, nil)
	time.Sleep(30 * time.Millisecond)
	p.poll()
	if !p.loading {
		t.Fatalf("a decode ran while another one held the gate: two full decodes can be alive at once")
	}
	p.decoder.gate.Unlock()
	deadline := time.Now().Add(5 * time.Second)
	for p.loading && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
		p.poll()
	}
	if p.loading || p.natural != image.Pt(20, 12) {
		t.Fatalf("the preview shows %v (loading=%v), want the second image 20x12", p.natural, p.loading)
	}
	time.Sleep(30 * time.Millisecond)
	if n := len(p.results); n != 0 {
		t.Errorf("%d results of superseded decodes are still queued (each holds a decoded image)", n)
	}

	p.Start(first, 1, nil)
	p.Close()
	time.Sleep(50 * time.Millisecond)
	p.poll()
	if p.Open || p.loading || p.natural != (image.Point{}) {
		t.Errorf("a closed preview kept state: open=%v loading=%v natural=%v", p.Open, p.loading, p.natural)
	}
}

func r3PNGHeader(w, h uint32) string {
	var buf bytes.Buffer
	buf.WriteString("\x89PNG\r\n\x1a\n")
	ihdr := make([]byte, 0, 17)
	ihdr = append(ihdr, "IHDR"...)
	ihdr = binary.BigEndian.AppendUint32(ihdr, w)
	ihdr = binary.BigEndian.AppendUint32(ihdr, h)
	ihdr = append(ihdr, 8, 2, 0, 0, 0)
	_ = binary.Write(&buf, binary.BigEndian, uint32(13))
	buf.Write(ihdr)
	_ = binary.Write(&buf, binary.BigEndian, crc32.ChecksumIEEE(ihdr))
	return base64.StdEncoding.EncodeToString(buf.Bytes())
}

func TestR3ImagePreviewRefusesImagesOver32Megapixels(t *testing.T) {
	if res := decodePreviewImage([]byte(r3PNGHeader(6000, 6000))); !strings.Contains(res.err, "too large") {
		t.Errorf("a 36 MP image is not refused before decoding (it needs about 144 MB, twice that when flattened): err = %q", res.err)
	}
	if res := decodePreviewImage([]byte(r3PNGHeader(5000, 5000))); strings.Contains(res.err, "too large") || res.err == "" {
		t.Errorf("a 25 MP image must pass the size check and fail only on its missing pixel data: err = %q", res.err)
	}
}

func TestR3SearchPanelDoesNotCoverThePreviewCloseButton(t *testing.T) {
	rig := newVStackRig()
	fixWindow(t, rig)
	rig.tab.RespEditor.SetText("{\n  \"image\": \"" + testPNGBase64(t, 20, 12, false) + "\"\n}")
	rig.tab.HeadersExpanded = false
	rig.frames(3)
	rig.tab.SearchBtn.Click()
	rig.frames(3)
	if !rig.tab.RespSearch.Open {
		t.Fatalf("setup: search panel not open")
	}
	rig.tab.RespCtx.Preview.Start([]byte(testPNGBase64(t, 20, 12, false)), rig.tab.RespEditor.TextGen(), nil)
	deadline := time.Now().Add(5 * time.Second)
	for rig.tab.RespCtx.Preview.loading && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
		rig.frame()
	}
	rig.frames(2)
	if !rig.tab.RespCtx.Preview.Open || rig.tab.RespCtx.Preview.loading {
		t.Fatalf("setup: preview not shown")
	}
	area := image.Rect(rig.size.X-80, rig.size.Y/2-60, rig.size.X, rig.size.Y)
	box, ok := rig.hoverBox(&rig.tab.RespCtx.Preview.CloseBtn, area, 2, 2)
	if !ok {
		t.Fatalf("with the search panel open the preview's close button cannot be reached at all")
	}
	if box.Dx() < 22 || box.Dy() < 22 {
		t.Errorf("with the search panel open only %dx%d px of the preview's 26x26 close button can be reached", box.Dx(), box.Dy())
	}
	rig.clickXY((box.Min.X+box.Max.X)/2, (box.Min.Y+box.Max.Y)/2)
	rig.frames(2)
	if rig.tab.RespCtx.Preview.Open {
		t.Errorf("a click on the close button did not close the preview")
	}
	if !rig.tab.RespSearch.Open {
		t.Errorf("closing the preview also closed the search panel")
	}
	if _, ok := rig.hoverBox(&rig.tab.RespSearch.CloseBtn, area, 3, 3); !ok {
		t.Errorf("the search panel is not back after the preview was closed")
	}
}

func marshalTab(t *testing.T, rt *RequestTab) persist.TabState {
	t.Helper()
	state := persist.AppState{Tabs: []persist.TabState{StateFromTab(rt)}}
	data, err := persist.MarshalIndentEasy(&state, "  ")
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var back persist.AppState
	if err := easyjson.Unmarshal(data, &back); err != nil {
		t.Fatalf("unmarshal: %v (%s)", err, data)
	}
	if len(back.Tabs) != 1 {
		t.Fatalf("tabs = %d, want 1", len(back.Tabs))
	}
	return back.Tabs[0]
}

func mustJSON(t *testing.T, ts *persist.TabState) []byte {
	t.Helper()
	data, err := easyjson.Marshal(ts)
	if err != nil {
		t.Fatalf("marshal tab state: %v", err)
	}
	return data
}

func bigPrettyLines(n int) string {
	var b strings.Builder
	b.Grow(n * 24)
	for i := 0; i < n; i++ {
		b.WriteString(`      "id": 123456,`)
		b.WriteByte('\n')
	}
	return b.String()
}

func TestJumpToEndPaintsOnlyTheViewport(t *testing.T) {
	rig := newRespRig(bigPrettyLines(200000), true)
	for i := 0; i < 3; i++ {
		rig.frame(time.Unix(1700000000, 0))
	}
	rig.click(40, 40, 10*time.Millisecond)

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)

	at := 50 * time.Millisecond
	rig.r.Queue(key.Event{
		Name:      key.NameEnd,
		Modifiers: key.ModShortcut,
		State:     key.Press,
	})
	rig.frame(time.Unix(1700000000, 0).Add(at))
	runtime.ReadMemStats(&after)

	if rig.v.scrollY <= 0 {
		t.Fatalf("ctrl+end did not scroll: scrollY=%d totalH=%d", rig.v.scrollY, rig.v.lastTotalH)
	}
	alloc := after.TotalAlloc - before.TotalAlloc
	if alloc > 32<<20 {
		t.Errorf("jump-to-end frame allocated %.1fMB; it must paint only the viewport", float64(alloc)/(1<<20))
	}
}
