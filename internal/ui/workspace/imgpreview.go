package workspace

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"rete/internal/ui/theme"
	"rete/internal/ui/widgets"

	"github.com/nanorele/gio/app"
	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/io/clipboard"
	"github.com/nanorele/gio/io/event"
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
	_ "golang.org/x/image/bmp"
	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const (
	imgPreviewMaxPixels = 32 << 20
	imgPreviewMaxSide   = 4096
)

type imgPreviewResult struct {
	seq     uint64
	img     image.Image
	natural image.Point
	format  string
	bytes   int
	err     string
}

type imagePreview struct {
	Open     bool
	CloseBtn widget.Clickable

	seq       uint64
	gen       uint64
	loading   bool
	results   chan imgPreviewResult
	imgOp     paint.ImageOp
	drawn     image.Point
	natural   image.Point
	info      string
	errText   string
	backdrop  bool
	card      bool
	listening bool
	decoder   *previewDecoder
}

type previewDecoder struct {
	gate sync.Mutex
	live atomic.Uint64
}

func decodePreviewImage(sel []byte) imgPreviewResult {
	res, _ := decodePreviewImageWhile(sel, nil)
	return res
}

func decodePreviewImageWhile(sel []byte, stale func() bool) (imgPreviewResult, bool) {
	dropped := func() bool { return stale != nil && stale() }
	if dropped() {
		return imgPreviewResult{}, false
	}
	data, ok := decodeBase64Payload(sel, 0)
	if !ok {
		return imgPreviewResult{err: "The selection is not valid base64"}, true
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return imgPreviewResult{err: "Not a supported image: " + err.Error()}, true
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > imgPreviewMaxPixels {
		return imgPreviewResult{err: "Image is too large to preview (" + strconv.Itoa(cfg.Width) + " × " + strconv.Itoa(cfg.Height) + ")"}, true
	}
	if dropped() {
		return imgPreviewResult{}, false
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return imgPreviewResult{err: "Can't decode the image: " + err.Error()}, true
	}
	if dropped() {
		return imgPreviewResult{}, false
	}
	natural := img.Bounds().Size()
	if side := max(natural.X, natural.Y); side > imgPreviewMaxSide {
		w := max(natural.X*imgPreviewMaxSide/side, 1)
		h := max(natural.Y*imgPreviewMaxSide/side, 1)
		dst := image.NewRGBA(image.Rect(0, 0, w, h))
		xdraw.ApproxBiLinear.Scale(dst, dst.Bounds(), img, img.Bounds(), xdraw.Src, nil)
		img = dst
	}
	if dropped() {
		return imgPreviewResult{}, false
	}
	if o, ok := img.(interface{ Opaque() bool }); !ok || !o.Opaque() {
		img = flattenOnChecker(img)
	}
	return imgPreviewResult{img: img, natural: natural, format: strings.ToUpper(format), bytes: len(data)}, true
}

func flattenOnChecker(img image.Image) *image.RGBA {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	cell := max(8, max(w, h)/64)
	light := image.NewUniform(color.RGBA{R: 255, G: 255, B: 255, A: 255})
	dark := image.NewUniform(color.RGBA{R: 204, G: 204, B: 204, A: 255})
	for y := 0; y < h; y += cell {
		for x := 0; x < w; x += cell {
			c := light
			if (x/cell+y/cell)%2 == 1 {
				c = dark
			}
			draw.Draw(dst, image.Rect(x, y, x+cell, y+cell), c, image.Point{}, draw.Src)
		}
	}
	draw.Draw(dst, dst.Bounds(), img, b.Min, draw.Over)
	return dst
}

func (p *imagePreview) Start(sel []byte, gen uint64, win *app.Window) {
	p.reset()
	p.Open = true
	p.loading = true
	p.gen = gen
	if p.results == nil {
		p.results = make(chan imgPreviewResult, 4)
	}
	seq := p.seq
	data := bytes.Clone(sel)
	results := p.results
	dec := p.decoder
	go func() {
		dec.gate.Lock()
		res, ok := decodePreviewImageWhile(data, func() bool { return dec.live.Load() != seq })
		dec.gate.Unlock()
		if !ok {
			return
		}
		res.seq = seq
		select {
		case results <- res:
		default:
		}
		if win != nil {
			win.Invalidate()
		}
	}()
}

func (p *imagePreview) reset() {
	if p.decoder == nil {
		p.decoder = &previewDecoder{}
	}
	p.seq++
	p.decoder.live.Store(p.seq)
	p.listening = false
	p.loading = false
	p.imgOp = paint.ImageOp{}
	p.drawn = image.Point{}
	p.natural = image.Point{}
	p.info = ""
	p.errText = ""
}

func (p *imagePreview) paint(gtx layout.Context, shown image.Point) {
	defer clip.Rect{Max: shown}.Push(gtx.Ops).Pop()
	sx := float32(shown.X) / float32(p.drawn.X)
	sy := float32(shown.Y) / float32(p.drawn.Y)
	defer op.Affine(f32.AffineId().Scale(f32.Point{}, f32.Pt(sx, sy))).Push(gtx.Ops).Pop()
	imgOp := p.imgOp
	if sx > 1 {
		imgOp.Filter = paint.FilterNearest
	}
	imgOp.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
}

func (p *imagePreview) Close() {
	p.reset()
	p.Open = false
}

func (p *imagePreview) poll() {
	for {
		select {
		case res := <-p.results:
			if res.seq != p.seq || !p.Open {
				continue
			}
			p.loading = false
			if res.err != "" {
				p.errText = res.err
				continue
			}
			p.imgOp = paint.NewImageOp(res.img)
			p.drawn = res.img.Bounds().Size()
			p.natural = res.natural
			p.info = res.format + " · " + strconv.Itoa(res.natural.X) + " × " + strconv.Itoa(res.natural.Y) + " · " + formatSize(int64(res.bytes))
		default:
			return
		}
	}
}

func (p *imagePreview) fit(avail image.Point, pxPerDp float32) image.Point {
	if p.natural.X <= 0 || p.natural.Y <= 0 {
		return image.Point{}
	}
	scale := pxPerDp
	if scale <= 0 {
		scale = 1
	}
	if sx := float32(avail.X) / float32(p.natural.X); sx < scale {
		scale = sx
	}
	if sy := float32(avail.Y) / float32(p.natural.Y); sy < scale {
		scale = sy
	}
	if scale <= 0 {
		return image.Point{}
	}
	return image.Pt(max(int(float32(p.natural.X)*scale+0.5), 1), max(int(float32(p.natural.Y)*scale+0.5), 1))
}

func (t *RequestTab) updateRespContextMenu(gtx layout.Context) {
	v := t.RespEditor
	if pos, origin, ok := v.TakeContextPress(); ok {
		t.RespCtxOpen = true
		t.respCtxPos = pos
		t.respCtxOrigin = origin
		t.respCtxSelS, t.respCtxSelE = v.SelectionRange()
		t.respCtxGen = v.TextGen()
		t.respCtxImage = imagePayloadFormat(v.Bytes()[t.respCtxSelS:t.respCtxSelE]) != ""
	}
	if t.RespCtxOpen && t.respCtxGen != v.TextGen() {
		t.RespCtxOpen = false
	}
	selection := func() []byte {
		if t.respCtxGen != v.TextGen() || t.respCtxSelE > v.Len() || t.respCtxSelS >= t.respCtxSelE {
			return nil
		}
		return v.Bytes()[t.respCtxSelS:t.respCtxSelE]
	}
	restore := func() {
		if selection() != nil {
			v.SetSelection(t.respCtxSelS, t.respCtxSelE)
		}
		gtx.Execute(key.FocusCmd{Tag: v})
	}
	for t.RespCtxCopyBtn.Clicked(gtx) {
		t.RespCtxOpen = false
		if sel := selection(); sel != nil {
			gtx.Execute(clipboard.WriteCmd{
				Type: "application/text",
				Data: io.NopCloser(strings.NewReader(string(sel))),
			})
		}
		restore()
	}
	for t.RespCtxSelAllBtn.Clicked(gtx) {
		t.RespCtxOpen = false
		v.SelectAll()
		gtx.Execute(key.FocusCmd{Tag: v})
	}
	for t.RespCtxPreviewBtn.Clicked(gtx) {
		t.RespCtxOpen = false
		if sel := selection(); sel != nil && t.respCtxImage {
			t.ImgPreview.Start(sel, t.respCtxGen, t.window)
		}
		restore()
	}
}

func (t *RequestTab) respContextItems() []widgets.MenuItem {
	return []widgets.MenuItem{
		{Label: "Copy", Click: &t.RespCtxCopyBtn, Icon: widgets.IconDup, Disabled: t.respCtxSelS >= t.respCtxSelE},
		{Label: "Select all", Click: &t.RespCtxSelAllBtn},
		{Separator: true},
		{Label: "Preview", Click: &t.RespCtxPreviewBtn, Icon: widgets.IconGallery, Disabled: !t.respCtxImage},
	}
}

func (t *RequestTab) layoutRespContextMenu(gtx layout.Context, th *material.Theme) {
	t.updateRespContextMenu(gtx)
	if !t.RespCtxOpen {
		return
	}
	gap := gtx.Dp(unit.Dp(4))
	anchor := t.respCtxPos.Add(image.Pt(gap, gap))
	place := widgets.MenuAnchor{Pt: anchor, Clamp: gtx.Constraints.Max}
	if win := widgets.GlobalWindowSize; t.respCtxOrigin.ok && win.X > 0 && win.Y > 0 {
		origin := t.respCtxOrigin.pt
		gtx.Constraints.Max = win
		defer op.Offset(image.Pt(-origin.X, -origin.Y)).Push(gtx.Ops).Pop()
		place = widgets.MenuAnchor{Pt: anchor.Add(origin), Clamp: win}
	}
	widgets.DeferMenuAt(gtx, th, &t.RespCtxOpen, place, widgets.MenuMinWidthDp, t.respContextItems())
}

func (t *RequestTab) updateImagePreview(gtx layout.Context) {
	p := &t.ImgPreview
	p.poll()
	if p.Open && p.gen != t.RespEditor.TextGen() {
		p.Close()
	}
	if !p.Open {
		return
	}
	closeNow, refocus := p.events(gtx, t.RespEditor)
	for p.CloseBtn.Clicked(gtx) {
		closeNow = true
	}
	if closeNow || p.CloseBtn.Pressed() {
		refocus = true
	}
	if refocus && !gtx.Focused(t.RespEditor) {
		gtx.Execute(key.FocusCmd{Tag: t.RespEditor})
	}
	if closeNow {
		p.Close()
	}
}

func (p *imagePreview) events(gtx layout.Context, focus event.Tag) (closeNow, refocus bool) {
	for {
		ev, ok := gtx.Event(
			pointer.Filter{Target: &p.backdrop, Kinds: pointer.Press},
			key.Filter{Focus: focus, Name: key.NameEscape},
		)
		if !ok {
			break
		}
		switch e := ev.(type) {
		case pointer.Event:
			if e.Kind == pointer.Press {
				closeNow = true
				refocus = true
			}
		case key.Event:
			if e.State == key.Press {
				closeNow = true
			}
		}
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &p.card, Kinds: pointer.Press})
		if !ok {
			break
		}
		if pe, ok := ev.(pointer.Event); ok && pe.Kind == pointer.Press {
			refocus = true
		}
	}
	return closeNow, refocus
}

