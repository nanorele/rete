package workspace

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"rete/internal/ui/settings"
	"rete/internal/ui/theme"
	"rete/internal/ui/widgets"
	"rete/pkg/charset"
	"rete/pkg/imgdecode"
	"rete/pkg/linkfetch"
	"rete/pkg/syntax"
	"rete/pkg/textutil"

	"github.com/nanorele/gio/app"
	"github.com/nanorele/gio/f32"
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
	xdraw "golang.org/x/image/draw"
)

const (
	imgPreviewMaxPixels = 32 << 20
	imgPreviewMaxSide   = 4096
	imgPreviewSmallSide = 128
	imgPreviewMaxUpDp   = 4
)

type imgPreviewResult struct {
	seq     uint64
	img     image.Image
	natural image.Point
	format  string
	bytes   int
	err     string
	text    string
	lang    syntax.Lang
	smooth  bool
	source  string
}

type imagePreview struct {
	Open     bool
	CloseBtn widget.Clickable

	seq       uint64
	gen       uint64
	loading   bool
	loadText  string
	results   chan imgPreviewResult
	imgOp     paint.ImageOp
	drawn     image.Point
	natural   image.Point
	smooth    bool
	info      string
	errText   string
	textView  *ResponseViewer
	textLang  syntax.Lang
	backdrop  bool
	card      bool
	listening bool
	decoder   *previewDecoder
	cancel    context.CancelFunc
}

type previewDecoder struct {
	gate sync.Mutex
	live atomic.Uint64
}

func linkPreviewLimit() int64 {
	mb := settings.LinkPreviewMaxMB
	if mb < 1 {
		mb = 100
	}
	return int64(mb) << 20
}

func decodePreviewImage(sel []byte) imgPreviewResult {
	res, _ := decodePreviewImageWhile(sel, nil)
	return res
}

func decodePreviewImageWhile(sel []byte, stale func() bool) (imgPreviewResult, bool) {
	if stale != nil && stale() {
		return imgPreviewResult{}, false
	}
	data, ok := decodeBase64Payload(sel, 0)
	if !ok {
		return imgPreviewResult{err: "The selection is not valid base64"}, true
	}
	return decodeImageBytes(imgdecode.Normalize(data), stale)
}

func decodeImageBytes(data []byte, stale func() bool) (imgPreviewResult, bool) {
	dropped := func() bool { return stale != nil && stale() }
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
	format = strings.ToUpper(format)
	return imgPreviewResult{img: img, natural: natural, format: format, bytes: len(data), smooth: format == "JPEG" || format == "WEBP"}, true
}

func textPreviewResult(data []byte, contentType string) imgPreviewResult {
	dec := charset.NewChunkDecoder(data, contentType)
	decoded, _ := dec.Decode(data, true, true)
	lang := syntax.Detect(contentType, decoded)
	var body string
	if lang == syntax.LangJSON || looksLikeJSON(decoded) {
		lang = syntax.LangJSON
		body = formatJSON(decoded, &JSONFormatterState{})
	} else {
		body = textutil.SanitizeBytes(decoded)
	}
	if strings.TrimSpace(body) == "" {
		return imgPreviewResult{err: "Nothing to preview: the content is empty"}
	}
	label := "TEXT"
	switch lang {
	case syntax.LangJSON:
		label = "JSON"
	case syntax.LangXML:
		label = "XML"
	case syntax.LangHTML:
		label = "HTML"
	case syntax.LangYAML:
		label = "YAML"
	}
	return imgPreviewResult{text: body, lang: lang, format: label, bytes: len(data)}
}

func decodePreviewText(sel []byte) imgPreviewResult {
	_, payload, _ := splitDataURI(trimValueQuotes(sel))
	mime, _, _ := splitDataURI(trimValueQuotes(sel))
	data, ok := decodeBase64Payload(payload, 0)
	if !ok {
		return imgPreviewResult{err: "The selection is not valid base64"}
	}
	if !looksLikeText(data) {
		return imgPreviewResult{err: "The decoded data is binary, not text"}
	}
	return textPreviewResult(data, mime)
}

func previewErrorText(err error) string {
	var np *linkfetch.NotPreviewableError
	var se *linkfetch.StatusError
	switch {
	case errors.As(err, &np):
		return "Download cancelled: " + np.Error()
	case errors.As(err, &se):
		return "Download failed: " + se.Error()
	case errors.Is(err, linkfetch.ErrTooLarge):
		return "Download cancelled: the file is larger than " + formatSize(linkPreviewLimit())
	case errors.Is(err, linkfetch.ErrTooManyRedirects), errors.Is(err, linkfetch.ErrRedirectLoop), errors.Is(err, linkfetch.ErrBadScheme):
		return "Download stopped: " + err.Error()
	}
	return "Download failed: " + err.Error()
}

