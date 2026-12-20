package settings

import (
	"image"
	"image/color"
	"strconv"
	"strings"
	"testing"
	"time"

	"rete/internal/model"
	"rete/internal/persist"
	"rete/internal/ui/colorpicker"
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

func TestAuditResetAllClearsSyntax(t *testing.T) {
	rig := newEditorRig(t, image.Pt(1000, 20000))
	rig.e.Category = 0
	rig.e.ThemeColorsExpanded = true
	rig.frames(2)
	rig.e.putThemeOverride(0, "#111111")
	rig.e.putOverride(0, "#222222")
	rig.e.SyntaxOverrideEditors[0].SetText("#222222")
	rig.frame()
	rig.clickN(&rig.e.ThemeColorResetAllBtn, 1)
	if rig.e.Draft.SyntaxOverrides != nil {
		t.Errorf("Reset all in the colours header must also drop the syntax overrides listed under it, got %+v", rig.e.Draft.SyntaxOverrides)
	}
	if got := rig.e.SyntaxOverrideEditors[0].Text(); got != "" {
		t.Errorf("syntax editor not cleared: %q", got)
	}
}

func TestAuditHTTPGridsWrapWhenNarrow(t *testing.T) {
	rig := newEditorRig(t, image.Pt(1000, 4000))
	gtx := rig.gtx()
	gtx.Constraints = layout.Constraints{Max: image.Pt(200, 4000)}
	if d := methodGrid(rig.host.Theme, rig.e, gtx); d.Size.Y <= 28 {
		t.Errorf("8 method tiles in 200px must wrap to several rows, grid height %d", d.Size.Y)
	}
	if d := acceptEncodingGrid(rig.host.Theme, rig.e, gtx); d.Size.Y <= 28 {
		t.Errorf("8 encoding tiles in 200px must wrap to several rows, grid height %d", d.Size.Y)
	}
	gtx.Constraints = layout.Constraints{Max: image.Pt(900, 4000)}
	if d := methodGrid(rig.host.Theme, rig.e, gtx); d.Size.Y != 28 || d.Size.X != 900 {
		t.Errorf("a wide method grid must stay on one full-width row, got %v", d.Size)
	}
}

func TestAuditCustomThemeDeleteStaysInTile(t *testing.T) {
	th := material.NewTheme()
	var btn, del widget.Clickable
	gtx := layout.Context{
		Ops:         new(op.Ops),
		Metric:      unit.Metric{PxPerDp: 2, PxPerSp: 2},
		Constraints: layout.Constraints{Max: image.Pt(2000, 2000)},
	}
	const tileW, tileH = 280, 144
	d := themeTileFixedCustom(th, &btn, &del, theme.Registry[0], false, true, tileW, tileH, false)(gtx)
	if d.Size.X != tileW {
		t.Errorf("at 2x scale the delete button must stay inside the %dpx tile, the tile stack is %dpx wide", tileW, d.Size.X)
	}
}

func TestAuditCreateThemeOnEnter(t *testing.T) {
	rig := newEditorRig(t, image.Pt(1000, 4000))
	rig.frame()
	rig.clickN(&rig.e.NewThemeBtn, 1)
	rig.frames(2)
	rig.e.NewThemeNameEditor.SetText("Ocean")
	rig.r.Source().Execute(key.FocusCmd{Tag: &rig.e.NewThemeNameEditor})
	rig.frames(2)
	rig.r.Queue(key.Event{Name: key.NameReturn, State: key.Press}, key.Event{Name: key.NameReturn, State: key.Release})
	rig.frames(2)
	if len(rig.e.Draft.CustomThemes) != 1 {
		t.Fatalf("Enter in the name field must create the theme, custom themes = %d", len(rig.e.Draft.CustomThemes))
	}
	if rig.e.NewThemeDialogOpen {
		t.Error("creating a theme must close the dialog")
	}
}

func TestAuditStepperFocusMapReset(t *testing.T) {
	cur := model.DefaultSettings()
	e := NewEditor(cur)
	intStepperUpdate(makeGtx(200, 30), &e.UISizeEditor, 14, 10, 28)
	if len(stepperWasFocused) == 0 {
		t.Fatal("setup: the stepper must be tracked")
	}
	NewEditor(cur)
	if n := len(stepperWasFocused); n != 0 {
		t.Errorf("a new settings editor must not keep the editors of the previous one alive, %d tracked", n)
	}
}

func TestAuditCreateThemeEmptyNameShowsHint(t *testing.T) {
	rig := newEditorRig(t, image.Pt(1000, 4000))
	rig.frame()
	rig.clickN(&rig.e.NewThemeBtn, 1)
	rig.clickN(&rig.e.NewThemeCreateBtn, 1)
	if !rig.e.NewThemeNameMissing {
		t.Fatal("Create with an empty name must flag the missing name")
	}
	if len(rig.e.Draft.CustomThemes) != 0 || !rig.e.NewThemeDialogOpen {
		t.Fatal("Create with an empty name must keep the dialog open and add nothing")
	}
	rig.e.NewThemeNameEditor.SetText("Ocean")
	rig.clickN(&rig.e.NewThemeCreateBtn, 1)
	if len(rig.e.Draft.CustomThemes) != 1 || rig.e.NewThemeNameMissing {
		t.Errorf("a named theme must be created and the hint cleared, themes=%d missing=%v", len(rig.e.Draft.CustomThemes), rig.e.NewThemeNameMissing)
	}
}

func (rig *editorRig) move(x, y float32) {
	rig.r.Queue(pointer.Event{Kind: pointer.Move, Position: f32.Pt(x, y), Source: pointer.Mouse})
	rig.frame()
	rig.frame()
}

func TestF3NewThemeFormScrollsIntoViewAndFocuses(t *testing.T) {
	rig := newEditorRig(t, image.Pt(1000, 360))
	rig.e.Category = 0
	rig.frames(2)
	rig.clickN(&rig.e.NewThemeBtn, 1)
	rig.frames(3)
	if !rig.e.NewThemeDialogOpen {
		t.Fatal("setup: the form must be open")
	}
	if !rig.r.Source().Focused(&rig.e.NewThemeNameEditor) {
		t.Error("opening the new-theme form must focus its name field")
	}
	if rig.e.ContentList.Position.First == 0 && rig.e.ContentList.Position.Offset == 0 {
		t.Error("in a 360px window the form opens below the fold, the list must scroll to it")
	}
}

func TestF3ResetNeedsConfirmAndKeepsCustomThemes(t *testing.T) {
	rig := newEditorRig(t, image.Pt(800, 600))
	rig.e.Draft.UITextSize = 27
	rig.e.Draft.CustomThemes = []model.CustomTheme{{ID: "custom-a", Name: "A", BasedOn: "dark"}}
	rig.frame()
	rig.clickN(&rig.e.ResetBtn, 1)
	if rig.e.Draft.UITextSize != 27 {
		t.Fatal("the first click on Reset to defaults must only ask for confirmation")
	}
	rig.clickN(&rig.e.ResetBtn, 1)
	def := model.DefaultSettings()
	if rig.e.Draft.UITextSize != def.UITextSize {
		t.Fatalf("the confirming click must reset, UITextSize = %d", rig.e.Draft.UITextSize)
	}
	if len(rig.e.Draft.CustomThemes) != 1 {
		t.Errorf("Reset to defaults must keep user-created themes, got %d", len(rig.e.Draft.CustomThemes))
	}
}

func TestF3CustomThemeDeleteConfirmsAndFallsBackToBase(t *testing.T) {
	rig := newEditorRig(t, image.Pt(1000, 4000))
	rig.e.Draft.CustomThemes = []model.CustomTheme{{ID: "custom-b", Name: "B", BasedOn: "light"}}
	rig.e.Draft.Theme = "custom-b"
	rig.e.Draft.ThemeOverrides = map[string]model.ThemeColorOverride{"custom-b": {}}
	rig.e.Draft.SyntaxOverrides = map[string]model.ThemeSyntaxOverride{"custom-b": {}}
	rig.frames(2)
	rig.clickN(&rig.e.CustomThemeDelBtns[0], 1)
	if len(rig.e.Draft.CustomThemes) != 1 {
		t.Fatal("the first click on a theme's delete button must only ask for confirmation")
	}
	rig.clickN(&rig.e.CustomThemeDelBtns[0], 1)
	if len(rig.e.Draft.CustomThemes) != 0 {
		t.Fatal("the confirming click must delete the theme")
	}
	if rig.e.Draft.Theme != "light" {
		t.Errorf("deleting the active custom theme must fall back to its base theme, got %q", rig.e.Draft.Theme)
	}
	if _, ok := rig.e.Draft.ThemeOverrides["custom-b"]; ok {
		t.Error("the deleted theme's colour overrides must be dropped")
	}
	if _, ok := rig.e.Draft.SyntaxOverrides["custom-b"]; ok {
		t.Error("the deleted theme's syntax overrides must be dropped")
	}
}

func TestF3EscClosesFormAndPicker(t *testing.T) {
	rig := newEditorRig(t, image.Pt(1000, 4000))
	rig.frame()
	esc := func() {
		rig.r.Queue(key.Event{Name: key.NameEscape, State: key.Press}, key.Event{Name: key.NameEscape, State: key.Release})
		rig.frames(2)
	}
	rig.clickN(&rig.e.NewThemeBtn, 1)
	rig.frames(2)
	esc()
	if rig.e.NewThemeDialogOpen {
		t.Error("Esc must close the new-theme form")
	}
	rig.e.ColorPicker.Open(colorpicker.KindTheme, 0, color.NRGBA{R: 10, G: 20, B: 30, A: 255}, colorpicker.Anchor{X: 100, Y: 100})
	rig.frames(2)
	esc()
	if rig.e.ColorPicker.IsOpen() {
		t.Error("Esc must close the colour picker")
	}
}

func TestF3SwitchLabelToggles(t *testing.T) {
	rig := newEditorRig(t, image.Pt(1000, 700))
	rig.e.Category = 0
	rig.frames(2)
	hit := false
	for y := float32(40); y < 700 && !hit; y += 4 {
		for _, x := range []float32{330, 380, 430} {
			rig.move(x, y)
			if rig.e.HideTabBar.Hovered() {
				hit = true
				break
			}
		}
	}
	if !hit {
		t.Error("the title and hint of a switch row must be part of the switch's click target")
	}
}

func TestF3SettingsButtonsShowHand(t *testing.T) {
	rig := newEditorRig(t, image.Pt(1000, 700))
	rig.frames(2)
	found := false
	for y := float32(40); y < 400 && !found; y += 4 {
		rig.move(60, y)
		found = rig.e.CategoryBtn[1].Hovered()
	}
	if !found {
		t.Fatal("setup: could not find the second category button")
	}
	if got := rig.r.Cursor(); got != pointer.CursorPointer {
		t.Errorf("a settings category button must show the hand cursor, got %v", got)
	}
}

func TestF3TilesGrowWithTextSize(t *testing.T) {
	rig := newEditorRig(t, image.Pt(1000, 700))
	gtx := rig.gtx()
	gtx.Metric = unit.Metric{PxPerDp: 1, PxPerSp: 2.5}
	gtx.Constraints = layout.Constraints{Max: image.Pt(900, 4000)}
	if d := methodGrid(rig.host.Theme, rig.e, gtx); d.Size.Y < gtx.Sp(unit.Sp(11))+8 {
		t.Errorf("at a large UI text size the method tiles must be tall enough for their label (%dpx line), tile height %d", gtx.Sp(unit.Sp(11)), d.Size.Y)
	}
	_ = theme.Registry
}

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

func TestSettingsColoursAreReadableOnEveryTheme(t *testing.T) {
	th := material.NewTheme()
	t.Cleanup(func() { Apply(th, model.AppSettings{Theme: "dark"}) })
	var fails []string
	for _, def := range theme.Registry {
		Apply(th, model.AppSettings{Theme: def.ID})
		check := func(what string, fg, bg color.NRGBA, min float32) {
			bg.A = 255
			if got := theme.ContrastRatio(fg, bg); got < min {
				fails = append(fails, padRight(def.ID, 20)+" "+padRight(what, 46)+" "+strconv.FormatFloat(float64(got), 'f', 2, 32)+" < "+strconv.FormatFloat(float64(min), 'f', 1, 32)+" ("+nrgbaText(fg)+" on "+nrgbaText(bg)+")")
			}
		}
		check("category", theme.FgMuted, theme.Bg, theme.TextContrast)
		check("hovered category", theme.FgMuted, theme.BgSecondary, theme.TextContrast)
		check("active category", th.Fg, theme.BgHover, theme.TextContrast)
		check("header button", th.Fg, theme.Border, theme.TextContrast)
		check("hovered header button", th.Fg, theme.BorderLight, theme.TextContrast)
		check("armed reset button", theme.DangerFg, theme.Danger, theme.TextContrast)
		check("hovered armed reset button", theme.DangerFg, dangerHoverFill(), theme.TextContrast)
		for _, m := range Methods {
			check("default method "+m, theme.MethodColor(m), theme.BgField, theme.TextContrast)
		}
		check("option chip", theme.Fg, theme.BgField, theme.TextContrast)
		check("selected option border on Bg", selectedBorderColor(), theme.Bg, theme.IconContrast)
		check("selected option border on BgField", selectedBorderColor(), theme.BgField, theme.IconContrast)
		check("spoiler chevron on hover", theme.FgMuted, theme.BgHover, theme.IconContrast)
		check("Reset all", theme.FgMuted, theme.Bg, theme.TextContrast)
		check("Reset all hovered", resetHoverTextColor(), theme.BgHover, theme.TextContrast)
		check("colour reset icon", theme.FgMuted, theme.BgField, theme.IconContrast)
		check("colour reset icon hovered", theme.FgMuted, theme.BgHover, theme.IconContrast)
		check("hint", theme.FgMuted, theme.Bg, theme.TextContrast)
		check("multi-line placeholder", theme.FgDim, theme.BgField, theme.TextContrast)
		check("focused multi-line border", theme.FocusRing, theme.BgField, theme.IconContrast)
		check("new theme name error", theme.DangerText, theme.Bg, theme.TextContrast)
		check("new theme tile caption", theme.FgMuted, theme.BgField, theme.TextContrast)
		check("tile delete icon", theme.FgMuted, theme.BgField, theme.IconContrast)
		check("armed tile delete icon", theme.DangerFg, theme.Danger, theme.IconContrast)
		for _, tile := range theme.Registry {
			check("tile label of "+tile.ID, tileLabelColor(tile.Palette), tile.Palette.Bg, theme.TextContrast)
		}
	}
	customs := []model.CustomTheme{
		{ID: "c-grey", Name: "grey on grey", BasedOn: "dark", Palette: model.ThemeColorOverride{Bg: "#404040", Fg: "#505050"}},
		{ID: "c-light", Name: "light on light", BasedOn: "light", Palette: model.ThemeColorOverride{Bg: "#f0f0f0", Fg: "#e0e0e0"}},
		{ID: "c-mid", Name: "mid", BasedOn: "nord", Palette: model.ThemeColorOverride{Bg: "#808080", Fg: "#909090"}},
	}
	for _, c := range customs {
		p := theme.PaletteFor(c.ID, customs)
		if got := theme.ContrastRatio(tileLabelColor(p), p.Bg); got < theme.TextContrast {
			fails = append(fails, padRight(c.ID, 20)+" tile label "+strconv.FormatFloat(float64(got), 'f', 2, 32)+" < "+strconv.FormatFloat(float64(float32(theme.TextContrast)), 'f', 1, 32)+" ("+nrgbaText(tileLabelColor(p))+" on "+nrgbaText(p.Bg)+")")
		}
		Apply(th, model.AppSettings{Theme: c.ID, CustomThemes: customs})
		if got := theme.ContrastRatio(th.Fg, th.Bg); got < theme.OverrideContrast-0.01 {
			fails = append(fails, padRight(c.ID, 20)+" applied text "+strconv.FormatFloat(float64(got), 'f', 2, 32)+" < "+strconv.FormatFloat(float64(float32(theme.OverrideContrast)), 'f', 1, 32)+" ("+nrgbaText(th.Fg)+" on "+nrgbaText(th.Bg)+")")
		}
	}
	if len(fails) > 0 {
		t.Errorf("%d unreadable pairs:\n%s", len(fails), strings.Join(fails, "\n"))
	}
}

func TestEditorCompactMenusRoundTrip(t *testing.T) {
	cur := model.DefaultSettings()
	cur.CompactMenus = true
	e := NewEditor(cur)
	if !e.CompactMenus.Value {
		t.Error("NewEditor should seed CompactMenus from current settings")
	}

	e.CompactMenus.Value = false
	host := &Host{Current: &cur, OnSave: func() {}}
	e.Apply(host)
	if cur.CompactMenus {
		t.Error("Apply should write the switch value back into settings")
	}

	e.Reset()
	if e.CompactMenus.Value != model.DefaultSettings().CompactMenus {
		t.Error("Reset should restore the default menu padding")
	}
}

func makeGtx(w, h int) layout.Context {
	return layout.Context{
		Ops:         new(op.Ops),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(w, h)),
	}
}

