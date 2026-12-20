package workspace

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"hash/fnv"
	"image"
	"io"
	"strings"
	"sync"

	"rete/internal/ui/widgets"
	"rete/pkg/imgdecode"
	"rete/pkg/linkfetch"

	"github.com/nanorele/gio/app"
	"github.com/nanorele/gio/io/clipboard"
	"github.com/nanorele/gio/io/event"
	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget"
	"github.com/nanorele/gio/widget/material"
	"golang.org/x/image/math/fixed"
)

type ctxMenuText interface {
	TakeContextPress() (image.Point, menuOrigin, bool)
	SelectionRange() (int, int)
	SetSelection(start, end int)
	TextGen() uint64
	Bytes() []byte
	Len() int
	SelectAll()
}

func (v *textCore) TakeContextPress() (image.Point, menuOrigin, bool) {
	if !v.ctxPending {
		return image.Point{}, menuOrigin{}, false
	}
	v.ctxPending = false
	return v.ctxPos, v.ctxOrigin, true
}

func (v *textCore) SelectionRange() (int, int) {
	s, e := v.selStart, v.selEnd
	if s > e {
		s, e = e, s
	}
	return max(s, 0), min(e, len(v.text))
}

func (v *textCore) SetSelection(start, end int) {
	v.selStart = min(max(start, 0), len(v.text))
	v.selEnd = min(max(end, 0), len(v.text))
	v.dragActive = false
	v.dragPosValid = false
}

func (v *textCore) TextGen() uint64 { return v.textGen }

func (v *textCore) pumpContextPress(gtx layout.Context, focus event.Tag, pad int, charAdv fixed.Int26_6, lineH, innerW int, wrap bool) bool {
	pressed := false
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &v.ctxTag, Kinds: pointer.Press})
		if !ok {
			break
		}
		pe, ok := ev.(pointer.Event)
		if !ok || pe.Kind != pointer.Press || !pe.Buttons.Contain(pointer.ButtonSecondary) {
			continue
		}
		pos := image.Pt(int(pe.Position.X), int(pe.Position.Y))
		off := v.coordToByteOffset(gtx, pos.X-pad, pos.Y-pad, charAdv, lineH, innerW, wrap)
		if selS, selE := v.SelectionRange(); off < selS || off > selE || selS == selE {
			if bs, be, ok := v.previewBoundsAt(off); ok {
				v.SetSelection(bs, be)
			}
		}
		gtx.Execute(key.FocusCmd{Tag: focus})
		v.ctxPending = true
		v.ctxPos = pos
		v.ctxOrigin = menuOrigin{}
		if ws := widgets.GlobalWindowSize; ws.X > 0 && ws.Y > 0 {
			v.ctxOrigin = menuOrigin{
				pt: image.Pt(int(widgets.GlobalPointerPos.X)-pos.X, int(widgets.GlobalPointerPos.Y)-pos.Y),
				ok: true,
			}
		}
		pressed = true
	}
	return pressed
}

func (v *textCore) previewBoundsAt(off int) (int, int, bool) {
	if s, e, ok := v.valueBoundsAt(off, false); ok {
		return s, e, true
	}
	return v.linkBoundsAt(off)
}

func linkDelimiter(c byte) bool {
	switch c {
	case ' ', '\t', '\r', '\n', '"', '\'', '`', '<', '>', '|', '\\':
		return true
	}
	return false
}

func trimLinkTail(b []byte) []byte {
	for len(b) > 0 {
		c := b[len(b)-1]
		switch c {
		case '.', ',', ';', ':', '!', '?':
		case ')', ']', '}':
			if len(b) > linkTextMax {
				return b
			}
			open := map[byte]byte{')': '(', ']': '[', '}': '{'}[c]
			if bytes.Count(b, []byte{open}) >= bytes.Count(b, []byte{c}) {
				return b
			}
		default:
			return b
		}
		b = b[:len(b)-1]
	}
	return b
}

func (v *textCore) linkBoundsAt(off int) (int, int, bool) {
	if off < 0 || off > len(v.text) {
		return 0, 0, false
	}
	lineStart, lineEnd := v.sourceLineBoundsAt(off)
	s := min(off, lineEnd)
	for s > lineStart && !linkDelimiter(v.text[s-1]) {
		s--
	}
	e := off
	for e < lineEnd && !linkDelimiter(v.text[e]) {
		e++
	}
	if s >= e {
		return 0, 0, false
	}
	tok := v.text[s:e]
	lower := bytes.ToLower(tok)
	at := -1
	for _, scheme := range [][]byte{[]byte("https://"), []byte("http://")} {
		if i := bytes.Index(lower, scheme); i >= 0 && (at < 0 || i < at) {
			at = i
		}
	}
	if at < 0 || s+at > off {
		return 0, 0, false
	}
	link := trimLinkTail(tok[at:])
	start, end := s+at, s+at+len(link)
	if off > end || !linkfetch.IsURL(string(link)) {
		return 0, 0, false
	}
	return start, end, true
}

