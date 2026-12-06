package settings

import (
	"image"
	"image/color"
	"strings"
	"testing"
	"time"

	"rete/internal/ui/theme"

	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/font"
	"github.com/nanorele/gio/font/gofont"
	"github.com/nanorele/gio/gpu/headless"
	"github.com/nanorele/gio/io/input"
	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/op/clip"
	"github.com/nanorele/gio/op/paint"
	"github.com/nanorele/gio/text"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget"
	"github.com/nanorele/gio/widget/material"
)

func p4Theme() *material.Theme {
	th := material.NewTheme()
	th.Shaper = text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection()))
	return th
}

type p4Rig struct {
	r   input.Router
	now time.Time
	m   unit.Metric
	c   layout.Constraints
	ops *op.Ops
}

func newP4Rig(max image.Point) *p4Rig {
	return &p4Rig{
		now: time.Unix(1700000000, 0),
		m:   unit.Metric{PxPerDp: 1, PxPerSp: 1},
		c:   layout.Constraints{Max: max},
	}
}

func (g *p4Rig) frame(w layout.Widget) layout.Dimensions {
	g.now = g.now.Add(16 * time.Millisecond)
	g.ops = new(op.Ops)
	gtx := layout.Context{Ops: g.ops, Metric: g.m, Constraints: g.c, Source: g.r.Source(), Now: g.now}
	d := w(gtx)
	g.r.Frame(g.ops)
	return d
}

func (g *p4Rig) frames(n int, w layout.Widget) layout.Dimensions {
	var d layout.Dimensions
	for i := 0; i < n; i++ {
		d = g.frame(w)
	}
	return d
}

func (g *p4Rig) move(x, y float32, w layout.Widget) {
	g.r.Queue(pointer.Event{Kind: pointer.Move, Position: f32.Pt(x, y), Source: pointer.Mouse})
	g.frames(3, w)
}

func (g *p4Rig) press(x, y float32, w layout.Widget) {
	g.r.Queue(pointer.Event{Kind: pointer.Press, Position: f32.Pt(x, y), Buttons: pointer.ButtonPrimary, Source: pointer.Mouse})
	g.frame(w)
}

func (g *p4Rig) dragTo(x, y float32, w layout.Widget) {
	g.r.Queue(pointer.Event{Kind: pointer.Move, Position: f32.Pt(x, y), Buttons: pointer.ButtonPrimary, Source: pointer.Mouse})
	g.frame(w)
}

func (g *p4Rig) release(x, y float32, w layout.Widget) {
	g.r.Queue(pointer.Event{Kind: pointer.Release, Position: f32.Pt(x, y), Source: pointer.Mouse})
	g.frames(2, w)
}

func (g *p4Rig) shot(t *testing.T, sz image.Point) *image.RGBA {
	t.Helper()
	return p4Render(t, sz, g.ops)
}

func p4Render(t *testing.T, sz image.Point, ops *op.Ops) *image.RGBA {
	t.Helper()
	win, err := headless.NewWindow(sz.X, sz.Y)
	if err != nil {
		t.Skipf("headless GPU backend unavailable: %v", err)
	}
	defer win.Release()
	if err := win.Frame(ops); err != nil {
		t.Fatalf("frame: %v", err)
	}
	img := image.NewRGBA(image.Rectangle{Max: win.Size()})
	if err := win.Screenshot(img); err != nil {
		t.Fatalf("screenshot: %v", err)
	}
	return img
}

func p4LabelSize(g *p4Rig, th *material.Theme, size unit.Sp, bold bool, txt string) image.Point {
	gtx := layout.Context{Ops: new(op.Ops), Metric: g.m, Constraints: layout.Constraints{Max: image.Pt(1<<20, 1<<20)}}
	lbl := material.Label(th, size, txt)
	if bold {
		lbl.Font.Weight = font.Bold
	}
	lbl.MaxLines = 1
	return lbl.Layout(gtx).Size
}