func newTestHost() (*Host, *model.AppSettings, *int, *int) {
	resetCalls := 0
	saveCalls := 0
	cur := model.DefaultSettings()
	open := true
	h := &Host{
		Theme:   material.NewTheme(),
		Current: &cur,
		Open:    &open,
		OnClose: func() { resetCalls++ },
		OnSave:  func() { saveCalls++ },
	}
	return h, &cur, &resetCalls, &saveCalls
}

func TestConnsStep(t *testing.T) {
	cases := []struct{ in, want int }{
		{0, 1}, {5, 1}, {9, 1},
		{10, 10}, {50, 10}, {99, 10},
		{100, 50}, {500, 50}, {999, 50},
		{1000, 100}, {5000, 100}, {99999, 100},
	}
	for _, c := range cases {
		if got := connsStep(c.in); got != c.want {
			t.Errorf("connsStep(%d) = %d, want %d", c.in, got, c.want)
		}
	}
}

func TestTimeoutStep(t *testing.T) {
	cases := []struct{ in, want int }{
		{0, 1}, {5, 1}, {9, 1},
		{10, 5}, {30, 5}, {59, 5},
		{60, 30}, {200, 30}, {299, 30},
		{300, 60}, {1000, 60}, {3600, 60},
	}
	for _, c := range cases {
		if got := timeoutStep(c.in); got != c.want {
			t.Errorf("timeoutStep(%d) = %d, want %d", c.in, got, c.want)
		}
	}
}

func TestNewEditor_Populates(t *testing.T) {
	cur := model.DefaultSettings()
	cur.UserAgent = "TestUA/1"
	cur.Proxy = "http://proxy"
	cur.HideTabBar = true
	cur.VerifySSL = true
	cur.DefaultHeaders = []model.DefaultHeader{{Key: "X-A", Value: "1"}}
	cur.AutoFormatJSON = true
	cur.BracketPairColorization = true
	e := NewEditor(cur)
	if e == nil {
		t.Fatal("NewEditor returned nil")
	}
	if e.UserAgentEditor.Text() != "TestUA/1" {
		t.Errorf("UserAgent editor text = %q", e.UserAgentEditor.Text())
	}
	if e.ProxyEditor.Text() != "http://proxy" {
		t.Errorf("Proxy editor text = %q", e.ProxyEditor.Text())
	}
	if !e.HideTabBar.Value {
		t.Error("HideTabBar.Value should be true")
	}
	if !e.VerifySSL.Value {
		t.Error("VerifySSL.Value should be true")
	}
	if !e.AutoFormatJSON.Value {
		t.Error("AutoFormatJSON.Value should be true")
	}
	if !e.BracketPairColorization.Value {
		t.Error("BracketPairColorization.Value should be true")
	}
	if e.DefaultHdrEdit.Text() != "X-A: 1" {
		t.Errorf("DefaultHdrEdit text = %q", e.DefaultHdrEdit.Text())
	}
	if !e.initialized {
		t.Error("initialized should be true")
	}
	if got := len(e.CategoryBtn); got != len(settingsCategories) {
		t.Errorf("CategoryBtn len = %d, want %d", got, len(settingsCategories))
	}
	if got := len(e.ThemeBtns); got != len(theme.Registry) {
		t.Errorf("ThemeBtns len = %d, want %d", got, len(theme.Registry))
	}
	if got := len(e.DefaultMethodBtn); got != len(Methods) {
		t.Errorf("DefaultMethodBtn len = %d, want %d", got, len(Methods))
	}
	if got := len(e.AcceptEncodingBtn); got != len(acceptEncodingOptions) {
		t.Errorf("AcceptEncodingBtn len = %d, want %d", got, len(acceptEncodingOptions))
	}
	if got := len(e.SyntaxOverrideEditors); got != len(theme.TokenColorTable) {
		t.Errorf("SyntaxOverrideEditors len = %d, want %d", got, len(theme.TokenColorTable))
	}
	if got := len(e.ThemeColorEditors); got != len(theme.PaletteColorTable) {
		t.Errorf("ThemeColorEditors len = %d, want %d", got, len(theme.PaletteColorTable))
	}
	if e.ColorPicker.OpenIdx != -1 {
		t.Errorf("ColorPicker.OpenIdx = %d, want -1", e.ColorPicker.OpenIdx)
	}
}

func TestNewEditor_HeaderlessAndOff(t *testing.T) {
	cur := model.AppSettings{Theme: "dark"}
	e := NewEditor(cur)
	if e.DefaultHdrEdit.Text() != "" {
		t.Errorf("DefaultHdrEdit text = %q, want empty", e.DefaultHdrEdit.Text())
	}
	if e.UserAgentEditor.Text() != "" {
		t.Errorf("UserAgent should be empty, got %q", e.UserAgentEditor.Text())
	}
}

