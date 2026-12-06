package netlimit

import (
	"image"
	"testing"

	netlim "rete/internal/netlimit"
	"rete/internal/ui/theme"

	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/gpu/headless"
	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget"
)

func TestP4SectionDoesNotRedrawOnABlindTimer(t *testing.T) {
	rg := newRig(t, image.Pt(900, 700))
	rg.s.mgr.SetOnChange(nil)
	rg.sections(3)
	if rg.s.mgr.State() != netlim.StateIdle {
		t.Fatal("setup: the limiter must be idle")
	}
	if at, ok := rg.r.WakeupTime(); ok {
		t.Errorf("an idle Network Limit section must not schedule a timed redraw on every frame, next wakeup in %v", at.Sub(rg.now))
	}
}

func TestP4SectionRedrawsOncePerTrafficSample(t *testing.T) {
	rg := newRig(t, image.Pt(900, 700))
	rg.s.mgr.SetOnChange(nil)
	if rg.s.sampleArrived() {
		t.Error("a sample that arrives while the section is not shown must not redraw the window")
	}
	rg.section()
	if !rg.s.sampleArrived() {
		t.Fatal("the first sample after the section was drawn must request a redraw")
	}
	if rg.s.sampleArrived() {
		t.Error("without a new frame of the section a second sample must not request another redraw")
	}
	rg.section()
	if !rg.s.sampleArrived() {
		t.Error("each drawn frame of the section arms the next data-driven redraw")
	}
}

func TestP4PickerOpensWithSearchFocusedAndWholeStripClickable(t *testing.T) {
	rg := newRig(t, image.Pt(360, 800))
	rg.s.scope = netlim.ScopeApp
	rg.s.setProcs([]netlim.ProcInfo{{PID: 1, Name: "alpha.exe"}, {PID: 2, Name: "beta.exe"}})
	rg.bodies(2)
	rg.s.pickBtn.Click()
	rg.bodies(3)
	if !rg.s.pickerOpen {
		t.Fatal("setup: the picker must be open")
	}
	if !rg.r.Source().Focused(&rg.s.searchEd) {
		t.Error("opening the process picker must focus its search field, otherwise Enter and typing go nowhere")
	}

	rg.r.Source().Execute(key.FocusCmd{})
	rg.bodies(2)
	pickBottom := float32(-1)
	for y := float32(20); y < 300; y++ {
		rg.move(180, y)
		rg.bodies(2)
		if rg.s.pickBtn.Hovered() {
			pickBottom = y
		}
	}
	if pickBottom < 0 {
		t.Fatal("setup: the application button was not found")
	}
	ringY := float32(-1)
	for y := pickBottom + 1; y < pickBottom+24 && ringY < 0; y++ {
		rg.move(13, y)
		rg.bodies(2)
		if rg.r.Cursor() == pointer.CursorText {
			ringY = y
		}
	}
	if ringY < 0 {
		t.Fatal("the padding around the search field must show the text cursor")
	}
	rg.r.Queue(pointer.Event{Kind: pointer.Press, Position: f32.Pt(13, ringY), Buttons: pointer.ButtonPrimary, Source: pointer.Mouse})
	rg.r.Queue(pointer.Event{Kind: pointer.Release, Position: f32.Pt(13, ringY), Source: pointer.Mouse})
	rg.bodies(3)
	if !rg.r.Source().Focused(&rg.s.searchEd) {
		t.Error("a click on the padding around the search field must focus it")
	}
}

func TestP4ButtonFillCoversItsLabelAtLargeTextSizes(t *testing.T) {
	rg := newRig(t, image.Pt(360, 800))
	var clk widget.Clickable
	sz := image.Pt(200, 80)
	ops := new(op.Ops)
	gtx := layout.Context{Ops: ops, Metric: unit.Metric{PxPerDp: 1, PxPerSp: 2}, Constraints: layout.Constraints{Max: sz}}
	d := button(gtx, rg.host.Theme, &clk, "Start limiting", theme.Danger, theme.DangerFg, true)
	if d.Size.Y <= 30 {
		t.Fatalf("setup: at 2x text the button must be taller than 30px, got %d", d.Size.Y)
	}
	win, err := headless.NewWindow(sz.X, sz.Y)
	if err != nil {
		t.Skipf("headless GPU backend unavailable: %v", err)
	}
	defer win.Release()
	if err := win.Frame(ops); err != nil {
		t.Fatal(err)
	}
	img := image.NewRGBA(image.Rectangle{Max: win.Size()})
	if err := win.Screenshot(img); err != nil {
		t.Fatal(err)
	}
	top, mid, bottom := img.RGBAAt(8, 2), img.RGBAAt(8, d.Size.Y/2), img.RGBAAt(8, d.Size.Y-3)
	if top != mid || bottom != mid {
		t.Errorf("the button fill must cover the whole %dpx tall button: top %v, middle %v, bottom %v", d.Size.Y, top, mid, bottom)
	}
}