func fetchLinkPreview(ctx context.Context, link string, limit int64, stale func() bool) (imgPreviewResult, bool) {
	res, err := linkfetch.Fetch(ctx, settings.Request().Client, link, limit, linkfetch.DefaultMaxRedirects)
	if stale != nil && stale() {
		return imgPreviewResult{}, false
	}
	host := link
	if u, perr := url.Parse(link); perr == nil && u.Host != "" {
		host = u.Host
	}
	if err != nil {
		return imgPreviewResult{err: previewErrorText(err), source: host}, true
	}
	var out imgPreviewResult
	ok := true
	if res.Kind == linkfetch.KindImage {
		out, ok = decodeImageBytes(res.Data, stale)
	} else {
		out = textPreviewResult(res.Data, res.RawContentType)
	}
	out.source = host
	return out, ok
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
	p.StartSource(sel, classifyPreview(sel), gen, win)
}

func (p *imagePreview) StartSource(sel []byte, src previewSource, gen uint64, win *app.Window) {
	data := bytes.Clone(sel)
	switch src.kind {
	case previewLink:
		link, limit := src.link, linkPreviewLimit()
		p.begin(gen, win, src.key, "Downloading…", func(ctx context.Context, stale func() bool) (imgPreviewResult, bool) {
			return fetchLinkPreview(ctx, link, limit, stale)
		})
	case previewJWT:
		p.begin(gen, win, src.key, "Decoding token…", func(context.Context, func() bool) (imgPreviewResult, bool) {
			body, ok := decodeJWT(trimValueQuotes(data))
			if !ok {
				return imgPreviewResult{err: "Not a valid JSON Web Token"}, true
			}
			return imgPreviewResult{text: body, lang: syntax.LangJSON, format: "JWT", bytes: len(data)}, true
		})
	case previewText:
		p.begin(gen, win, src.key, "Decoding text…", func(context.Context, func() bool) (imgPreviewResult, bool) {
			return decodePreviewText(data), true
		})
	default:
		p.begin(gen, win, src.key, "Decoding image…", func(_ context.Context, stale func() bool) (imgPreviewResult, bool) {
			return decodePreviewImageWhile(data, stale)
		})
	}
}