func TestEditor_ApplyAndReset(t *testing.T) {
	resetHTTPClient(t)
	host, cur, _, _ := newTestHost()
	e := NewEditor(*cur)

	e.Draft.UITextSize = 14
	e.Draft.BodyTextSize = 13
	e.Draft.UIScale = 1.0
	e.UserAgentEditor.SetText("MyUA/1")
	e.ProxyEditor.SetText("http://proxy:8080")
	e.HideTabBar.Value = true
	e.HideSidebar.Value = true
	e.RestoreTabsOnStartup.Value = false
	e.FollowRedirects.Value = true
	e.VerifySSL.Value = true
	e.KeepAlive.Value = true
	e.DisableHTTP2.Value = true
	e.CookieJar.Value = true
	e.SendConnClose.Value = true
	e.DefaultHdrEdit.SetText("X-K: v1\nX-Y: v2")
	e.WrapLines.Value = true
	e.AutoFormatJSON.Value = true
	e.AutoFormatJSONRequest.Value = true
	e.StripJSONComments.Value = true
	e.TrimTrailingWS.Value = true
	e.BracketPairColorization.Value = true

	e.Apply(host)

	if cur.UserAgent != "MyUA/1" {
		t.Errorf("UserAgent = %q, want MyUA/1", cur.UserAgent)
	}
	if cur.Proxy != "http://proxy:8080" {
		t.Errorf("Proxy = %q", cur.Proxy)
	}
	if !cur.HideTabBar || !cur.HideSidebar {
		t.Error("HideTabBar/HideSidebar should be true")
	}
	if cur.RestoreTabsOnStartup {
		t.Error("RestoreTabsOnStartup should be false")
	}
	if !cur.DisableHTTP2 || !cur.CookieJarEnabled || !cur.SendConnectionClose {
		t.Error("HTTP toggles should be true")
	}
	if len(cur.DefaultHeaders) != 2 {
		t.Fatalf("DefaultHeaders len = %d, want 2", len(cur.DefaultHeaders))
	}
	if cur.DefaultHeaders[0].Key != "X-K" || cur.DefaultHeaders[1].Value != "v2" {
		t.Errorf("DefaultHeaders mismatch: %+v", cur.DefaultHeaders)
	}

	var nilE *Editor
	nilE.Apply(host)

	e.Reset()
	if e.Draft.UserAgent == "" {
		t.Error("Reset: Draft.UserAgent should be defaulted (non-empty)")
	}
	def := model.DefaultSettings()
	if e.Draft.Theme != def.Theme {
		t.Errorf("Reset: Theme = %q, want %q", e.Draft.Theme, def.Theme)
	}
	if e.UserAgentEditor.Text() != def.UserAgent {
		t.Errorf("Reset: UserAgent editor = %q, want %q", e.UserAgentEditor.Text(), def.UserAgent)
	}
	if e.HideTabBar.Value != def.HideTabBar {
		t.Errorf("Reset: HideTabBar.Value = %v, want %v", e.HideTabBar.Value, def.HideTabBar)
	}
	if e.BracketPairColorization.Value != def.BracketPairColorization {
		t.Error("Reset: BracketPairColorization not reset")
	}
	if e.AutoFormatJSON.Value != def.AutoFormatJSON {
		t.Error("Reset: AutoFormatJSON not reset")
	}
	if e.DefaultHdrEdit.Text() != headersToText(def.DefaultHeaders) {
		t.Errorf("Reset: DefaultHdrEdit text = %q", e.DefaultHdrEdit.Text())
	}

	nilE.Reset()
}

func TestSyncSyntaxEditors(t *testing.T) {
	cur := model.DefaultSettings()
	e := NewEditor(cur)

	e.syncSyntaxEditors()
	if e.syntaxEditorsThemeID != cur.Theme {
		t.Errorf("syntaxEditorsThemeID = %q, want %q", e.syntaxEditorsThemeID, cur.Theme)
	}

	for i := range e.SyntaxOverrideEditors {
		if e.SyntaxOverrideEditors[i].Text() != "" {
			t.Errorf("syntax editor[%d] text = %q, want empty", i, e.SyntaxOverrideEditors[i].Text())
		}
	}

	e.SyntaxOverrideEditors[0].SetText("#abcdef")
	e.syncSyntaxEditors()
	if e.SyntaxOverrideEditors[0].Text() != "#abcdef" {
		t.Error("syncSyntaxEditors should be no-op when theme unchanged")
	}

	e.Draft.Theme = "light"
	e.Draft.SyntaxOverrides = map[string]model.ThemeSyntaxOverride{
		"light": {Plain: "#123456"},
	}
	e.syncSyntaxEditors()
	if e.syntaxEditorsThemeID != "light" {
		t.Errorf("syntaxEditorsThemeID = %q, want light", e.syntaxEditorsThemeID)
	}
	if e.SyntaxOverrideEditors[0].Text() != "#123456" {
		t.Errorf("syntax editor[0] text = %q, want #123456", e.SyntaxOverrideEditors[0].Text())
	}
}

func TestSyncThemeEditors(t *testing.T) {
	cur := model.DefaultSettings()
	e := NewEditor(cur)
	e.syncThemeEditors()
	if e.themeEditorsThemeID != cur.Theme {
		t.Errorf("themeEditorsThemeID = %q, want %q", e.themeEditorsThemeID, cur.Theme)
	}
	for i := range e.ThemeColorEditors {
		if e.ThemeColorEditors[i].Text() != "" {
			t.Errorf("theme editor[%d] text = %q, want empty", i, e.ThemeColorEditors[i].Text())
		}
	}

	e.ThemeColorEditors[0].SetText("#111111")
	e.syncThemeEditors()
	if e.ThemeColorEditors[0].Text() != "#111111" {
		t.Error("syncThemeEditors should be no-op when theme unchanged")
	}

	e.Draft.Theme = "light"
	e.Draft.ThemeOverrides = map[string]model.ThemeColorOverride{
		"light": {Bg: "#222222"},
	}
	e.syncThemeEditors()
	if e.ThemeColorEditors[0].Text() != "#222222" {
		t.Errorf("theme editor[0] text = %q, want #222222", e.ThemeColorEditors[0].Text())
	}
}

func TestPutOverride_NilMapInit(t *testing.T) {
	cur := model.DefaultSettings()
	e := NewEditor(cur)
	if e.Draft.SyntaxOverrides != nil {
		t.Fatal("precondition: SyntaxOverrides should start nil")
	}

	e.putOverride(0, "#ABCDEF")
	if e.Draft.SyntaxOverrides == nil {
		t.Fatal("putOverride: SyntaxOverrides map should be initialised on first non-empty set")
	}
	if _, ok := e.Draft.SyntaxOverrides[cur.Theme]; !ok {
		t.Errorf("putOverride: expected entry for theme %q", cur.Theme)
	}

	e.putOverride(0, "")
	if e.Draft.SyntaxOverrides != nil {
		t.Errorf("putOverride: SyntaxOverrides should be nil after clearing only entry, got %+v", e.Draft.SyntaxOverrides)
	}

	e.putOverride(0, "")
	if e.Draft.SyntaxOverrides != nil {
		t.Error("putOverride(empty) with nil map should remain nil")
	}

	e.putOverride(0, "#111111")
	e.putOverride(1, "#222222")
	e.putOverride(0, "")
	if e.Draft.SyntaxOverrides == nil {
		t.Fatal("putOverride: map cleared too eagerly")
	}
	if _, ok := e.Draft.SyntaxOverrides[cur.Theme]; !ok {
		t.Errorf("entry for theme %q dropped while a sibling field remained set", cur.Theme)
	}
}

func TestPutThemeOverride_NilMapInit(t *testing.T) {
	cur := model.DefaultSettings()
	e := NewEditor(cur)
	if e.Draft.ThemeOverrides != nil {
		t.Fatal("precondition: ThemeOverrides should start nil")
	}
	e.putThemeOverride(0, "#FACADE")
	if e.Draft.ThemeOverrides == nil {
		t.Fatal("putThemeOverride: map should be initialised on first non-empty set")
	}
	if _, ok := e.Draft.ThemeOverrides[cur.Theme]; !ok {
		t.Errorf("putThemeOverride: expected entry for theme %q", cur.Theme)
	}
	e.putThemeOverride(0, "")
	if e.Draft.ThemeOverrides != nil {
		t.Errorf("putThemeOverride: ThemeOverrides should be nil after clearing only entry, got %+v", e.Draft.ThemeOverrides)
	}

	e.putThemeOverride(0, "#aaaaaa")
	e.putThemeOverride(1, "#bbbbbb")
	e.putThemeOverride(0, "")
	if e.Draft.ThemeOverrides == nil {
		t.Fatal("putThemeOverride: map cleared too eagerly")
	}
}

func TestIntStepperUpdate_NoEventNoChange(t *testing.T) {
	gtx := makeGtx(200, 30)
	var ed widget.Editor
	v, ok := intStepperUpdate(gtx, &ed, 15, 10, 28)
	if ok {
		t.Errorf("expected no change on first call, got ok=true v=%d", v)
	}
	if v != 15 {
		t.Errorf("expected v=15, got %d", v)
	}

	if ed.Text() != "15" {
		t.Errorf("expected editor populated with %q, got %q", "15", ed.Text())
	}
	if !ed.SingleLine || !ed.Submit {
		t.Error("intStepperUpdate should toggle SingleLine and Submit")
	}
}

func driveSubmit(_ *testing.T, ed *widget.Editor, text string) {
	ed.SetText(text)
}

func TestIntStepperUpdate_ClampOnSetText(t *testing.T) {

	gtx := makeGtx(200, 30)
	var ed widget.Editor
	intStepperUpdate(gtx, &ed, 10, 10, 28)
	if ed.Text() != "10" {
		t.Errorf("initial sync: %q", ed.Text())
	}

	driveSubmit(t, &ed, "999")

	intStepperUpdate(gtx, &ed, 10, 10, 28)
	if ed.Text() != "10" {
		t.Errorf("non-focused refresh should rewrite to current; got %q", ed.Text())
	}
}

func TestFloatStepperUpdate_FormatAndSingleLine(t *testing.T) {
	gtx := makeGtx(200, 30)
	var ed widget.Editor
	v, ok := floatStepperUpdate(gtx, &ed, 1.0, 0.75, 2.0, 2, 1.0)
	if ok || v != 1.0 {
		t.Errorf("expected no change, v=%v ok=%v", v, ok)
	}
	if ed.Text() != "1.00" {
		t.Errorf("expected initial text %q, got %q", "1.00", ed.Text())
	}
	if !ed.SingleLine || !ed.Submit {
		t.Error("floatStepperUpdate should toggle SingleLine and Submit")
	}

	var ed2 widget.Editor
	v2, ok2 := floatStepperUpdate(gtx, &ed2, 0.5, 0.2, 0.8, 0, 100)
	if ok2 || v2 != 0.5 {
		t.Errorf("expected no change, v=%v ok=%v", v2, ok2)
	}
	if ed2.Text() != "50" {
		t.Errorf("expected initial text %q, got %q", "50", ed2.Text())
	}
}

func TestIntStepperUpdate_SyncMatchesItoa(t *testing.T) {
	gtx := makeGtx(100, 30)
	var ed widget.Editor
	for _, v := range []int{0, 1, 10, 28, 3600, 10000} {
		intStepperUpdate(gtx, &ed, v, 0, 99999)
		if ed.Text() != strconv.Itoa(v) {
			t.Errorf("v=%d: got %q", v, ed.Text())
		}
	}
}

func TestFloatStepperUpdate_SyncMatchesFormat(t *testing.T) {
	gtx := makeGtx(100, 30)
	var ed widget.Editor
	cases := []struct {
		v    float32
		mult float32
		prec int
		want string
	}{
		{1.0, 1.0, 2, "1.00"},
		{1.25, 1.0, 2, "1.25"},
		{0.5, 100, 0, "50"},
		{0.75, 100, 0, "75"},
	}
	for _, c := range cases {
		floatStepperUpdate(gtx, &ed, c.v, 0, 10, c.prec, c.mult)
		if ed.Text() != c.want {
			t.Errorf("v=%v mult=%v: got %q want %q", c.v, c.mult, ed.Text(), c.want)
		}
	}
}