func TestP4SwatchShowsTranslucentColourOverFixedBacking(t *testing.T) {
	rig := newEditorRig(t, image.Pt(1000, 700))
	rig.frame()
	th := p4Theme()
	idx := -1
	var col color.NRGBA
	pal := theme.PaletteFor(rig.e.Draft.Theme, rig.e.Draft.CustomThemes)
	for i, entry := range theme.PaletteColorTable {
		if c := entry.GetBase(pal); c.A > 0 && c.A < 200 {
			idx, col = i, c
			break
		}
	}
	if idx < 0 {
		t.Skip("the active palette has no translucent colour")
	}
	g := newP4Rig(image.Pt(600, 60))
	w := themeColorRow(th, rig.e, idx)
	d := g.frames(2, w)
	sz := image.Pt(600, d.Size.Y)
	cx, cy := 10, d.Size.Y/2
	idle := g.shot(t, sz).RGBAAt(cx, cy)

	g.move(float32(cx), float32(cy), w)
	if !rig.e.ThemeColorSwatchBtns[idx].Hovered() {
		t.Fatal("setup: the swatch must be hovered")
	}
	hot := g.shot(t, sz).RGBAAt(cx, cy)
	if idle != hot {
		t.Errorf("a translucent swatch (%s, %v) must not change tint on hover: idle %v, hovered %v", theme.PaletteColorTable[idx].Label, col, idle, hot)
	}

	ref := new(op.Ops)
	paint.FillShape(ref, theme.Bg, clip.Rect{Max: image.Pt(8, 8)}.Op())
	paint.FillShape(ref, col, clip.Rect{Max: image.Pt(8, 8)}.Op())
	if want := p4Render(t, image.Pt(8, 8), ref).RGBAAt(4, 4); idle != want {
		t.Errorf("the swatch must show the colour as it looks over the page background: got %v, want %v", idle, want)
	}
}

func TestP4CustomTileStaysHoveredOnItsDeleteButton(t *testing.T) {
	th := p4Theme()
	var btn, del widget.Clickable
	const tileW, tileH = 150, 90
	sz := image.Pt(tileW, tileH)
	w := themeTileFixedCustom(th, &btn, &del, theme.Registry[0], false, true, tileW, tileH, false)
	g := newP4Rig(sz)
	g.frames(2, w)
	idle := g.shot(t, sz).RGBAAt(0, tileH/2)

	g.move(tileW/2, 70, w)
	if !btn.Hovered() {
		t.Fatal("setup: the tile must be hovered")
	}
	body := g.shot(t, sz).RGBAAt(0, tileH/2)
	if body == idle {
		t.Fatal("setup: a hovered tile must change its border")
	}

	g.move(tileW-14, 14, w)
	if !del.Hovered() {
		t.Fatal("setup: the pointer must be on the tile's delete button")
	}
	onX := g.shot(t, sz).RGBAAt(0, tileH/2)
	if onX != body {
		t.Errorf("the tile must keep its hover border while the pointer is on its x: border %v, hovered border %v, idle %v", onX, body, idle)
	}
}

func TestP4BasedOnTilesHoverAndDpRing(t *testing.T) {
	if len(theme.Registry) < 2 {
		t.Skip("needs two base themes")
	}
	rig := newEditorRig(t, image.Pt(1000, 700))
	rig.frame()
	rig.host.Theme = p4Theme()
	rig.e.NewThemeBaseID = theme.Registry[0].ID
	w := func(gtx layout.Context) layout.Dimensions { return rig.e.layoutBaseThemePicker(gtx, rig.host) }

	g := newP4Rig(image.Pt(600, 200))
	g.m = unit.Metric{PxPerDp: 2, PxPerSp: 2}
	d := g.frames(2, w)
	sz := image.Pt(600, d.Size.Y)
	img := g.shot(t, sz)
	midY := 40
	edge, ring, inside := img.RGBAAt(1, midY), img.RGBAAt(3, midY), img.RGBAAt(9, midY)
	if ring != edge || ring == inside {
		t.Errorf("the selected base tile's ring must be 2dp (4px at 2x): edge %v, 3px in %v, tile fill %v", edge, ring, inside)
	}

	second := -1
	for x := 0; x < 600 && second < 0; x++ {
		g.r.Queue(pointer.Event{Kind: pointer.Move, Position: f32.Pt(float32(x), float32(midY)), Source: pointer.Mouse})
		g.frame(w)
		if rig.e.NewThemeBaseBtns[1].Hovered() {
			second = x
		}
	}
	if second < 0 {
		t.Fatal("setup: could not find the second base tile")
	}
	g.move(-50, -50, w)
	if rig.e.NewThemeBaseBtns[1].Hovered() {
		t.Fatal("setup: the pointer must have left the tile")
	}
	idle := g.shot(t, sz).RGBAAt(second, midY)
	g.move(float32(second+40), float32(midY), w)
	if !rig.e.NewThemeBaseBtns[1].Hovered() {
		t.Fatal("setup: the second base tile must be hovered")
	}
	hot := g.shot(t, sz).RGBAAt(second, midY)
	if hot == idle {
		t.Errorf("a hovered base tile must show hover feedback like the main theme tiles, border stayed %v", idle)
	}
}