type previewKind uint8

const (
	previewNone previewKind = iota
	previewImage
	previewText
	previewJWT
	previewLink
)

type previewSource struct {
	kind previewKind
	link string
	key  uint64
}

const (
	previewTextSniff     = 4 << 10
	previewStrippedLimit = 96 << 10
)

func previewKey(kind previewKind, data []byte) uint64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte{byte(kind)})
	_, _ = h.Write(data)
	return h.Sum64()
}

func looksLikeText(b []byte) bool {
	if len(b) == 0 {
		return false
	}
	k, _ := linkfetch.Classify("text/plain", b)
	return k == linkfetch.KindText
}

func classifyPreview(sel []byte) previewSource {
	val := trimValueQuotes(sel)
	if len(val) == 0 {
		return previewSource{}
	}
	if link := linkText(val); linkfetch.IsURL(link) {
		link = strings.TrimSpace(link)
		return previewSource{kind: previewLink, link: link, key: previewKey(previewLink, []byte(link))}
	}
	if _, ok := decodeJWT(val); ok {
		return previewSource{kind: previewJWT, key: previewKey(previewJWT, val)}
	}
	if !isBase64Blob(val) {
		return previewSource{}
	}
	if imagePayloadFormat(val) != "" {
		return previewSource{kind: previewImage, key: previewKey(previewImage, val)}
	}
	head, ok := decodeBase64Payload(val, previewTextSniff)
	if !ok {
		return previewSource{}
	}
	if imgdecode.IsStripped(head) && len(val) <= previewStrippedLimit {
		if res := decodePreviewImage(val); res.err == "" {
			return previewSource{kind: previewImage, key: previewKey(previewImage, val)}
		}
		return previewSource{}
	}
	if looksLikeText(head) {
		return previewSource{kind: previewText, key: previewKey(previewText, val)}
	}
	return previewSource{}
}

const linkTextMax = 16 << 10