func TestEditor_LayoutSmoke(t *testing.T) {
	resetHTTPClient(t)
	host, cur, _, _ := newTestHost()
	e := NewEditor(*cur)
	for cat := 0; cat < len(settingsCategories); cat++ {
		e.Category = cat
		gtx := makeGtx(1024, 768)

		dims := e.Layout(gtx, host)
		if dims.Size.X == 0 || dims.Size.Y == 0 {
			t.Errorf("cat=%d: zero dimensions: %+v", cat, dims)
		}
	}
}

func TestEditor_LayoutSmoke_ExpandedSpoilers(t *testing.T) {
	resetHTTPClient(t)
	host, cur, _, _ := newTestHost()
	e := NewEditor(*cur)
	e.ThemeColorsExpanded = true
	e.SyntaxColorsExpanded = true
	e.Category = 0
	gtx := makeGtx(1024, 768)
	dims := e.Layout(gtx, host)
	if dims.Size.X == 0 {
		t.Error("expanded spoilers: zero width")
	}
}

func TestEditor_LayoutSmoke_NewThemeDialogOpen(t *testing.T) {
	resetHTTPClient(t)
	host, cur, _, _ := newTestHost()
	e := NewEditor(*cur)
	e.NewThemeDialogOpen = true
	e.NewThemeNameEditor.SetText("MyTheme")
	e.NewThemeBaseID = "dark"
	e.Category = 0
	gtx := makeGtx(1024, 768)
	dims := e.Layout(gtx, host)
	if dims.Size.X == 0 {
		t.Error("new theme dialog open: zero width")
	}
}

func TestEditor_LayoutSmoke_WithCustomTheme(t *testing.T) {
	resetHTTPClient(t)
	host, cur, _, _ := newTestHost()
	cur.CustomThemes = []model.CustomTheme{
		{ID: "custom-1", Name: "MyCustom", BasedOn: "dark"},
	}
	e := NewEditor(*cur)
	e.Category = 0
	gtx := makeGtx(1024, 768)
	dims := e.Layout(gtx, host)
	if dims.Size.X == 0 {
		t.Error("custom theme: zero width")
	}
}

func TestEditor_LayoutSmoke_NilReceiver(t *testing.T) {
	resetHTTPClient(t)
	host, _, _, _ := newTestHost()
	var nilE *Editor
	gtx := makeGtx(800, 600)

	dims := nilE.Layout(gtx, host)

	if dims.Size != gtx.Constraints.Max {
		t.Logf("nil receiver layout returned %+v (constraints.Max=%+v)", dims, gtx.Constraints.Max)
	}
}

var _ = strings.TrimSpace

type editorRig struct {
	e      *Editor
	host   *Host
	cur    *model.AppSettings
	r      input.Router
	sz     image.Point
	now    time.Time
	saves  int
	closes int
}

func newEditorRig(t *testing.T, sz image.Point) *editorRig {
	t.Helper()
	resetHTTPClient(t)
	dir := t.TempDir()
	persist.SetConfigOverride(dir)
	t.Cleanup(func() { persist.SetConfigOverride("") })

	cur := model.DefaultSettings()
	open := true
	rig := &editorRig{cur: &cur, sz: sz, now: time.Unix(1700000000, 0)}
	rig.host = &Host{
		Theme:   material.NewTheme(),
		Current: &cur,
		Open:    &open,
		OnClose: func() { rig.closes++ },
		OnSave:  func() { rig.saves++ },
	}
	rig.e = NewEditor(cur)
	return rig
}

func (rig *editorRig) gtx() layout.Context {
	rig.now = rig.now.Add(16 * time.Millisecond)
	return layout.Context{
		Ops:         new(op.Ops),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(rig.sz),
		Source:      rig.r.Source(),
		Now:         rig.now,
	}
}

func (rig *editorRig) frame() layout.Dimensions {
	gtx := rig.gtx()
	d := rig.e.Layout(gtx, rig.host)
	rig.r.Frame(gtx.Ops)
	return d
}

func (rig *editorRig) frames(n int) layout.Dimensions {
	var d layout.Dimensions
	for i := 0; i < n; i++ {
		d = rig.frame()
	}
	return d
}

func (rig *editorRig) clickN(b *widget.Clickable, n int) {
	for i := 0; i < n; i++ {
		b.Click()
		rig.frame()
	}
}

func TestEditorRig_EveryCategoryRendersFully(t *testing.T) {
	for cat := range settingsCategories {
		name := settingsCategories[cat]
		t.Run(name, func(t *testing.T) {
			rig := newEditorRig(t, image.Pt(1000, 6000))
			rig.e.Category = cat
			d := rig.frames(2)
			if d.Size.X <= 0 || d.Size.Y <= 0 {
				t.Fatalf("category %s produced no dimensions: %+v", name, d.Size)
			}
		})
	}
}

func TestEditorRig_AppearanceExpandedRendersAllColorRows(t *testing.T) {
	rig := newEditorRig(t, image.Pt(1000, 20000))
	rig.e.Category = 0
	rig.e.ThemeColorsExpanded = true
	rig.e.SyntaxColorsExpanded = true
	rig.e.NewThemeDialogOpen = true
	rig.e.NewThemeBaseID = theme.Registry[0].ID
	rig.e.Draft.CustomThemes = []model.CustomTheme{{ID: "custom-x", Name: "Mine", BasedOn: "dark"}}
	if d := rig.frames(2); d.Size.Y <= 0 {
		t.Fatal("expanded appearance produced no dimensions")
	}
}

func TestEditorRig_NarrowViewportSingleColumnGrids(t *testing.T) {
	rig := newEditorRig(t, image.Pt(120, 4000))
	rig.e.Category = 0
	rig.e.NewThemeDialogOpen = true
	rig.frames(2)
	rig.e.Category = 2
	if d := rig.frames(2); d.Size.X <= 0 {
		t.Fatal("narrow viewport produced no dimensions")
	}
}

func TestEditorRig_BackButtonClosesWithoutRendering(t *testing.T) {
	rig := newEditorRig(t, image.Pt(800, 600))
	rig.frame()
	rig.e.BackBtn.Click()
	rig.frame()
	if rig.closes != 1 {
		t.Fatalf("OnClose calls = %d, want 1", rig.closes)
	}
}

func TestEditorRig_CategoryButtonsSwitchAndResetScroll(t *testing.T) {
	rig := newEditorRig(t, image.Pt(800, 400))
	rig.frame()
	rig.e.ContentList.Position.First = 5
	rig.clickN(&rig.e.CategoryBtn[2], 1)
	if rig.e.Category != 2 {
		t.Fatalf("Category = %d, want 2", rig.e.Category)
	}
	if rig.e.ContentList.Position.First != 0 {
		t.Errorf("switching category must reset scroll, got First=%d", rig.e.ContentList.Position.First)
	}
	rig.e.ContentList.Position.First = 7
	rig.clickN(&rig.e.CategoryBtn[2], 1)
	if rig.e.ContentList.Position.First != 7 {
		t.Errorf("re-clicking the active category must not reset scroll, got First=%d", rig.e.ContentList.Position.First)
	}
}

func TestEditorRig_ResetButtonRestoresDefaults(t *testing.T) {
	rig := newEditorRig(t, image.Pt(800, 600))
	rig.e.Draft.UITextSize = 27
	rig.e.Draft.Theme = "light"
	rig.frame()
	rig.clickN(&rig.e.ResetBtn, 2)
	def := model.DefaultSettings()
	if rig.e.Draft.UITextSize != def.UITextSize || rig.e.Draft.Theme != def.Theme {
		t.Fatalf("Reset did not restore defaults: %+v", rig.e.Draft)
	}
	if rig.saves == 0 {
		t.Error("Reset should trigger OnSave")
	}
}

func TestEditorRig_ThemeButtonsSelectAndDedupe(t *testing.T) {
	rig := newEditorRig(t, image.Pt(900, 700))
	rig.frame()
	for i := range theme.Registry {
		rig.clickN(&rig.e.ThemeBtns[i], 1)
		if rig.e.Draft.Theme != theme.Registry[i].ID {
			t.Fatalf("theme btn %d: Draft.Theme = %q, want %q", i, rig.e.Draft.Theme, theme.Registry[i].ID)
		}
	}
	saves := rig.saves
	rig.clickN(&rig.e.ThemeBtns[len(theme.Registry)-1], 1)
	if rig.saves != saves {
		t.Error("re-selecting the active theme must not mark the draft changed")
	}
}

func TestEditorRig_NewThemeDialogCreateCancel(t *testing.T) {
	rig := newEditorRig(t, image.Pt(1000, 4000))
	rig.frame()

	rig.clickN(&rig.e.NewThemeBtn, 1)
	if !rig.e.NewThemeDialogOpen {
		t.Fatal("NewThemeBtn should open the dialog")
	}
	rig.clickN(&rig.e.NewThemeCancelBtn, 1)
	if rig.e.NewThemeDialogOpen {
		t.Fatal("Cancel should close the dialog")
	}

	rig.clickN(&rig.e.NewThemeBtn, 1)
	rig.clickN(&rig.e.NewThemeCreateBtn, 1)
	if len(rig.e.Draft.CustomThemes) != 0 {
		t.Fatal("Create with an empty name must not add a theme")
	}
	if !rig.e.NewThemeDialogOpen {
		t.Error("Create with an empty name should leave the dialog open")
	}

	if len(rig.e.NewThemeBaseBtns) < 2 {
		t.Fatalf("NewThemeBaseBtns not sized: %d", len(rig.e.NewThemeBaseBtns))
	}
	rig.clickN(&rig.e.NewThemeBaseBtns[1], 1)
	if rig.e.NewThemeBaseID != theme.Registry[1].ID {
		t.Fatalf("NewThemeBaseID = %q, want %q", rig.e.NewThemeBaseID, theme.Registry[1].ID)
	}
	rig.e.NewThemeNameEditor.SetText("Ocean")
	rig.clickN(&rig.e.NewThemeCreateBtn, 1)
	if len(rig.e.Draft.CustomThemes) != 1 {
		t.Fatalf("CustomThemes = %d, want 1", len(rig.e.Draft.CustomThemes))
	}
	ct := rig.e.Draft.CustomThemes[0]
	if ct.Name != "Ocean" || ct.BasedOn != theme.Registry[1].ID {
		t.Errorf("custom theme = %+v", ct)
	}
	if !strings.HasPrefix(ct.ID, "custom-") {
		t.Errorf("custom theme ID = %q, want custom- prefix", ct.ID)
	}
	if rig.e.Draft.Theme != ct.ID {
		t.Errorf("creating a theme should activate it, got %q", rig.e.Draft.Theme)
	}
	if rig.e.NewThemeDialogOpen {
		t.Error("Create should close the dialog")
	}
}

func TestEditorRig_CreateThemeDefaultsBaseToDark(t *testing.T) {
	rig := newEditorRig(t, image.Pt(1000, 4000))
	rig.frame()
	rig.e.NewThemeDialogOpen = true
	rig.e.NewThemeBaseID = ""
	rig.e.NewThemeNameEditor.SetText("Fallback")
	rig.clickN(&rig.e.NewThemeCreateBtn, 1)
	if len(rig.e.Draft.CustomThemes) != 1 {
		t.Fatalf("CustomThemes = %d, want 1", len(rig.e.Draft.CustomThemes))
	}
	if got := rig.e.Draft.CustomThemes[0].BasedOn; got != "dark" {
		t.Errorf("empty base should fall back to dark, got %q", got)
	}
}

