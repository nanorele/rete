package mitm

import (
	"image"
	"image/color"
	"testing"
	"time"

	"rete/internal/ui/theme"

	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/io/input"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget"
	"github.com/nanorele/gio/widget/material"
)

func TestAuditNew_OffSwitchContrastsWithDarkBackground(t *testing.T) {
	th := material.NewTheme()
	var b widget.Bool
	plain := material.Switch(th, &b, "")
	styled := styledSwitch(th, &b, "")
	lum := func(c color.NRGBA) int { return (int(c.R)*299 + int(c.G)*587 + int(c.B)*114) / 1000 }
	bg := lum(theme.BgDark)
	if d := lum(styled.Off) - bg; d < 60 {
		t.Errorf("off-state thumb luminance is only %d above the sidebar background", d)
	}
	if d := lum(styled.Track) - bg; d < 25 {
		t.Errorf("track luminance is only %d above the sidebar background", d)
	}
	if styled.Off == plain.Color.Disabled {
		t.Error("the MITM switches still use the stock off-state colour")
	}
}

func TestSwitchHitAreaMatchesItsBounds(t *testing.T) {
	th := material.NewTheme()
	var b widget.Bool
	var r input.Router
	origin := image.Pt(50, 50)
	frame := func() {
		gtx := layout.Context{
			Ops:         new(op.Ops),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(300, 200)),
			Source:      r.Source(),
			Now:         time.Unix(1700000000, 0),
		}
		st := op.Offset(origin).Push(gtx.Ops)
		styledSwitch(th, &b, "x").Layout(gtx)
		st.Pop()
		r.Frame(gtx.Ops)
	}
	click := func(x, y float32) {
		r.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(x, y)})
		frame()
		r.Queue(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: f32.Pt(x, y)})
		frame()
		frame()
	}
	frame()
	click(50+34, 50+10)
	if !b.Value {
		t.Error("a click on the right end of the track did not toggle the switch")
	}
	b.Value = false
	frame()
	click(50+18, 50-8)
	if b.Value {
		t.Error("a click 8px above the switch toggled it: the hit area is larger than the control")
	}
	click(50+18, 50+28)
	if b.Value {
		t.Error("a click 8px below the switch toggled it: the hit area is larger than the control")
	}
}