func linkText(b []byte) string {
	if len(b) > linkTextMax {
		return ""
	}
	s := string(b)
	if !strings.Contains(s, `\`) {
		return s
	}
	var decoded string
	if json.Unmarshal([]byte(`"`+s+`"`), &decoded) == nil {
		return decoded
	}
	return strings.ReplaceAll(s, `\/`, "/")
}

func isPreviewableValue(b []byte) bool {
	if isBase64Blob(b) || linkfetch.IsURL(linkText(b)) {
		return true
	}
	_, ok := decodeJWT(b)
	return ok
}

func decodeJWTSegment(seg []byte) ([]byte, bool) {
	if len(seg) == 0 {
		return nil, false
	}
	for _, c := range seg {
		if !isBase64Char(c) || c == '+' || c == '/' {
			return nil, false
		}
	}
	out, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(string(seg), "="))
	if err != nil {
		return nil, false
	}
	return out, true
}

func decodeJWT(b []byte) (string, bool) {
	b = bytes.TrimSpace(b)
	if len(b) < 16 || len(b) > 64<<10 || bytes.Count(b, []byte{'.'}) != 2 {
		return "", false
	}
	parts := bytes.SplitN(b, []byte{'.'}, 3)
	header, ok := decodeJWTSegment(parts[0])
	if !ok || !looksLikeJSON(header) || !bytes.Contains(header, []byte(`"alg"`)) {
		return "", false
	}
	payload, ok := decodeJWTSegment(parts[1])
	if !ok || !looksLikeJSON(payload) {
		return "", false
	}
	for _, c := range parts[2] {
		if !isBase64Char(c) && c != '=' {
			return "", false
		}
	}
	var out bytes.Buffer
	out.WriteString(`{"header":`)
	out.Write(bytes.TrimSpace(header))
	out.WriteString(`,"payload":`)
	out.Write(bytes.TrimSpace(payload))
	out.WriteString(`,"signature":"`)
	out.Write(parts[2])
	out.WriteString(`"}`)
	return formatJSON(out.Bytes(), &JSONFormatterState{}), true
}

const previewFailureCap = 256

var previewFailures struct {
	sync.Mutex
	reason map[uint64]string
	order  []uint64
}

func markPreviewFailed(key uint64, reason string) {
	if key == 0 {
		return
	}
	previewFailures.Lock()
	defer previewFailures.Unlock()
	if previewFailures.reason == nil {
		previewFailures.reason = make(map[uint64]string)
	}
	if _, ok := previewFailures.reason[key]; !ok {
		previewFailures.order = append(previewFailures.order, key)
		if len(previewFailures.order) > previewFailureCap {
			delete(previewFailures.reason, previewFailures.order[0])
			previewFailures.order = previewFailures.order[1:]
		}
	}
	previewFailures.reason[key] = reason
}

func clearPreviewFailure(key uint64) {
	previewFailures.Lock()
	defer previewFailures.Unlock()
	if _, ok := previewFailures.reason[key]; !ok {
		return
	}
	delete(previewFailures.reason, key)
	for i, k := range previewFailures.order {
		if k == key {
			previewFailures.order = append(previewFailures.order[:i], previewFailures.order[i+1:]...)
			break
		}
	}
}

func previewFailedReason(key uint64) (string, bool) {
	previewFailures.Lock()
	defer previewFailures.Unlock()
	r, ok := previewFailures.reason[key]
	return r, ok
}

type textCtxMenu struct {
	Open       bool
	CopyBtn    widget.Clickable
	SelAllBtn  widget.Clickable
	PreviewBtn widget.Clickable
	Preview    imagePreview

	pos    image.Point
	origin menuOrigin
	selS   int
	selE   int
	gen    uint64
	src    previewSource
	failed bool
}

func (m *textCtxMenu) selection(v ctxMenuText) []byte {
	if m.gen != v.TextGen() || m.selE > v.Len() || m.selS >= m.selE {
		return nil
	}
	return v.Bytes()[m.selS:m.selE]
}

func (m *textCtxMenu) update(gtx layout.Context, v ctxMenuText, win *app.Window) {
	if pos, origin, ok := v.TakeContextPress(); ok {
		m.Open = true
		m.pos = pos
		m.origin = origin
		m.selS, m.selE = v.SelectionRange()
		m.gen = v.TextGen()
		m.src = classifyPreview(v.Bytes()[m.selS:m.selE])
		_, m.failed = previewFailedReason(m.src.key)
	}
	if m.Open && m.gen != v.TextGen() {
		m.Open = false
	}
	restore := func() {
		if m.selection(v) != nil {
			v.SetSelection(m.selS, m.selE)
		}
		gtx.Execute(key.FocusCmd{Tag: v})
	}
	for m.CopyBtn.Clicked(gtx) {
		m.Open = false
		if sel := m.selection(v); sel != nil {
			gtx.Execute(clipboard.WriteCmd{
				Type: "application/text",
				Data: io.NopCloser(strings.NewReader(string(sel))),
			})
		}
		restore()
	}
	for m.SelAllBtn.Clicked(gtx) {
		m.Open = false
		v.SelectAll()
		gtx.Execute(key.FocusCmd{Tag: v})
	}
	for m.PreviewBtn.Clicked(gtx) {
		m.Open = false
		if sel := m.selection(v); sel != nil && m.src.kind != previewNone {
			m.Preview.StartSource(sel, m.src, m.gen, win)
		}
		restore()
	}
}

func (m *textCtxMenu) items() []widgets.MenuItem {
	icon := widgets.IconGallery
	if m.failed && m.src.kind != previewNone {
		icon = widgets.IconPreviewBad
	}
	return []widgets.MenuItem{
		{Label: "Copy", Click: &m.CopyBtn, Icon: widgets.IconDup, Disabled: m.selS >= m.selE},
		{Label: "Select all", Click: &m.SelAllBtn},
		{Separator: true},
		{Label: "Preview", Click: &m.PreviewBtn, Icon: icon, Disabled: m.src.kind == previewNone},
	}
}

func (m *textCtxMenu) layout(gtx layout.Context, th *material.Theme, v ctxMenuText, win *app.Window) {
	m.update(gtx, v, win)
	if !m.Open {
		return
	}
	gap := gtx.Dp(unit.Dp(4))
	anchor := m.pos.Add(image.Pt(gap, gap))
	place := widgets.MenuAnchor{Pt: anchor, Clamp: gtx.Constraints.Max}
	if ws := widgets.GlobalWindowSize; m.origin.ok && ws.X > 0 && ws.Y > 0 {
		origin := m.origin.pt
		gtx.Constraints.Max = ws
		defer op.Offset(image.Pt(-origin.X, -origin.Y)).Push(gtx.Ops).Pop()
		place = widgets.MenuAnchor{Pt: anchor.Add(origin), Clamp: ws}
	}
	widgets.DeferMenuAt(gtx, th, &m.Open, place, widgets.MenuMinWidthDp, m.items())
}

func (m *textCtxMenu) updatePreview(gtx layout.Context, v ctxMenuText) {
	p := &m.Preview
	p.poll()
	if p.Open && p.gen != v.TextGen() {
		p.Close()
	}
	if !p.Open {
		return
	}
	closeNow, refocus := p.events(gtx, v)
	for p.CloseBtn.Clicked(gtx) {
		closeNow = true
	}
	if closeNow || p.CloseBtn.Pressed() {
		refocus = true
	}
	if refocus && !gtx.Focused(v) {
		gtx.Execute(key.FocusCmd{Tag: v})
	}
	if closeNow {
		p.Close()
	}
}

func (m *textCtxMenu) layoutPreview(gtx layout.Context, th *material.Theme, v ctxMenuText) layout.Dimensions {
	return m.Preview.layout(gtx, th, v)
}