func TestEditorRig_CustomThemeSelectAndDelete(t *testing.T) {
	rig := newEditorRig(t, image.Pt(1000, 4000))
	rig.e.Draft.CustomThemes = []model.CustomTheme{
		{ID: "custom-a", Name: "A", BasedOn: "dark"},
		{ID: "custom-b", Name: "B", BasedOn: "light"},
	}
	rig.frames(2)
	if len(rig.e.CustomThemeBtns) != 2 {
		t.Fatalf("CustomThemeBtns = %d, want 2", len(rig.e.CustomThemeBtns))
	}
	rig.clickN(&rig.e.CustomThemeBtns[1], 1)
	if rig.e.Draft.Theme != "custom-b" {
		t.Fatalf("Draft.Theme = %q, want custom-b", rig.e.Draft.Theme)
	}
	rig.clickN(&rig.e.CustomThemeDelBtns[1], 2)
	if len(rig.e.Draft.CustomThemes) != 1 || rig.e.Draft.CustomThemes[0].ID != "custom-a" {
		t.Fatalf("after delete: %+v", rig.e.Draft.CustomThemes)
	}
	if rig.e.Draft.Theme != "light" {
		t.Errorf("deleting the active custom theme should fall back to its base theme, got %q", rig.e.Draft.Theme)
	}
}

func TestEditorRig_DeleteInactiveCustomThemeKeepsSelection(t *testing.T) {
	rig := newEditorRig(t, image.Pt(1000, 4000))
	rig.e.Draft.CustomThemes = []model.CustomTheme{
		{ID: "custom-a", Name: "A", BasedOn: "dark"},
		{ID: "custom-b", Name: "B", BasedOn: "dark"},
	}
	rig.e.Draft.Theme = "custom-b"
	rig.frames(2)
	rig.clickN(&rig.e.CustomThemeDelBtns[0], 2)
	if rig.e.Draft.Theme != "custom-b" {
		t.Errorf("deleting another theme must not change selection, got %q", rig.e.Draft.Theme)
	}
	if len(rig.e.Draft.CustomThemes) != 1 || rig.e.Draft.CustomThemes[0].ID != "custom-b" {
		t.Errorf("after delete: %+v", rig.e.Draft.CustomThemes)
	}
}

func TestEditorRig_MethodButtons(t *testing.T) {
	rig := newEditorRig(t, image.Pt(1000, 4000))
	rig.e.Category = 2
	rig.frames(2)
	for i, m := range Methods {
		rig.clickN(&rig.e.DefaultMethodBtn[i], 1)
		if rig.e.Draft.DefaultMethod != m {
			t.Fatalf("method btn %d: got %q, want %q", i, rig.e.Draft.DefaultMethod, m)
		}
	}
}

func TestEditorRig_AcceptEncodingButtons(t *testing.T) {
	rig := newEditorRig(t, image.Pt(1000, 4000))
	rig.e.Category = 2
	rig.frames(2)
	for i, opt := range acceptEncodingOptions {
		rig.clickN(&rig.e.AcceptEncodingBtn[i], 1)
		want := Sanitize(model.AppSettings{DefaultAcceptEncoding: opt.Value}).DefaultAcceptEncoding
		if rig.e.Draft.DefaultAcceptEncoding != want {
			t.Fatalf("accept-encoding btn %d (%q): draft = %q, want %q",
				i, opt.Value, rig.e.Draft.DefaultAcceptEncoding, want)
		}
	}
}

func TestEditorRig_IntSteppers(t *testing.T) {
	cases := []struct {
		name     string
		dec, inc func(*Editor) *widget.Clickable
		get      func(*Editor) int
		set      func(*Editor, int)
		start    int
		lo, hi   int
		step     int
	}{
		{"UITextSize",
			func(e *Editor) *widget.Clickable { return &e.UISizeDec },
			func(e *Editor) *widget.Clickable { return &e.UISizeInc },
			func(e *Editor) int { return e.Draft.UITextSize },
			func(e *Editor, v int) { e.Draft.UITextSize = v }, 14, 10, 28, 1},
		{"BodyTextSize",
			func(e *Editor) *widget.Clickable { return &e.BodySizeDec },
			func(e *Editor) *widget.Clickable { return &e.BodySizeInc },
			func(e *Editor) int { return e.Draft.BodyTextSize },
			func(e *Editor, v int) { e.Draft.BodyTextSize = v }, 13, 10, 28, 1},
		{"ResponseBodyPadding",
			func(e *Editor) *widget.Clickable { return &e.BodyPaddingDec },
			func(e *Editor) *widget.Clickable { return &e.BodyPaddingInc },
			func(e *Editor) int { return e.Draft.ResponseBodyPadding },
			func(e *Editor, v int) { e.Draft.ResponseBodyPadding = v }, 4, 0, 32, 1},
		{"ConnectTimeoutSec",
			func(e *Editor) *widget.Clickable { return &e.ConnectTimeoutDec },
			func(e *Editor) *widget.Clickable { return &e.ConnectTimeoutInc },
			func(e *Editor) int { return e.Draft.ConnectTimeoutSec },
			func(e *Editor, v int) { e.Draft.ConnectTimeoutSec = v }, 5, 0, 600, 1},
		{"TLSHandshakeTimeoutSec",
			func(e *Editor) *widget.Clickable { return &e.TLSTimeoutDec },
			func(e *Editor) *widget.Clickable { return &e.TLSTimeoutInc },
			func(e *Editor) int { return e.Draft.TLSHandshakeTimeoutSec },
			func(e *Editor, v int) { e.Draft.TLSHandshakeTimeoutSec = v }, 5, 0, 600, 1},
		{"MaxRedirects",
			func(e *Editor) *widget.Clickable { return &e.MaxRedirectsDec },
			func(e *Editor) *widget.Clickable { return &e.MaxRedirectsInc },
			func(e *Editor) int { return e.Draft.MaxRedirects },
			func(e *Editor, v int) { e.Draft.MaxRedirects = v }, 10, 0, 50, 1},
		{"JSONIndentSpaces",
			func(e *Editor) *widget.Clickable { return &e.JSONIndentDec },
			func(e *Editor) *widget.Clickable { return &e.JSONIndentInc },
			func(e *Editor) int { return e.Draft.JSONIndentSpaces },
			func(e *Editor, v int) { e.Draft.JSONIndentSpaces = v }, 2, 0, 8, 1},
		{"PreviewMaxMB",
			func(e *Editor) *widget.Clickable { return &e.PreviewMaxDec },
			func(e *Editor) *widget.Clickable { return &e.PreviewMaxInc },
			func(e *Editor) int { return e.Draft.PreviewMaxMB },
			func(e *Editor, v int) { e.Draft.PreviewMaxMB = v }, 100, 1, 500, 1},
		{"LinkPreviewMaxMB",
			func(e *Editor) *widget.Clickable { return &e.LinkPreviewDec },
			func(e *Editor) *widget.Clickable { return &e.LinkPreviewInc },
			func(e *Editor) int { return e.Draft.LinkPreviewMaxMB },
			func(e *Editor, v int) { e.Draft.LinkPreviewMaxMB = v }, 100, 1, 1024, 1},
		{"SyntaxHighlightMaxMB",
			func(e *Editor) *widget.Clickable { return &e.SyntaxHLMaxDec },
			func(e *Editor) *widget.Clickable { return &e.SyntaxHLMaxInc },
			func(e *Editor) int { return e.Draft.SyntaxHighlightMaxMB },
			func(e *Editor, v int) { e.Draft.SyntaxHighlightMaxMB = v }, 100, 1, 500, 1},
		{"StickyMaxLines",
			func(e *Editor) *widget.Clickable { return &e.StickyMaxDec },
			func(e *Editor) *widget.Clickable { return &e.StickyMaxInc },
			func(e *Editor) int { return e.Draft.StickyMaxLines },
			func(e *Editor, v int) { e.Draft.StickyMaxLines = v }, 5, 1, 12, 1},
		{"MaxTabRows",
			func(e *Editor) *widget.Clickable { return &e.MaxTabRowsDec },
			func(e *Editor) *widget.Clickable { return &e.MaxTabRowsInc },
			func(e *Editor) int { return e.Draft.MaxTabRows },
			func(e *Editor, v int) { e.Draft.MaxTabRows = v }, 3, 1, 10, 1},
		{"DefaultSidebarWidthPx",
			func(e *Editor) *widget.Clickable { return &e.SidebarWidthDec },
			func(e *Editor) *widget.Clickable { return &e.SidebarWidthInc },
			func(e *Editor) int { return e.Draft.DefaultSidebarWidthPx },
			func(e *Editor, v int) { e.Draft.DefaultSidebarWidthPx = v }, 300, 160, 1000, 10},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rig := newEditorRig(t, image.Pt(900, 4000))
			tc.set(rig.e, tc.start)
			rig.frame()

			rig.clickN(tc.inc(rig.e), 1)
			if got := tc.get(rig.e); got != tc.start+tc.step {
				t.Fatalf("inc: got %d, want %d", got, tc.start+tc.step)
			}
			rig.clickN(tc.dec(rig.e), 1)
			if got := tc.get(rig.e); got != tc.start {
				t.Fatalf("dec: got %d, want %d", got, tc.start)
			}

			tc.set(rig.e, tc.hi)
			rig.frame()
			rig.clickN(tc.inc(rig.e), 2)
			if got := tc.get(rig.e); got != tc.hi {
				t.Errorf("inc past max: got %d, want clamp at %d", got, tc.hi)
			}

			tc.set(rig.e, tc.lo)
			rig.frame()
			rig.clickN(tc.dec(rig.e), 2)
			if got := tc.get(rig.e); got != tc.lo {
				t.Errorf("dec past min: got %d, want clamp at %d", got, tc.lo)
			}
		})
	}
}

func TestEditorRig_TimeoutStepperUsesVariableStep(t *testing.T) {
	rig := newEditorRig(t, image.Pt(900, 4000))
	rig.e.Draft.RequestTimeoutSec = 5
	rig.frame()
	rig.clickN(&rig.e.TimeoutInc, 1)
	if rig.e.Draft.RequestTimeoutSec != 6 {
		t.Fatalf("5+step(1) = %d, want 6", rig.e.Draft.RequestTimeoutSec)
	}
	rig.e.Draft.RequestTimeoutSec = 60
	rig.frame()
	rig.clickN(&rig.e.TimeoutInc, 1)
	if rig.e.Draft.RequestTimeoutSec != 90 {
		t.Fatalf("60+step(30) = %d, want 90", rig.e.Draft.RequestTimeoutSec)
	}
	rig.e.Draft.RequestTimeoutSec = 3590
	rig.frame()
	rig.clickN(&rig.e.TimeoutInc, 1)
	if rig.e.Draft.RequestTimeoutSec != 3600 {
		t.Fatalf("clamp at max: got %d, want 3600", rig.e.Draft.RequestTimeoutSec)
	}
	rig.clickN(&rig.e.TimeoutInc, 1)
	if rig.e.Draft.RequestTimeoutSec != 3600 {
		t.Fatalf("inc at max: got %d, want 3600", rig.e.Draft.RequestTimeoutSec)
	}
	rig.e.Draft.RequestTimeoutSec = 3
	rig.frame()
	rig.clickN(&rig.e.TimeoutDec, 5)
	if rig.e.Draft.RequestTimeoutSec != 0 {
		t.Fatalf("dec to floor: got %d, want 0", rig.e.Draft.RequestTimeoutSec)
	}
}