func p4HeadersField(th *material.Theme, ed *widget.Editor) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Max = image.Pt(480, 240)
		gtx.Constraints.Min = image.Pt(0, 96)
		return multiLineField(gtx, th, ed, "Accept: application/json", unit.Sp(13))
	}
}

func TestP4DefaultHeadersBoxFocusesAndShowsTextCursor(t *testing.T) {
	th := p4Theme()
	var ed widget.Editor
	w := p4HeadersField(th, &ed)
	g := newP4Rig(image.Pt(480, 240))
	sz := g.frames(2, w).Size
	if sz.X != 480 || sz.Y < 96 {
		t.Fatalf("setup: an empty field is 480px wide and at least 96px tall, got %v", sz)
	}
	idle := g.shot(t, sz).RGBAAt(0, 48)

	g.move(2, 48, w)
	if got := g.r.Cursor(); got != pointer.CursorText {
		t.Errorf("the field's padding ring must show the text cursor, got %v", got)
	}
	g.press(2, 48, w)
	g.release(2, 48, w)
	if !g.r.Source().Focused(&ed) {
		t.Fatal("a click on the field's padding ring must focus the editor")
	}
	focused := g.shot(t, sz).RGBAAt(0, 48)
	if focused == idle {
		t.Errorf("a focused multi-line field must turn its border to the accent colour, border stayed %v", idle)
	}
}

func TestP4DefaultHeadersScrollIndicator(t *testing.T) {
	th := p4Theme()
	var ed widget.Editor
	w := p4HeadersField(th, &ed)
	g := newP4Rig(image.Pt(480, 240))
	g.frames(2, w)
	ed.SetText(strings.Repeat("X-Header: value\n", 60))
	ed.SetCaret(0, 0)
	d := g.frames(3, w)
	if d.Size.Y != 240 {
		t.Fatalf("setup: 60 lines must hit the 240px cap, got %d", d.Size.Y)
	}
	if ed.GetScrollBounds().Max.Y <= 0 {
		t.Fatal("setup: the text must overflow the field")
	}
	x := float32(480 - 6 - 5)
	g.press(x, 20, w)
	g.dragTo(x, 80, w)
	g.dragTo(x, 150, w)
	g.release(x, 150, w)
	if got := ed.GetScrollY(); got <= 0 {
		t.Errorf("dragging the scroll indicator of an overflowing field must scroll it, scroll offset %d", got)
	}
}

func TestP4DefaultHeadersTabDoesNotTypeATab(t *testing.T) {
	th := p4Theme()
	var ed widget.Editor
	w := p4HeadersField(th, &ed)
	g := newP4Rig(image.Pt(480, 240))
	g.frames(2, w)
	ed.SetText("Accept: a")
	g.r.Source().Execute(key.FocusCmd{Tag: &ed})
	g.frames(2, w)
	g.r.Queue(key.Event{Name: key.NameTab, State: key.Press}, key.Event{Name: key.NameTab, State: key.Release})
	g.frames(2, w)
	if got := ed.Text(); got != "Accept: a" {
		t.Errorf("Tab in the default headers field must move focus, not type: %q", got)
	}
}

