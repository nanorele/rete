//go:build linux && !nox11

package explorer

import (
	"image"
	"io"
	"strings"

	"rete/internal/browser"
	"rete/internal/browser/wlnest"

	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/io/clipboard"
	"github.com/nanorele/gio/io/event"
	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/io/transfer"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/op/clip"
	"github.com/nanorele/gio/op/paint"
)

type nestedLayer struct {
	gen  uint64
	img  *image.RGBA
	op   paint.ImageOp
	used bool
}

type nestedState struct {
	tag     int
	srv     *wlnest.Server
	layers  map[uint64]*nestedLayer
	buttons pointer.Buttons
	focused bool
	copied  chan string
}

var nestedButtons = [...]struct {
	gio pointer.Buttons
	wl  uint32
}{
	{pointer.ButtonPrimary, wlnest.ButtonLeft},
	{pointer.ButtonSecondary, wlnest.ButtonRight},
	{pointer.ButtonTertiary, wlnest.ButtonMiddle},
	{pointer.ButtonQuaternary, wlnest.ButtonBack},
	{pointer.ButtonQuinary, wlnest.ButtonForward},
}

func (s *Section) nestedFor(srv *wlnest.Server) *nestedState {
	n := s.nested
	if n == nil {
		n = &nestedState{layers: make(map[uint64]*nestedLayer), copied: make(chan string, 4)}
		s.nested = n
	}
	if n.srv != srv {
		if n.srv != nil {
			n.srv.OnCopy(nil)
			n.srv.KeyboardFocus(false)
			n.srv.PointerLeave()
		}
		n.srv = srv
		n.buttons = 0
		n.focused = false
		n.layers = make(map[uint64]*nestedLayer)
		copied, invalidate := n.copied, s.invalidate
		srv.OnCopy(func(text string) {
			select {
			case copied <- text:
			default:
			}
			invalidate()
		})
	}
	return n
}

func scrollSteps(v float32) (wheel, smooth float64) {
	if v >= 100 || v <= -100 {
		return float64(v) / 10, 0
	}
	return 0, float64(v)
}

func (s *Section) layoutNested(gtx layout.Context, v *browser.View, size image.Point) bool {
	srv := v.Nested()
	if srv == nil {
		return false
	}
	n := s.nestedFor(srv)
	srv.SetScale(int(gtx.Metric.PxPerDp + 0.5))
	area := clip.Rect{Max: size}.Push(gtx.Ops)
	defer area.Pop()
	event.Op(gtx.Ops, &n.tag)
	focused, claimed := n.focused, false
	if s.focusPage {
		s.focusPage = false
		gtx.Execute(key.FocusCmd{Tag: &n.tag})
		claimed = true
	}
	for {
		ev, ok := gtx.Event(
			pointer.Filter{
				Target:  &n.tag,
				Kinds:   pointer.Press | pointer.Release | pointer.Move | pointer.Drag | pointer.Enter | pointer.Leave | pointer.Cancel | pointer.Scroll,
				ScrollX: pointer.ScrollRange{Min: -1 << 24, Max: 1 << 24},
				ScrollY: pointer.ScrollRange{Min: -1 << 24, Max: 1 << 24},
			},
			key.FocusFilter{Target: &n.tag},
			transfer.TargetFilter{Target: &n.tag, Type: "application/text"},
		)
		if !ok {
			break
		}
		switch e := ev.(type) {
		case key.FocusEvent:
			focused = e.Focus
		case transfer.DataEvent:
			rc := e.Open()
			data, err := io.ReadAll(io.LimitReader(rc, 8<<20))
			_ = rc.Close()
			if err == nil {
				srv.SetClipboard(string(data))
			}
		case pointer.Event:
			switch e.Kind {
			case pointer.Leave, pointer.Cancel:
				if e.Kind == pointer.Cancel || n.buttons == 0 {
					for _, b := range nestedButtons {
						if n.buttons&b.gio != 0 {
							srv.PointerButton(b.wl, false)
						}
					}
					n.buttons = 0
					srv.PointerLeave()
				}
			case pointer.Scroll:
				srv.PointerMotion(float64(e.Position.X), float64(e.Position.Y))
				wx, sx := scrollSteps(e.Scroll.X)
				wy, sy := scrollSteps(e.Scroll.Y)
				srv.PointerAxis(wx, wy)
				srv.PointerScroll(sx, sy)
			default:
				srv.PointerMotion(float64(e.Position.X), float64(e.Position.Y))
				if e.Kind == pointer.Press {
					if !gtx.Focused(&n.tag) {
						gtx.Execute(key.FocusCmd{Tag: &n.tag})
					}
					claimed = true
				}
				if e.Kind == pointer.Press || e.Kind == pointer.Release {
					for _, b := range nestedButtons {
						was, is := n.buttons&b.gio != 0, e.Buttons&b.gio != 0
						if was != is {
							srv.PointerButton(b.wl, is)
						}
					}
					n.buttons = e.Buttons
					at := image.Pt(int(e.Position.X), int(e.Position.Y))
					if n.buttons == 0 && !at.In(image.Rectangle{Max: size}) {
						srv.PointerLeave()
					}
				}
			}
		}
	}
	if claimed {
		focused = true
	} else if !gtx.Focused(&n.tag) {
		focused = false
	}
	srv.KeyboardFocus(focused)
	n.focused = focused
	if srv.PasteExpected() && focused {
		gtx.Execute(clipboard.ReadCmd{Tag: &n.tag})
	}
	for {
		select {
		case text := <-n.copied:
			gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(text))})
			continue
		default:
		}
		break
	}

	sc := srv.Scene()
	for _, l := range n.layers {
		l.used = false
	}
	draw := func(l wlnest.Layer) {
		cached := n.layers[l.Key]
		if cached == nil || cached.gen != l.Gen || cached.img != l.Img {
			cached = &nestedLayer{gen: l.Gen, img: l.Img, op: paint.NewImageOp(l.Img)}
			if l.Scale == 1 {
				cached.op.Filter = paint.FilterNearest
			}
			n.layers[l.Key] = cached
		}
		cached.used = true
		off := op.Offset(l.Pos).Push(gtx.Ops)
		if l.Scale != 1 && l.Scale > 0 {
			op.Affine(f32.Affine2D{}.Scale(f32.Point{}, f32.Pt(l.Scale, l.Scale))).Add(gtx.Ops)
		}
		box := clip.Rect{Max: l.Img.Bounds().Size()}.Push(gtx.Ops)
		cached.op.Add(gtx.Ops)
		paint.PaintOp{}.Add(gtx.Ops)
		box.Pop()
		off.Pop()
	}
	for _, l := range sc.Layers {
		draw(l)
	}
	if sc.Cursor != nil {
		c := *sc.Cursor
		c.Key |= 1 << 62
		draw(c)
	}
	if sc.HideCursor {
		pointer.CursorNone.Add(gtx.Ops)
	} else {
		pointer.CursorDefault.Add(gtx.Ops)
	}
	for k, l := range n.layers {
		if !l.used {
			delete(n.layers, k)
		}
	}
	return true
}

func drawnView(v *browser.View) bool { return v.Nested() != nil }