func TestEditorRig_IdleTimeoutStepper(t *testing.T) {
	rig := newEditorRig(t, image.Pt(900, 4000))
	rig.e.Draft.IdleConnTimeoutSec = 300
	rig.frame()
	rig.clickN(&rig.e.IdleTimeoutInc, 1)
	if rig.e.Draft.IdleConnTimeoutSec != 360 {
		t.Fatalf("300+step(60) = %d, want 360", rig.e.Draft.IdleConnTimeoutSec)
	}
	rig.clickN(&rig.e.IdleTimeoutDec, 1)
	if rig.e.Draft.IdleConnTimeoutSec != 300 {
		t.Fatalf("360-step(60) = %d, want 300", rig.e.Draft.IdleConnTimeoutSec)
	}
	rig.e.Draft.IdleConnTimeoutSec = 3590
	rig.frame()
	rig.clickN(&rig.e.IdleTimeoutInc, 1)
	if rig.e.Draft.IdleConnTimeoutSec != 3600 {
		t.Fatalf("clamp: got %d, want 3600", rig.e.Draft.IdleConnTimeoutSec)
	}
	rig.e.Draft.IdleConnTimeoutSec = 0
	rig.frame()
	rig.clickN(&rig.e.IdleTimeoutDec, 1)
	if rig.e.Draft.IdleConnTimeoutSec != 0 {
		t.Fatalf("dec at floor: got %d, want 0", rig.e.Draft.IdleConnTimeoutSec)
	}
}

func TestEditorRig_MaxConnsStepper(t *testing.T) {
	rig := newEditorRig(t, image.Pt(900, 4000))
	rig.e.Draft.MaxConnsPerHost = 100
	rig.frame()
	rig.clickN(&rig.e.MaxConnsInc, 1)
	if rig.e.Draft.MaxConnsPerHost != 150 {
		t.Fatalf("100+step(50) = %d, want 150", rig.e.Draft.MaxConnsPerHost)
	}
	rig.e.Draft.MaxConnsPerHost = 9950
	rig.frame()
	rig.clickN(&rig.e.MaxConnsInc, 1)
	if rig.e.Draft.MaxConnsPerHost != 10000 {
		t.Fatalf("clamp: got %d, want 10000", rig.e.Draft.MaxConnsPerHost)
	}
	rig.clickN(&rig.e.MaxConnsInc, 1)
	if rig.e.Draft.MaxConnsPerHost != 10000 {
		t.Fatalf("inc at max: got %d", rig.e.Draft.MaxConnsPerHost)
	}
	rig.e.Draft.MaxConnsPerHost = 0
	rig.frame()
	rig.clickN(&rig.e.MaxConnsDec, 1)
	if rig.e.Draft.MaxConnsPerHost != 0 {
		t.Fatalf("dec at floor: got %d, want 0", rig.e.Draft.MaxConnsPerHost)
	}
	rig.e.Draft.MaxConnsPerHost = 5
	rig.frame()
	rig.clickN(&rig.e.MaxConnsDec, 5)
	if rig.e.Draft.MaxConnsPerHost != 0 {
		t.Fatalf("dec to floor: got %d, want 0", rig.e.Draft.MaxConnsPerHost)
	}
}

func TestEditorRig_StackBreakpointStepper(t *testing.T) {
	rig := newEditorRig(t, image.Pt(900, 4000))
	rig.e.Draft.StackBreakpointDp = 0
	rig.frame()
	rig.clickN(&rig.e.StackBpInc, 1)
	if rig.e.Draft.StackBreakpointDp != 400 {
		t.Fatalf("0 -> inc = %d, want 400", rig.e.Draft.StackBreakpointDp)
	}
	rig.clickN(&rig.e.StackBpInc, 1)
	if rig.e.Draft.StackBreakpointDp != 450 {
		t.Fatalf("400 -> inc = %d, want 450", rig.e.Draft.StackBreakpointDp)
	}
	rig.clickN(&rig.e.StackBpDec, 1)
	if rig.e.Draft.StackBreakpointDp != 400 {
		t.Fatalf("450 -> dec = %d, want 400", rig.e.Draft.StackBreakpointDp)
	}
	rig.clickN(&rig.e.StackBpDec, 1)
	if rig.e.Draft.StackBreakpointDp != 0 {
		t.Fatalf("400 -> dec = %d, want 0 (off)", rig.e.Draft.StackBreakpointDp)
	}
	rig.e.Draft.StackBreakpointDp = 2000
	rig.frame()
	rig.clickN(&rig.e.StackBpInc, 1)
	if rig.e.Draft.StackBreakpointDp != 2000 {
		t.Fatalf("inc at max = %d, want 2000", rig.e.Draft.StackBreakpointDp)
	}
}

func TestEditorRig_FloatSteppers(t *testing.T) {
	rig := newEditorRig(t, image.Pt(900, 4000))
	rig.e.Draft.UIScale = 1.0
	rig.frame()
	rig.clickN(&rig.e.UIScaleInc, 1)
	if got := rig.e.Draft.UIScale; got <= 1.0 || got > 1.1 {
		t.Fatalf("UIScale inc = %v, want ~1.05", got)
	}
	rig.e.Draft.UIScale = 2.0
	rig.frame()
	rig.clickN(&rig.e.UIScaleInc, 1)
	if rig.e.Draft.UIScale != 2.0 {
		t.Errorf("UIScale inc at max = %v, want 2.0", rig.e.Draft.UIScale)
	}
	rig.e.Draft.UIScale = 0.75
	rig.frame()
	rig.clickN(&rig.e.UIScaleDec, 1)
	if rig.e.Draft.UIScale != 0.75 {
		t.Errorf("UIScale dec at min = %v, want 0.75", rig.e.Draft.UIScale)
	}

	rig.e.Draft.DefaultSplitRatio = 0.5
	rig.frame()
	rig.clickN(&rig.e.SplitRatioInc, 1)
	if got := rig.e.Draft.DefaultSplitRatio; got <= 0.5 || got > 0.6 {
		t.Fatalf("SplitRatio inc = %v, want ~0.55", got)
	}
	rig.e.Draft.DefaultSplitRatio = 0.8
	rig.frame()
	rig.clickN(&rig.e.SplitRatioInc, 1)
	if rig.e.Draft.DefaultSplitRatio != 0.8 {
		t.Errorf("SplitRatio inc at max = %v, want 0.8", rig.e.Draft.DefaultSplitRatio)
	}
	rig.e.Draft.DefaultSplitRatio = 0.2
	rig.frame()
	rig.clickN(&rig.e.SplitRatioDec, 1)
	if rig.e.Draft.DefaultSplitRatio != 0.2 {
		t.Errorf("SplitRatio dec at min = %v, want 0.2", rig.e.Draft.DefaultSplitRatio)
	}
}

func TestEditorRig_SyntaxSwatchTogglesPicker(t *testing.T) {
	rig := newEditorRig(t, image.Pt(1000, 20000))
	rig.e.Category = 0
	rig.e.ThemeColorsExpanded = true
	rig.frames(2)

	rig.clickN(&rig.e.SyntaxSwatchBtns[0], 1)
	if rig.e.ColorPicker.Kind != colorpicker.KindSyntax || rig.e.ColorPicker.OpenIdx != 0 {
		t.Fatalf("swatch click should open the syntax picker: kind=%v idx=%d",
			rig.e.ColorPicker.Kind, rig.e.ColorPicker.OpenIdx)
	}
	rig.clickN(&rig.e.SyntaxSwatchBtns[0], 1)
	if rig.e.ColorPicker.IsOpen() {
		t.Fatal("clicking the same swatch again should close the picker")
	}
	rig.clickN(&rig.e.SyntaxSwatchBtns[0], 1)
	rig.clickN(&rig.e.SyntaxSwatchBtns[1], 1)
	if rig.e.ColorPicker.OpenIdx != 1 {
		t.Fatalf("clicking a different swatch should retarget: idx=%d", rig.e.ColorPicker.OpenIdx)
	}
}

func TestEditorRig_ThemeSwatchTogglesPicker(t *testing.T) {
	rig := newEditorRig(t, image.Pt(1000, 20000))
	rig.e.Category = 0
	rig.e.ThemeColorsExpanded = true
	rig.frames(2)

	rig.clickN(&rig.e.ThemeColorSwatchBtns[0], 1)
	if rig.e.ColorPicker.Kind != colorpicker.KindTheme || rig.e.ColorPicker.OpenIdx != 0 {
		t.Fatalf("swatch click should open the theme picker: kind=%v idx=%d",
			rig.e.ColorPicker.Kind, rig.e.ColorPicker.OpenIdx)
	}
	rig.clickN(&rig.e.ThemeColorSwatchBtns[0], 1)
	if rig.e.ColorPicker.IsOpen() {
		t.Fatal("clicking the same swatch again should close the picker")
	}
}

func TestEditorRig_ColorPickerCloseButton(t *testing.T) {
	rig := newEditorRig(t, image.Pt(1000, 20000))
	rig.e.Category = 0
	rig.e.ThemeColorsExpanded = true
	rig.frames(2)
	rig.clickN(&rig.e.ThemeColorSwatchBtns[0], 1)
	if !rig.e.ColorPicker.IsOpen() {
		t.Fatal("precondition: picker must be open")
	}
	rig.clickN(&rig.e.ColorPicker.CloseBtn, 1)
	if rig.e.ColorPicker.IsOpen() {
		t.Fatal("CloseBtn should close the picker")
	}
}

func TestEditorRig_PickerHSVWritesOverride(t *testing.T) {
	rig := newEditorRig(t, image.Pt(1000, 20000))
	rig.e.Category = 0
	rig.e.ThemeColorsExpanded = true
	rig.frames(2)

	rig.clickN(&rig.e.ThemeColorSwatchBtns[0], 1)
	rig.e.ColorPicker.H, rig.e.ColorPicker.S, rig.e.ColorPicker.V = 0.5, 1, 1
	rig.frame()

	hex := rig.e.ThemeColorEditors[0].Text()
	if !strings.HasPrefix(hex, "#") {
		t.Fatalf("dragging the picker should write a hex override, got %q", hex)
	}
	if rig.e.Draft.ThemeOverrides == nil {
		t.Fatal("ThemeOverrides map should have been created")
	}

	rig.clickN(&rig.e.SyntaxSwatchBtns[0], 1)
	rig.e.ColorPicker.H, rig.e.ColorPicker.S, rig.e.ColorPicker.V = 0.25, 1, 1
	rig.frame()
	if !strings.HasPrefix(rig.e.SyntaxOverrideEditors[0].Text(), "#") {
		t.Fatalf("syntax picker should write a hex override, got %q", rig.e.SyntaxOverrideEditors[0].Text())
	}
	if rig.e.Draft.SyntaxOverrides == nil {
		t.Fatal("SyntaxOverrides map should have been created")
	}
}