func TestP4StepperAndGridGapsAreEqual(t *testing.T) {
	th := p4Theme()
	var dec, inc widget.Clickable
	var ed widget.Editor
	ed.SingleLine = true
	g := newP4Rig(image.Pt(600, 100))
	d := g.frames(2, stepperEditableRow(th, &dec, &inc, &ed, ""))
	if want := 28 + 8 + 80 + 8 + 28; d.Size.X != want {
		t.Errorf("a stepper without a unit label must have equal 8dp gaps on both sides of the field: row width %d, want %d", d.Size.X, want)
	}

	rig := newEditorRig(t, image.Pt(1000, 700))
	rig.frame()
	narrow := newP4Rig(image.Pt(60, 4000))
	m := narrow.frames(2, func(gtx layout.Context) layout.Dimensions { return methodGrid(th, rig.e, gtx) })
	a := narrow.frames(2, func(gtx layout.Context) layout.Dimensions { return acceptEncodingGrid(th, rig.e, gtx) })
	if len(Methods) == len(acceptEncodingOptions) && m.Size.Y != a.Size.Y {
		t.Errorf("the method grid and the encoding grid must use the same tile gap: single-column heights %d vs %d", m.Size.Y, a.Size.Y)
	}
}

func TestP4StepperGlyphBoxGrowsWithTextSize(t *testing.T) {
	th := p4Theme()
	for _, sp := range []float32{1, 20.0 / 14, 2} {
		var btn widget.Clickable
		g := newP4Rig(image.Pt(400, 400))
		g.m = unit.Metric{PxPerDp: 1, PxPerSp: sp}
		d := g.frames(2, stepperBtn(th, &btn, "+"))
		lbl := p4LabelSize(g, th, unit.Sp(14), true, "+")
		if d.Size.Y < lbl.Y || d.Size.X < lbl.X {
			t.Errorf("PxPerSp %.2f: the stepper box %v must contain its glyph %v", sp, d.Size, lbl)
		}
		if sp == 1 && d.Size != image.Pt(28, 28) {
			t.Errorf("at the default text size the stepper box must stay 28x28, got %v", d.Size)
		}
	}
}

func TestP4ThemeTilesGrowWithTextSize(t *testing.T) {
	rig := newEditorRig(t, image.Pt(1000, 700))
	rig.frame()
	th := p4Theme()
	rig.host.Theme = th
	grid := func(gtx layout.Context) layout.Dimensions { return themeGrid(th, rig.e, gtx) }
	base := func(gtx layout.Context) layout.Dimensions { return rig.e.layoutBaseThemePicker(gtx, rig.host) }

	def := newP4Rig(image.Pt(1<<16, 4000))
	if d := def.frames(2, grid); d.Size.Y != 90+10 {
		t.Errorf("at the default text size the theme tiles must stay 90dp tall, grid height %d", d.Size.Y)
	}
	if d := def.frames(2, base); d.Size.Y != 40+6 {
		t.Errorf("at the default text size the base tiles must stay 40dp tall, picker height %d", d.Size.Y)
	}

	for _, sp := range []float32{20.0 / 14, 2} {
		g := newP4Rig(image.Pt(1<<16, 4000))
		g.m = unit.Metric{PxPerDp: 1, PxPerSp: sp}
		d := g.frames(2, grid)
		plus := p4LabelSize(g, th, unit.Sp(28), false, "+")
		name := p4LabelSize(g, th, unit.Sp(11), false, "New theme")
		if tileH := d.Size.Y - 10; tileH < plus.Y+name.Y {
			t.Errorf("PxPerSp %.2f: the New theme tile (%dpx) must be tall enough for its \"+\" (%d) and caption (%d)", sp, tileH, plus.Y, name.Y)
		}

		bd := g.frames(2, base)
		n := len(theme.Registry)
		tileW := (bd.Size.X - (n-1)*6) / n
		for _, td := range theme.Registry {
			lgtx := layout.Context{Ops: new(op.Ops), Metric: g.m, Constraints: layout.Constraints{Max: image.Pt(tileW, 1<<20)}}
			if lh := material.Label(th, unit.Sp(11), td.Name).Layout(lgtx).Size.Y; lh > bd.Size.Y-6 {
				t.Errorf("PxPerSp %.2f: base tile %q is %dx%dpx but its wrapped name is %dpx tall", sp, td.Name, tileW, bd.Size.Y-6, lh)
			}
		}
	}
}