func (p *imagePreview) begin(gen uint64, win *app.Window, key uint64, loadText string, job func(context.Context, func() bool) (imgPreviewResult, bool)) {
	p.reset()
	p.Open = true
	p.loading = true
	p.loadText = loadText
	p.gen = gen
	if p.results == nil {
		p.results = make(chan imgPreviewResult, 4)
	}
	seq := p.seq
	results := p.results
	dec := p.decoder
	ctx, cancel := context.WithCancel(context.Background())
	p.cancel = cancel
	go func() {
		defer cancel()
		stale := func() bool { return dec.live.Load() != seq }
		dec.gate.Lock()
		res, ok := job(ctx, stale)
		dec.gate.Unlock()
		if !ok || stale() {
			return
		}
		if res.err != "" {
			markPreviewFailed(key, res.err)
		} else {
			clearPreviewFailure(key)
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
	if p.cancel != nil {
		p.cancel()
		p.cancel = nil
	}
	p.seq++
	p.decoder.live.Store(p.seq)
	p.listening = false
	p.loading = false
	p.imgOp = paint.ImageOp{}
	p.drawn = image.Point{}
	p.natural = image.Point{}
	p.smooth = false
	p.info = ""
	p.errText = ""
	p.textView = nil
	p.textLang = syntax.LangPlain
}

func (p *imagePreview) paint(gtx layout.Context, shown image.Point) {
	defer clip.Rect{Max: shown}.Push(gtx.Ops).Pop()
	sx := float32(shown.X) / float32(p.drawn.X)
	sy := float32(shown.Y) / float32(p.drawn.Y)
	defer op.Affine(f32.AffineId().Scale(f32.Point{}, f32.Pt(sx, sy))).Push(gtx.Ops).Pop()
	imgOp := p.imgOp
	if sx > 1 && !p.smooth {
		imgOp.Filter = paint.FilterNearest
	}
	imgOp.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
}

func (p *imagePreview) Close() {
	p.reset()
	p.Open = false
}

func joinInfo(parts ...string) string {
	out := parts[:0]
	for _, s := range parts {
		if s != "" {
			out = append(out, s)
		}
	}
	return strings.Join(out, " | ")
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
				p.errText = joinInfo(res.err, res.source)
				continue
			}
			if res.img == nil {
				p.textView = NewResponseViewer()
				p.textView.SetText(res.text)
				p.textLang = res.lang
				p.info = joinInfo(res.format, formatSize(int64(res.bytes)), res.source)
				continue
			}
			p.imgOp = paint.NewImageOp(res.img)
			p.drawn = res.img.Bounds().Size()
			p.natural = res.natural
			p.smooth = res.smooth
			p.info = joinInfo(res.format, strconv.Itoa(res.natural.X)+" × "+strconv.Itoa(res.natural.Y), formatSize(int64(res.bytes)), res.source)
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
	if side := max(p.natural.X, p.natural.Y); side < imgPreviewSmallSide {
		scale *= min(float32(imgPreviewSmallSide)/float32(side), imgPreviewMaxUpDp)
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

func (p *imagePreview) events(gtx layout.Context, focus event.Tag) (closeNow, refocus bool) {
	filters := []event.Filter{
		pointer.Filter{Target: &p.backdrop, Kinds: pointer.Press},
		key.Filter{Focus: focus, Name: key.NameEscape},
	}
	if p.textView != nil {
		filters = append(filters, key.Filter{Focus: p.textView, Name: key.NameEscape})
	}
	for {
		ev, ok := gtx.Event(filters...)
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
				refocus = true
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

func (p *imagePreview) layout(gtx layout.Context, th *material.Theme, focus event.Tag) layout.Dimensions {
	if !p.Open {
		return layout.Dimensions{}
	}
	if !p.listening {
		p.listening = true
		p.events(gtx, focus)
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
		caption = p.loadText
		if caption == "" {
			caption = "Decoding image…"
		}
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

	btn := gtx.Dp(unit.Dp(26))
	top := 0
	if p.textView != nil {
		top = p.layoutText(gtx, th, size, margin+btn, margin, capDims.Size.Y+gap) + gap
	} else {
		avail := image.Pt(size.X-2*margin, size.Y-2*margin-capDims.Size.Y-gap)
		shown := p.fit(avail, gtx.Metric.PxPerDp)
		blockH := capDims.Size.Y
		if shown.Y > 0 {
			blockH += shown.Y + gap
		}
		top = max((size.Y-blockH)/2, 0)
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
	}

	capTr := op.Offset(image.Pt((size.X-capDims.Size.X)/2, top)).Push(gtx.Ops)
	capCall.Add(gtx.Ops)
	capTr.Pop()

	btnTr := op.Offset(image.Pt(max(size.X-btn-gap, 0), gap)).Push(gtx.Ops)
	widgets.SquareBtnSized(gtx, &p.CloseBtn, widgets.IconClose, th, 26, 16)
	btnTr.Pop()

	return layout.Dimensions{Size: size}
}

func (p *imagePreview) layoutText(gtx layout.Context, th *material.Theme, size image.Point, top, margin, below int) int {
	rect := image.Rect(margin, top, size.X-margin, size.Y-margin-below)
	if rect.Dx() <= 0 || rect.Dy() <= 0 {
		return max(rect.Min.Y, 0)
	}
	border := max(gtx.Dp(unit.Dp(1)), 1)
	paint.FillShape(gtx.Ops, theme.Border, clip.Rect(rect.Inset(-border)).Op())
	paint.FillShape(gtx.Ops, widgets.KVSurface(), clip.Rect(rect).Op())
	tr := op.Offset(rect.Min).Push(gtx.Ops)
	vg := gtx
	vg.Constraints = layout.Exact(rect.Size())
	ResponseViewerStyle{
		Viewer:         p.textView,
		Shaper:         th.Shaper,
		Font:           widgets.MonoFont,
		TextSize:       settings.BodyTextSize,
		Color:          theme.Fg,
		Background:     widgets.KVSurface(),
		SelectionColor: theme.Selection,
		Wrap:           true,
		Padding:        settings.RespBodyPad,
		Lang:           p.textLang,
		Syntax:         theme.Syntax,
		BracketCycle:   settings.BracketColorization,
	}.Layout(vg)
	tr.Pop()
	return rect.Max.Y
}