func TestEditorRig_ResetButtonsClearOverrides(t *testing.T) {
	rig := newEditorRig(t, image.Pt(1000, 20000))
	rig.e.Category = 0
	rig.e.ThemeColorsExpanded = true
	rig.frames(2)

	rig.e.ThemeColorEditors[0].SetText("#123456")
	rig.e.putThemeOverride(0, "#123456")
	rig.e.SyntaxOverrideEditors[0].SetText("#654321")
	rig.e.putOverride(0, "#654321")
	rig.frame()

	rig.clickN(&rig.e.ThemeColorResetBtns[0], 1)
	if rig.e.ThemeColorEditors[0].Text() != "" {
		t.Errorf("theme reset should clear the editor, got %q", rig.e.ThemeColorEditors[0].Text())
	}
	rig.clickN(&rig.e.SyntaxResetBtns[0], 1)
	if rig.e.SyntaxOverrideEditors[0].Text() != "" {
		t.Errorf("syntax reset should clear the editor, got %q", rig.e.SyntaxOverrideEditors[0].Text())
	}
	if rig.e.Draft.ThemeOverrides != nil {
		t.Errorf("last theme override removed should nil the map, got %+v", rig.e.Draft.ThemeOverrides)
	}
	if rig.e.Draft.SyntaxOverrides != nil {
		t.Errorf("last syntax override removed should nil the map, got %+v", rig.e.Draft.SyntaxOverrides)
	}
}

func TestEditorRig_ResetButtonClosesOpenPickerForSameIndex(t *testing.T) {
	rig := newEditorRig(t, image.Pt(1000, 20000))
	rig.e.Category = 0
	rig.e.ThemeColorsExpanded = true
	rig.frames(2)

	rig.clickN(&rig.e.ThemeColorSwatchBtns[1], 1)
	rig.clickN(&rig.e.ThemeColorResetBtns[1], 1)
	if rig.e.ColorPicker.IsOpen() {
		t.Error("resetting the swatch under the open picker should close it")
	}

	rig.clickN(&rig.e.SyntaxSwatchBtns[1], 1)
	rig.clickN(&rig.e.SyntaxResetBtns[1], 1)
	if rig.e.ColorPicker.IsOpen() {
		t.Error("resetting the syntax swatch under the open picker should close it")
	}

	rig.clickN(&rig.e.SyntaxSwatchBtns[1], 1)
	rig.clickN(&rig.e.SyntaxResetBtns[2], 1)
	if !rig.e.ColorPicker.IsOpen() {
		t.Error("resetting a different swatch must leave the picker open")
	}
}

func TestEditorRig_ResetAllButtons(t *testing.T) {
	rig := newEditorRig(t, image.Pt(1000, 20000))
	rig.e.Category = 0
	rig.e.ThemeColorsExpanded = true
	rig.frames(2)

	rig.e.putThemeOverride(0, "#111111")
	rig.e.putOverride(0, "#222222")
	rig.e.ThemeColorEditors[0].SetText("#111111")
	rig.e.SyntaxOverrideEditors[0].SetText("#222222")
	rig.frame()

	rig.clickN(&rig.e.ThemeColorResetAllBtn, 1)
	if rig.e.Draft.ThemeOverrides != nil {
		t.Errorf("reset all should drop theme overrides, got %+v", rig.e.Draft.ThemeOverrides)
	}
	for i := range rig.e.ThemeColorEditors {
		if rig.e.ThemeColorEditors[i].Text() != "" {
			t.Fatalf("theme editor %d not cleared: %q", i, rig.e.ThemeColorEditors[i].Text())
		}
	}

	rig.clickN(&rig.e.SyntaxResetAllBtn, 1)
	if rig.e.Draft.SyntaxOverrides != nil {
		t.Errorf("reset all should drop syntax overrides, got %+v", rig.e.Draft.SyntaxOverrides)
	}
	for i := range rig.e.SyntaxOverrideEditors {
		if rig.e.SyntaxOverrideEditors[i].Text() != "" {
			t.Fatalf("syntax editor %d not cleared: %q", i, rig.e.SyntaxOverrideEditors[i].Text())
		}
	}
}

func TestEditorRig_ResetAllOnEmptyOverridesIsNoop(t *testing.T) {
	rig := newEditorRig(t, image.Pt(1000, 4000))
	rig.frame()
	rig.clickN(&rig.e.ThemeColorResetAllBtn, 1)
	rig.clickN(&rig.e.SyntaxResetAllBtn, 1)
	if rig.e.Draft.ThemeOverrides != nil || rig.e.Draft.SyntaxOverrides != nil {
		t.Fatal("reset all on empty overrides should keep the maps nil")
	}
}

func TestEditorRig_SpoilerHeadersToggle(t *testing.T) {
	rig := newEditorRig(t, image.Pt(1000, 4000))
	rig.e.Category = 0
	rig.frames(2)
	rig.clickN(&rig.e.ThemeColorsHeaderBtn, 1)
	if !rig.e.ThemeColorsExpanded {
		t.Fatal("header click should expand the theme colors spoiler")
	}
	rig.clickN(&rig.e.ThemeColorsHeaderBtn, 1)
	if rig.e.ThemeColorsExpanded {
		t.Fatal("second header click should collapse the spoiler")
	}
	rig.clickN(&rig.e.SyntaxColorsHeaderBtn, 1)
	if !rig.e.SyntaxColorsExpanded {
		t.Fatal("header click should expand the syntax colors spoiler")
	}
}

func TestEditorRig_SwitchingThemeResyncsColorEditors(t *testing.T) {
	rig := newEditorRig(t, image.Pt(1000, 20000))
	rig.e.Category = 0
	rig.e.ThemeColorsExpanded = true
	rig.frames(2)

	rig.e.Draft.ThemeOverrides = map[string]model.ThemeColorOverride{}
	rig.e.putThemeOverride(0, "#abcdef")
	rig.e.themeEditorsThemeID = ""
	rig.frame()
	if got := rig.e.ThemeColorEditors[0].Text(); got != "#abcdef" {
		t.Fatalf("editor should show the stored override, got %q", got)
	}

	other := theme.Registry[0].ID
	if other == rig.e.Draft.Theme {
		other = theme.Registry[1].ID
	}
	rig.e.Draft.Theme = other
	rig.frame()
	if got := rig.e.ThemeColorEditors[0].Text(); got != "" {
		t.Fatalf("switching theme should clear the editor for a theme with no override, got %q", got)
	}
}

func TestEditorRig_TextEditorChangesPropagateToDraft(t *testing.T) {
	rig := newEditorRig(t, image.Pt(1000, 4000))
	rig.e.Category = 2
	rig.frames(2)
	rig.e.UserAgentEditor.SetText("  custom-agent  ")
	rig.e.ProxyEditor.SetText(" http://proxy.local:8080 ")
	rig.e.Apply(rig.host)

	if rig.e.Draft.UserAgent != "custom-agent" {
		t.Errorf("UserAgent = %q", rig.e.Draft.UserAgent)
	}
	if rig.e.Draft.Proxy != "http://proxy.local:8080" {
		t.Errorf("Proxy = %q", rig.e.Draft.Proxy)
	}
	if rig.cur.UserAgent != "custom-agent" {
		t.Errorf("Apply should write through to host.Current, got %q", rig.cur.UserAgent)
	}
}

func TestEditorRig_EmptyUserAgentFallsBackOnApply(t *testing.T) {
	rig := newEditorRig(t, image.Pt(900, 600))
	rig.frame()
	rig.e.UserAgentEditor.SetText("   ")
	rig.e.Apply(rig.host)
	if rig.e.Draft.UserAgent == "" {
		t.Fatal("blank User-Agent should be replaced by the default")
	}
	if !strings.Contains(rig.e.Draft.UserAgent, "Mozilla") {
		t.Errorf("UserAgent = %q, want the built-in default", rig.e.Draft.UserAgent)
	}
}

func TestEditorRig_DefaultHeadersRoundTrip(t *testing.T) {
	src := []model.DefaultHeader{
		{Key: "Accept", Value: "application/json"},
		{Key: "X-Trace", Value: "1"},
	}
	txt := headersToText(src)
	if txt != "Accept: application/json\nX-Trace: 1" {
		t.Fatalf("headersToText = %q", txt)
	}
	got := textToHeaders("# comment\n" + txt + "\nbad-line\n: novalue\n\n")
	if len(got) != len(src) {
		t.Fatalf("textToHeaders returned %d headers, want %d: %+v", len(got), len(src), got)
	}
	for i := range src {
		if got[i] != src[i] {
			t.Errorf("header %d = %+v, want %+v", i, got[i], src[i])
		}
	}
}

func TestEditorRig_NilEditorLayoutDoesNotPanic(t *testing.T) {
	rig := newEditorRig(t, image.Pt(800, 600))
	var nilE *Editor
	gtx := rig.gtx()
	d := nilE.Layout(gtx, rig.host)
	rig.r.Frame(gtx.Ops)
	if d.Size.X <= 0 {
		t.Fatalf("nil editor layout returned %+v", d.Size)
	}
	nilE.Apply(rig.host)
	nilE.Reset()
}

func TestEditorRig_LayoutIsStableAcrossManyFrames(t *testing.T) {
	rig := newEditorRig(t, image.Pt(900, 700))
	for cat := range settingsCategories {
		rig.e.Category = cat
		rig.frames(3)
	}
	saves := rig.saves
	rig.frames(5)
	if rig.saves != saves {
		t.Fatalf("idle frames must not trigger saves: %d -> %d", saves, rig.saves)
	}
}

func TestHeadersToText(t *testing.T) {
	if got := headersToText(nil); got != "" {
		t.Errorf("nil → %q, want empty", got)
	}
	if got := headersToText([]model.DefaultHeader{}); got != "" {
		t.Errorf("empty slice → %q", got)
	}
	in := []model.DefaultHeader{
		{Key: "X-A", Value: "1"},
		{Key: "  ", Value: "skipped"},
		{Key: "X-B", Value: ""},
	}
	got := headersToText(in)
	want := "X-A: 1\nX-B: "
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestTextToHeaders(t *testing.T) {
	if got := textToHeaders(""); got != nil {
		t.Errorf("empty → %v", got)
	}
	if got := textToHeaders("   \n   "); got != nil {
		t.Errorf("whitespace-only → %v", got)
	}
	in := "X-A: 1\n# comment\nX-B:2\nbad-line-no-colon\n: missingkey\nX-C: with: colons"
	got := textToHeaders(in)
	want := []model.DefaultHeader{
		{Key: "X-A", Value: "1"},
		{Key: "X-B", Value: "2"},
		{Key: "X-C", Value: "with: colons"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d headers, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("[%d] %+v != %+v", i, got[i], want[i])
		}
	}
}

func TestTextToHeaders_RoundTrip(t *testing.T) {
	in := []model.DefaultHeader{
		{Key: "Accept", Value: "application/json"},
		{Key: "X-Custom", Value: "val with spaces"},
	}
	text := headersToText(in)
	out := textToHeaders(text)
	if len(out) != len(in) {
		t.Fatalf("len mismatch: %d vs %d", len(out), len(in))
	}
	for i := range in {
		if out[i] != in[i] {
			t.Errorf("[%d] %+v != %+v", i, out[i], in[i])
		}
	}
}

func markBlurred(t *testing.T, ed *widget.Editor) {
	t.Helper()
	stepperWasFocused[ed] = true
	t.Cleanup(func() { delete(stepperWasFocused, ed) })
}

func TestIntStepperUpdate_BlurCommits(t *testing.T) {
	cases := []struct {
		name     string
		typed    string
		current  int
		lo, hi   int
		wantVal  int
		wantOK   bool
		wantText string
	}{
		{"in-range", "20", 14, 10, 28, 20, true, "20"},
		{"clamped-high", "999", 14, 10, 28, 28, true, "28"},
		{"clamped-low", "-5", 14, 10, 28, 10, true, "10"},
		{"percent-suffix", "70%", 50, 20, 80, 70, true, "70"},
		{"whitespace", "  17  ", 14, 10, 28, 17, true, "17"},
		{"same-value", "14", 14, 10, 28, 14, false, "14"},
		{"unparseable", "abc", 14, 10, 28, 14, false, "14"},
		{"empty", "", 14, 10, 28, 14, false, "14"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gtx := makeGtx(200, 30)
			ed := new(widget.Editor)
			ed.SetText(tc.typed)
			markBlurred(t, ed)

			v, ok := intStepperUpdate(gtx, ed, tc.current, tc.lo, tc.hi)
			if v != tc.wantVal || ok != tc.wantOK {
				t.Fatalf("got (%d, %v), want (%d, %v)", v, ok, tc.wantVal, tc.wantOK)
			}
			if ed.Text() != tc.wantText {
				t.Errorf("editor text = %q, want %q", ed.Text(), tc.wantText)
			}
		})
	}
}