func (t *RequestTab) layoutImagePreview(gtx layout.Context, th *material.Theme) layout.Dimensions {
	p := &t.ImgPreview
	if !p.Open {
		return layout.Dimensions{}
	}
	if !p.listening {
		p.listening = true
		p.events(gtx, t.RespEditor)
	}

	size := gtx.Constraints.Max
	paint.FillShape(gtx.Ops, theme.WithAlpha(widgets.KVSurface(), 236), clip.Rect{Max: size}.Op())
	area := clip.Rect{Max: size}.Push(gtx.Ops)
	event.Op(gtx.Ops, &p.backdrop)
	pointer.CursorDefault.Add(gtx.Ops)
	area.Pop()

	margin := gtx.Dp(unit.Dp(12))
	gap := gtx.Dp(unit.Dp(6))

	caption := p.info
	switch {
	case p.loading:
		caption = "Decoding image…"
	case p.errText != "":
		caption = p.errText
	}
	capGtx := gtx
	capGtx.Constraints.Min = image.Point{}
	capGtx.Constraints.Max.X = max(size.X-2*margin, 0)
	capMacro := op.Record(gtx.Ops)
	lbl := widgets.MonoLabel(th, unit.Sp(11), caption)
	lbl.Color = theme.FgMuted
	lbl.Alignment = text.Middle
	lbl.MaxLines = 2
	capDims := lbl.Layout(capGtx)
	capCall := capMacro.Stop()

	avail := image.Pt(size.X-2*margin, size.Y-2*margin-capDims.Size.Y-gap)
	shown := p.fit(avail, gtx.Metric.PxPerDp)
	blockH := capDims.Size.Y
	if shown.Y > 0 {
		blockH += shown.Y + gap
	}
	top := max((size.Y-blockH)/2, 0)

	if shown.X > 0 && shown.Y > 0 && p.drawn.X > 0 && p.drawn.Y > 0 {
		x0 := (size.X - shown.X) / 2
		border := max(gtx.Dp(unit.Dp(1)), 1)
		frame := image.Rect(x0-border, top-border, x0+shown.X+border, top+shown.Y+border)
		paint.FillShape(gtx.Ops, theme.Border, clip.Rect(frame).Op())
		tr := op.Offset(image.Pt(x0, top)).Push(gtx.Ops)
		cl := clip.Rect{Max: shown}.Push(gtx.Ops)
		event.Op(gtx.Ops, &p.card)
		pointer.CursorDefault.Add(gtx.Ops)
		cl.Pop()
		p.paint(gtx, shown)
		tr.Pop()
		top += shown.Y + gap
	}

	capTr := op.Offset(image.Pt((size.X-capDims.Size.X)/2, top)).Push(gtx.Ops)
	capCall.Add(gtx.Ops)
	capTr.Pop()

	btn := gtx.Dp(unit.Dp(26))
	btnTr := op.Offset(image.Pt(max(size.X-btn-gap, 0), gap)).Push(gtx.Ops)
	widgets.SquareBtnSized(gtx, &p.CloseBtn, widgets.IconClose, th, 26, 16)
	btnTr.Pop()

	return layout.Dimensions{Size: size}
}