func (rig *editorRig) p4FindHover(b *widget.Clickable, x0, x1, y0, y1 float32) bool {
	for y := y0; y < y1; y += 4 {
		for x := x0; x < x1; x += 6 {
			rig.r.Queue(pointer.Event{Kind: pointer.Move, Position: f32.Pt(x, y), Source: pointer.Mouse})
			rig.frame()
			if b.Hovered() {
				return true
			}
		}
	}
	return false
}

func TestP4StepperAtItsBoundIsNotClickable(t *testing.T) {
	rig := newEditorRig(t, image.Pt(1000, 700))
	rig.e.Category = 1
	rig.e.Draft.UITextSize = 28
	rig.frames(2)
	if !rig.p4FindHover(&rig.e.UISizeDec, 250, 300, 60, 200) {
		t.Fatal("setup: the \"-\" of the UI text size stepper must be reachable")
	}
	if rig.p4FindHover(&rig.e.UISizeInc, 250, 480, 60, 160) {
		t.Error("at the maximum value the \"+\" of a stepper does nothing, it must not react as a button")
	}
	rig.e.Draft.UITextSize = 10
	rig.frames(2)
	if rig.p4FindHover(&rig.e.UISizeDec, 250, 300, 60, 160) {
		t.Error("at the minimum value the \"-\" of a stepper does nothing, it must not react as a button")
	}
	if !rig.p4FindHover(&rig.e.UISizeInc, 250, 480, 60, 200) {
		t.Error("below the maximum the \"+\" must stay clickable")
	}
}

func TestP4ColourResetWithoutOverrideIsNotClickable(t *testing.T) {
	rig := newEditorRig(t, image.Pt(1000, 700))
	rig.frame()
	th := p4Theme()
	g := newP4Rig(image.Pt(600, 60))
	w := themeColorRow(th, rig.e, 0)
	d := g.frames(2, w)
	x, y := float32(600-11), float32(d.Size.Y/2)
	g.move(x, y, w)
	if rig.e.ThemeColorResetBtns[0].Hovered() {
		t.Error("the reset button of a colour without an override does nothing, it must not react as a button")
	}
	g.move(-20, -20, w)
	rig.e.putThemeOverride(0, "#111111")
	rig.e.ThemeColorEditors[0].SetText("#111111")
	g.frames(2, w)
	g.move(x, y, w)
	if !rig.e.ThemeColorResetBtns[0].Hovered() {
		t.Fatal("the reset button of an overridden colour must be clickable")
	}
	if got := g.r.Cursor(); got != pointer.CursorPointer {
		t.Errorf("an active reset button must show the hand cursor, got %v", got)
	}

	sw := syntaxColorRow(th, rig.e, 0)
	g2 := newP4Rig(image.Pt(600, 60))
	g2.frames(2, sw)
	g2.move(x, y, sw)
	if rig.e.SyntaxResetBtns[0].Hovered() {
		t.Error("the reset button of a syntax colour without an override must not react as a button")
	}
}

func TestP4ResetAllWithoutOverridesIsNotClickable(t *testing.T) {
	rig := newEditorRig(t, image.Pt(1000, 2000))
	rig.e.Category = 0
	rig.frames(2)
	find := func() bool {
		for y := float32(40); y < 2000; y += 3 {
			rig.r.Queue(pointer.Event{Kind: pointer.Move, Position: f32.Pt(950, y), Source: pointer.Mouse})
			rig.frame()
			if rig.e.ThemeColorResetAllBtn.Hovered() {
				return true
			}
		}
		return false
	}
	if find() {
		t.Error("\"Reset all\" with no colour overrides does nothing, it must not react as a button")
	}
	rig.e.putThemeOverride(0, "#111111")
	rig.e.ThemeColorEditors[0].SetText("#111111")
	rig.frames(2)
	if !find() {
		t.Error("\"Reset all\" must be clickable once a colour is overridden")
	}
}