func TestIntStepperUpdate_BlurLatchClearsAfterCommit(t *testing.T) {
	gtx := makeGtx(200, 30)
	ed := new(widget.Editor)
	ed.SetText("22")
	markBlurred(t, ed)

	if v, ok := intStepperUpdate(gtx, ed, 14, 10, 28); !ok || v != 22 {
		t.Fatalf("first call: got (%d, %v), want (22, true)", v, ok)
	}
	if stepperWasFocused[ed] {
		t.Fatal("blur latch should be cleared after the commit frame")
	}
	if _, ok := intStepperUpdate(gtx, ed, 22, 10, 28); ok {
		t.Fatal("second call must not re-commit")
	}
}

func TestFloatStepperUpdate_BlurCommits(t *testing.T) {
	cases := []struct {
		name     string
		typed    string
		current  float32
		lo, hi   float32
		prec     int
		mult     float32
		wantVal  float32
		wantOK   bool
		wantText string
	}{
		{"scale-in-range", "1.50", 1.0, 0.75, 2.0, 2, 1.0, 1.5, true, "1.50"},
		{"scale-clamp-high", "9", 1.0, 0.75, 2.0, 2, 1.0, 2.0, true, "2.00"},
		{"scale-clamp-low", "0.1", 1.0, 0.75, 2.0, 2, 1.0, 0.75, true, "0.75"},
		{"scale-x-suffix", "1.25x", 1.0, 0.75, 2.0, 2, 1.0, 1.25, true, "1.25"},
		{"ratio-percent", "70%", 0.5, 0.2, 0.8, 0, 100, 0.7, true, "70"},
		{"ratio-clamp-high", "95", 0.5, 0.2, 0.8, 0, 100, 0.8, true, "80"},
		{"ratio-clamp-low", "5", 0.5, 0.2, 0.8, 0, 100, 0.2, true, "20"},
		{"same-value", "50", 0.5, 0.2, 0.8, 0, 100, 0.5, false, "50"},
		{"unparseable", "wide", 0.5, 0.2, 0.8, 0, 100, 0.5, false, "50"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gtx := makeGtx(200, 30)
			ed := new(widget.Editor)
			ed.SetText(tc.typed)
			markBlurred(t, ed)

			v, ok := floatStepperUpdate(gtx, ed, tc.current, tc.lo, tc.hi, tc.prec, tc.mult)
			if ok != tc.wantOK {
				t.Fatalf("ok = %v, want %v (v=%v)", ok, tc.wantOK, v)
			}
			if d := v - tc.wantVal; d > 1e-6 || d < -1e-6 {
				t.Fatalf("value = %v, want %v", v, tc.wantVal)
			}
			if ed.Text() != tc.wantText {
				t.Errorf("editor text = %q, want %q", ed.Text(), tc.wantText)
			}
		})
	}
}

func TestStepperUpdate_ForcesSingleLineSubmit(t *testing.T) {
	gtx := makeGtx(200, 30)
	ed := new(widget.Editor)
	intStepperUpdate(gtx, ed, 1, 0, 10)
	if !ed.SingleLine || !ed.Submit {
		t.Error("intStepperUpdate must force SingleLine and Submit")
	}
	fed := new(widget.Editor)
	floatStepperUpdate(gtx, fed, 1, 0, 10, 2, 1)
	if !fed.SingleLine || !fed.Submit {
		t.Error("floatStepperUpdate must force SingleLine and Submit")
	}
}

func TestDefaultLabelHelpers(t *testing.T) {
	if got := defaultShownHidden(true); got != "Default: hidden." {
		t.Errorf("defaultShownHidden(true) = %q", got)
	}
	if got := defaultShownHidden(false); got != "Default: shown." {
		t.Errorf("defaultShownHidden(false) = %q", got)
	}
	if got := defaultOnOff(true); got != "Default: on." {
		t.Errorf("defaultOnOff(true) = %q", got)
	}
	if got := defaultOnOff(false); got != "Default: off." {
		t.Errorf("defaultOnOff(false) = %q", got)
	}
	if got := defaultTimeout(0, "never"); got != "Default: never." {
		t.Errorf("defaultTimeout(0) = %q", got)
	}
	if got := defaultTimeout(30, "never"); got != "Default: 30 s." {
		t.Errorf("defaultTimeout(30) = %q", got)
	}
}

func TestTextToHeaders_SkipsBlankKeys(t *testing.T) {
	got := textToHeaders("   : value\n:\nOK: 1\n")
	if len(got) != 1 || got[0].Key != "OK" || got[0].Value != "1" {
		t.Fatalf("textToHeaders = %+v, want a single OK:1 header", got)
	}
	if textToHeaders("   \n\n") != nil {
		t.Error("blank input should yield nil")
	}
}

func padRight(s string, n int) string {
	if len(s) >= n {
		return s
	}
	return s + strings.Repeat(" ", n-len(s))
}

func nrgbaText(c color.NRGBA) string {
	return "{" + strconv.Itoa(int(c.R)) + " " + strconv.Itoa(int(c.G)) + " " + strconv.Itoa(int(c.B)) + " " + strconv.Itoa(int(c.A)) + "}"
}

func TestEditorFlagsAnInvalidProxyUnderTheField(t *testing.T) {
	rig := newEditorRig(t, image.Pt(1000, 4000))
	rig.e.Category = 2
	rig.e.ProxyEditor.SetText("proxy.example.test:abc")
	rig.frames(2)
	problem := rig.e.proxyProblem()
	if !strings.Contains(problem, "Invalid proxy") || !strings.Contains(problem, "proxy.example.test:abc") {
		t.Errorf("an unparsable proxy must be reported next to the field, got %q", problem)
	}
	rig.e.ProxyEditor.SetText("http://proxy.example.test:8080")
	rig.frames(2)
	if problem := rig.e.proxyProblem(); problem != "" {
		t.Errorf("a valid proxy is flagged: %q", problem)
	}
	rig.e.ProxyEditor.SetText("")
	if problem := rig.e.proxyProblem(); problem != "" {
		t.Errorf("an empty proxy is flagged: %q", problem)
	}
}

func TestEditorRig_TabAutoCloseSelector(t *testing.T) {
	rig := newEditorRig(t, image.Pt(1000, 4000))
	rig.e.Category = 0
	rig.frames(2)
	for i, opt := range model.TabAutoCloseOptions {
		rig.clickN(&rig.e.TabAutoCloseSel, 1)
		if !rig.e.TabAutoCloseOpen {
			t.Fatalf("option %d: clicking the selector must open the list", i)
		}
		rig.clickN(&rig.e.TabAutoCloseItems[i], 1)
		if rig.e.Draft.TabAutoClose != opt.Value || rig.e.TabAutoCloseOpen {
			t.Fatalf("option %d: draft = %q open=%v, want %q and closed", i, rig.e.Draft.TabAutoClose, rig.e.TabAutoCloseOpen, opt.Value)
		}
	}
	if tabAutoCloseLabel("") != "2 weeks" || tabAutoCloseLabel("off") != "never" {
		t.Error("labels")
	}

	sx, sy := float32(-1), float32(-1)
	for y := float32(0); y < 4000 && sx < 0; y += 6 {
		for _, x := range []float32{260, 300, 340} {
			rig.r.Queue(pointer.Event{Kind: pointer.Move, Position: f32.Pt(x, y), Source: pointer.Mouse})
			rig.frame()
			if rig.e.TabAutoCloseSel.Hovered() {
				sx, sy = x, y+2
				break
			}
		}
	}
	if sx < 0 {
		t.Fatal("selector not found on the page")
	}
	click := func(x, y float32) {
		rig.r.Queue(
			pointer.Event{Kind: pointer.Move, Position: f32.Pt(x, y), Source: pointer.Mouse},
			pointer.Event{Kind: pointer.Press, Position: f32.Pt(x, y), Source: pointer.Mouse, Buttons: pointer.ButtonPrimary},
		)
		rig.frame()
		rig.r.Queue(pointer.Event{Kind: pointer.Release, Position: f32.Pt(x, y), Source: pointer.Mouse})
		rig.frames(2)
	}
	click(sx, sy)
	if !rig.e.TabAutoCloseOpen {
		t.Fatal("a real click opens the list")
	}
	click(sx, sy)
	if rig.e.TabAutoCloseOpen {
		t.Error("clicking the selector again closes the list instead of reopening it")
	}
	click(sx, sy)
	click(900, sy+600)
	if rig.e.TabAutoCloseOpen {
		t.Error("a click outside closes the list")
	}
	click(sx, sy)
	iy := float32(-1)
	for y := sy + 10; y < sy+400; y += 3 {
		rig.r.Queue(pointer.Event{Kind: pointer.Move, Position: f32.Pt(sx, y), Source: pointer.Mouse})
		rig.frame()
		if rig.e.TabAutoCloseItems[3].Hovered() {
			iy = y
			break
		}
	}
	if iy < 0 {
		t.Fatal("the list items are not under the pointer below the selector")
	}
	click(sx, iy)
	if rig.e.Draft.TabAutoClose != model.TabAutoCloseOptions[3].Value || rig.e.TabAutoCloseOpen {
		t.Errorf("clicking a list item picks it: %q open=%v", rig.e.Draft.TabAutoClose, rig.e.TabAutoCloseOpen)
	}
	click(sx, sy)
	rig.r.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	rig.frames(2)
	if rig.e.TabAutoCloseOpen {
		t.Error("escape closes the list")
	}
	if rig.closes != 0 {
		t.Errorf("escape on the open list must not close settings: closes=%d", rig.closes)
	}
}

func TestEditorTabAutoCloseRoundTrip(t *testing.T) {
	cur := model.DefaultSettings()
	cur.TabAutoClose = "1d"
	cur.TabAutoCloseUnsaved = true
	e := NewEditor(cur)
	if !e.TabAutoCloseUnsaved.Value || e.Draft.TabAutoClose != "1d" {
		t.Fatal("NewEditor seeds the auto-close settings")
	}
	e.TabAutoCloseUnsaved.Value = false
	e.Draft.TabAutoClose = "1m"
	host := &Host{Current: &cur, OnSave: func() {}}
	e.Apply(host)
	if cur.TabAutoCloseUnsaved || cur.TabAutoClose != "1m" {
		t.Errorf("Apply writes them back: %q %v", cur.TabAutoClose, cur.TabAutoCloseUnsaved)
	}
	e.TabAutoCloseUnsaved.Value = true
	e.Reset()
	if e.TabAutoCloseUnsaved.Value || e.Draft.TabAutoClose != model.TabAutoCloseDefault {
		t.Error("Reset restores the defaults")
	}
}
