package workspace

import (
	"encoding/base64"
	"image"
	"strings"

	"rete/internal/model"
	"rete/internal/ui/theme"
	"rete/internal/ui/widgets"

	"github.com/nanorele/gio/font"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/op/clip"
	"github.com/nanorele/gio/op/paint"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget"
	"github.com/nanorele/gio/widget/material"
)

const (
	reqSubHeaders = iota
	reqSubParams
	reqSubAuth
	reqSubCookies
)

const (
	authNone = iota
	authBearer
	authBasic
)

var authTypeNames = [3]string{"No Auth", "Bearer Token", "Basic Auth"}

func authTypeToModel(i int) string {
	switch i {
	case authBearer:
		return "bearer"
	case authBasic:
		return "basic"
	default:
		return ""
	}
}

func authTypeFromModel(s string) int {
	switch s {
	case "bearer":
		return authBearer
	case "basic":
		return authBasic
	default:
		return authNone
	}
}

func (t *RequestTab) AuthModel() model.ParsedAuth {
	typ := authTypeToModel(t.AuthType)
	if t.AuthType == authNone && t.AuthExplicitNone {
		typ = model.AuthNone
	}
	return model.ParsedAuth{
		Type:     typ,
		Token:    t.AuthToken.Text(),
		Username: t.AuthUser.Text(),
		Password: t.AuthPass.Text(),
	}
}

func (t *RequestTab) ApplyAuth(a model.ParsedAuth) {
	t.AuthType = authTypeFromModel(a.Type)
	t.AuthExplicitNone = a.Type == model.AuthNone
	t.AuthToken.SetText(a.Token)
	t.AuthUser.SetText(a.Username)
	t.AuthPass.SetText(a.Password)
}

func (t *RequestTab) CookieModels() []model.ParsedKV {
	var out []model.ParsedKV
	for _, c := range t.Cookies {
		if c.Key.Text() == "" {
			continue
		}
		out = append(out, model.ParsedKV{Key: c.Key.Text(), Value: c.Value.Text()})
	}
	return out
}

func (t *RequestTab) ApplyCookies(cs []model.ParsedKV) {
	t.Cookies = t.Cookies[:0]
	for _, c := range cs {
		t.addCookie(c.Key, c.Value)
	}
}

func (t *RequestTab) addParam(k, v string) {
	it := &HeaderItem{}
	it.Key.SetText(k)
	it.Value.SetText(v)
	t.Params = append(t.Params, it)
}

func (t *RequestTab) addCookie(k, v string) {
	it := &HeaderItem{}
	it.Key.SetText(k)
	it.Value.SetText(v)
	t.Cookies = append(t.Cookies, it)
}

func (t *RequestTab) reqSub() int {
	if t.Method == MethodGraphQL && t.ReqSubTab == reqSubParams {
		return reqSubHeaders
	}
	return t.ReqSubTab
}

func (t *RequestTab) activeKVItems() []*HeaderItem {
	switch t.reqSub() {
	case reqSubParams:
		return t.Params
	case reqSubCookies:
		return t.Cookies
	default:
		return t.Headers
	}
}

func (t *RequestTab) activeKVList() *widget.List {
	switch t.reqSub() {
	case reqSubParams:
		return &t.ParamsList
	case reqSubCookies:
		return &t.CookiesList
	default:
		return &t.HeadersList
	}
}

var paramEscaper = strings.NewReplacer("#", "%23", "&", "%26")

var paramKeyEscaper = strings.NewReplacer("#", "%23", "&", "%26", "=", "%3D")

var paramUnescaper = strings.NewReplacer("%23", "#", "%26", "&")

var paramKeyUnescaper = strings.NewReplacer("%23", "#", "%26", "&", "%3D", "=")

func splitURLQuery(u string) (base, query, frag string) {
	if i := strings.IndexByte(u, '#'); i >= 0 {
		frag = u[i:]
		u = u[:i]
	}
	if i := strings.IndexByte(u, '?'); i >= 0 {
		return u[:i], u[i+1:], frag
	}
	return u, "", frag
}

func (t *RequestTab) syncParamsFromURL() {
	u := t.URLInput.Text()
	_, query, _ := splitURLQuery(u)
	t.Params = t.Params[:0]
	if query != "" {
		for _, pair := range strings.Split(query, "&") {
			if pair == "" {
				continue
			}
			k, v := pair, ""
			if eq := strings.IndexByte(pair, '='); eq >= 0 {
				k, v = pair[:eq], pair[eq+1:]
			}
			t.addParam(paramKeyUnescaper.Replace(k), paramUnescaper.Replace(v))
		}
	}
	t.paramsSynced = u
}

func (t *RequestTab) syncURLFromParams() {
	base, _, frag := splitURLQuery(t.URLInput.Text())
	var parts []string
	for _, p := range t.Params {
		k := p.Key.Text()
		v := p.Value.Text()
		if k == "" && v == "" {
			continue
		}
		parts = append(parts, paramKeyEscaper.Replace(k)+"="+paramEscaper.Replace(v))
	}
	newURL := base
	if len(parts) > 0 {
		newURL += "?" + strings.Join(parts, "&")
	}
	newURL += frag
	if newURL != t.URLInput.Text() {
		t.URLInput.SetText(newURL)
	}
	t.paramsSynced = newURL
}

type authSnapshot struct {
	kind  int
	token string
	user  string
	pass  string
}

func (t *RequestTab) authSnapshot() authSnapshot {
	switch t.AuthType {
	case authBearer:
		return authSnapshot{kind: authBearer, token: t.AuthToken.Text()}
	case authBasic:
		return authSnapshot{kind: authBasic, user: t.AuthUser.Text(), pass: t.AuthPass.Text()}
	}
	return authSnapshot{}
}

func (a authSnapshot) headerValue(env map[string]string) string {
	switch a.kind {
	case authBearer:
		tok := strings.TrimSpace(processTemplate(a.token, env))
		if tok == "" {
			return ""
		}
		return "Bearer " + tok
	case authBasic:
		u := processTemplate(a.user, env)
		p := processTemplate(a.pass, env)
		if u == "" && p == "" {
			return ""
		}
		return "Basic " + base64.StdEncoding.EncodeToString([]byte(u+":"+p))
	}
	return ""
}

func (t *RequestTab) authHeaderValue(env map[string]string) string {
	return t.authSnapshot().headerValue(env)
}

func (t *RequestTab) cookieSnapshot() [][2]string {
	out := make([][2]string, 0, len(t.Cookies))
	for _, c := range t.Cookies {
		out = append(out, [2]string{c.Key.Text(), c.Value.Text()})
	}
	return out
}

func cookieHeaderFrom(pairs [][2]string, env map[string]string) string {
	var parts []string
	for _, c := range pairs {
		k := strings.TrimSpace(processTemplate(c[0], env))
		if k == "" {
			continue
		}
		v := strings.TrimSpace(processTemplate(c[1], env))
		parts = append(parts, k+"="+v)
	}
	return strings.Join(parts, "; ")
}

func (t *RequestTab) cookieHeaderValue(env map[string]string) string {
	return cookieHeaderFrom(t.cookieSnapshot(), env)
}

func pumpKVEvents(gtx layout.Context, items []*HeaderItem, onChange func()) {
	for _, it := range items {
		widgets.HandleEditorShortcuts(gtx, &it.Key)
		widgets.HandleEditorShortcuts(gtx, &it.Value)
		for {
			ev, ok := it.Key.Update(gtx)
			if !ok {
				break
			}
			if _, ok := ev.(widget.ChangeEvent); ok && onChange != nil {
				onChange()
			}
		}
		for {
			ev, ok := it.Value.Update(gtx)
			if !ok {
				break
			}
			if _, ok := ev.(widget.ChangeEvent); ok && onChange != nil {
				onChange()
			}
		}
	}
}

func (t *RequestTab) updateReqSubTabs(gtx layout.Context) {
	selectTab := func(sub int) {
		if t.HeadersExpanded && sub == t.reqSub() {
			t.HeadersExpanded = false
			t.reqHugPending = true
			t.layoutSaveNeeded = true
			return
		}
		prev := 0
		if t.HeadersExpanded {
			prev = t.HeadersAbsHeight
		}
		t.ReqSubTab = sub
		t.HeadersExpanded = true
		t.fitPrevHeadersDp = prev
		t.fitHeadersExact = true
	}
	for t.HeadersTabBtn.Clicked(gtx) {
		selectTab(reqSubHeaders)
	}
	for t.ParamsTabBtn.Clicked(gtx) {
		selectTab(reqSubParams)
	}
	for t.AuthTabBtn.Clicked(gtx) {
		selectTab(reqSubAuth)
	}
	for t.CookiesTabBtn.Clicked(gtx) {
		selectTab(reqSubCookies)
	}

	for i := 0; i < len(t.Params); i++ {
		if t.Params[i].DelBtn.Clicked(gtx) {
			t.Params = append(t.Params[:i], t.Params[i+1:]...)
			i--
			t.syncURLFromParams()
			t.dirtyCheckNeeded = true
		}
	}
	for i := 0; i < len(t.Cookies); i++ {
		if t.Cookies[i].DelBtn.Clicked(gtx) {
			t.Cookies = append(t.Cookies[:i], t.Cookies[i+1:]...)
			i--
			t.dirtyCheckNeeded = true
		}
	}

	pumpKVEvents(gtx, t.Params, func() {
		t.syncURLFromParams()
		t.dirtyCheckNeeded = true
	})
	pumpKVEvents(gtx, t.Cookies, func() { t.dirtyCheckNeeded = true })

	if u := t.URLInput.Text(); u != t.paramsSynced {
		had := len(t.Params)
		t.syncParamsFromURL()
		pumpKVEvents(gtx, t.Params, nil)
		if len(t.Params) > had && t.reqSub() == reqSubParams && t.HeadersExpanded {
			t.FitHeaders = true
		}
	}

	for t.AuthTypeBtn.Clicked(gtx) {
		t.AuthTypeOpen = !t.AuthTypeOpen
		t.authTypeMenu.capture(gtx, &t.AuthTypeBtn)
	}
	for i := range t.AuthTypeChoices {
		for t.AuthTypeChoices[i].Clicked(gtx) {
			t.AuthExplicitNone = i == authNone && (t.AuthExplicitNone || t.AuthType != authNone)
			t.AuthType = i
			t.AuthTypeOpen = false
			prev := 0
			if t.HeadersExpanded {
				prev = t.HeadersAbsHeight
			}
			t.fitPrevHeadersDp = prev
			t.fitHeadersExact = true
			t.dirtyCheckNeeded = true
		}
	}
	for _, ed := range []*widget.Editor{&t.AuthToken, &t.AuthUser, &t.AuthPass} {
		widgets.HandleEditorShortcuts(gtx, ed)
		for {
			ev, ok := ed.Update(gtx)
			if !ok {
				break
			}
			if _, ok := ev.(widget.ChangeEvent); ok {
				t.dirtyCheckNeeded = true
			}
		}
	}
}

func (t *RequestTab) reqTab(gtx layout.Context, th *material.Theme, clk *widget.Clickable, label string, active bool) layout.Dimensions {
	return t.reqTabLimited(gtx, th, clk, label, active, -1)
}

type reqTabDef struct {
	clk  *widget.Clickable
	text string
	sub  int
}

func (t *RequestTab) reqTabDefs() []reqTabDef {
	defs := []reqTabDef{
		{&t.HeadersTabBtn, "Headers", reqSubHeaders},
		{&t.ParamsTabBtn, "Params", reqSubParams},
		{&t.AuthTabBtn, "Auth", reqSubAuth},
		{&t.CookiesTabBtn, "Cookies", reqSubCookies},
	}
	if t.Method == MethodGraphQL {
		defs = append(defs[:1], defs[2:]...)
	}
	return defs
}

func (t *RequestTab) layoutReqTabs(gtx layout.Context, th *material.Theme) layout.Dimensions {
	tabs := t.reqTabDefs()
	active := t.reqSub()
	lead := gtx.Dp(unit.Dp(4))
	sepW := widgets.MeasureTextWidthCached(gtx, th, unit.Sp(12), widgets.MonoFont, "|")
	var limit [4]int
	sum := 0
	for i, tb := range tabs {
		f := widgets.MonoFont
		if active == tb.sub {
			f.Weight = font.Bold
		}
		limit[i] = widgets.MeasureTextWidthCached(gtx, th, unit.Sp(12), f, tb.text)
		sum += limit[i]
	}
	room := gtx.Constraints.Max.X - lead - (len(tabs)-1)*sepW - len(tabs)*gtx.Dp(unit.Dp(10))
	shrink := room < sum && sum > 0
	if shrink {
		room = max(room, 0)
		for i := range tabs {
			limit[i] = limit[i] * room / sum
		}
	}
	children := make([]layout.FlexChild, 0, 2*len(tabs))
	children = append(children, layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout))
	for i, tb := range tabs {
		maxW := -1
		if shrink {
			maxW = limit[i]
		}
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return t.reqTabCell(gtx, th, tb.clk, tb.text, active == tb.sub, maxW, i > 0)
		}))
	}
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
}

func (t *RequestTab) layoutReqSubTabsRow(gtx layout.Context, th *material.Theme) layout.Dimensions {
	auth := t.reqSub() == reqSubAuth
	btnsW := gtx.Dp(unit.Dp(28))
	if !auth {
		btnsW *= 2
	}
	tabsMax := max(gtx.Constraints.Max.X-btnsW, 0)
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Max.X = tabsMax
			return t.layoutReqTabs(gtx, th)
		}),
		layout.Flexed(1, layout.Spacer{Width: unit.Dp(1)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if auth {
				return layout.Dimensions{}
			}
			return widgets.SquareBtn(gtx, &t.AddHeaderBtn, widgets.IconAdd, th)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return collapseChevron(gtx, th, &t.ViewGeneratedBtn, !t.HeadersExpanded)
		}),
	)
}

func (t *RequestTab) layoutKVPanel(gtx layout.Context, th *material.Theme, env map[string]string, items []*HeaderItem, emptyText string) layout.Dimensions {
	bdr := gtx.Dp(unit.Dp(1))
	sz := gtx.Constraints.Max
	defer clip.Rect{Max: sz}.Push(gtx.Ops).Pop()
	paint.FillShape(gtx.Ops, theme.Border, clip.Rect{Max: sz}.Op())
	inner := image.Rect(bdr, 0, sz.X-bdr, sz.Y-bdr)
	paint.FillShape(gtx.Ops, widgets.KVSurface(), clip.Rect(inner).Op())
	gtx.Constraints.Min = image.Pt(inner.Dx(), inner.Dy())
	gtx.Constraints.Max = gtx.Constraints.Min
	op.Offset(image.Pt(bdr, 0)).Add(gtx.Ops)
	if t.reqSub() == reqSubAuth {
		return t.layoutAuthPanel(gtx, th, env)
	}
	kvList := t.activeKVList()
	if len(items) == 0 {
		if emptyText == "" {
			return layout.Dimensions{Size: gtx.Constraints.Min}
		}
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			lbl := widgets.MonoLabel(th, unit.Sp(11), emptyText)
			lbl.Color = theme.FgMuted
			return lbl.Layout(gtx)
		})
	}
	minKey := widgets.KVKeysMinWidth(gtx, th, &t.KeyWidths, len(items), func(i int) *widget.Editor { return &items[i].Key })
	anyDrag := t.kvDragPrepass(gtx, items, minKey)
	return layout.UniformInset(unit.Dp(2)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return widgets.VScrollList(gtx, th, kvList, len(items), func(gtx layout.Context, i int) layout.Dimensions {
			h := items[i]
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Top: unit.Dp(1), Bottom: unit.Dp(0), Left: unit.Dp(1), Right: unit.Dp(1)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						t.kvRowW = gtx.Constraints.Max.X
						return dimIfDisabled(gtx, t.headerOverridden(h), func(gtx layout.Context) layout.Dimensions {
							return widgets.KVRow(gtx, th, &h.Key, &h.Value, &h.DelBtn, &t.HeaderKeyW, &h.SplitDrag, &h.splitLastX, &t.HeaderKeyBelowMin, minKey, env, &h.RowHover, &h.RowFade,
								kvRowLine(gtx, i, len(items), anyDrag))
						})
					})
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if i >= len(items)-1 {
						return layout.Dimensions{}
					}
					return rowDivider(gtx)
				}),
			)
		})
	})
}

func (t *RequestTab) reqTabLimited(gtx layout.Context, th *material.Theme, clk *widget.Clickable, label string, active bool, maxLabelW int) layout.Dimensions {
	return t.reqTabCell(gtx, th, clk, label, active, maxLabelW, false)
}

func (t *RequestTab) reqTabCell(gtx layout.Context, th *material.Theme, clk *widget.Clickable, label string, active bool, maxLabelW int, lead bool) layout.Dimensions {
	gtx.Constraints.Min = image.Point{}
	return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		pointer.CursorPointer.Add(gtx.Ops)
		sepW := 0
		macro := op.Record(gtx.Ops)
		dims := layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if !lead {
					return layout.Dimensions{}
				}
				d := reqTabSeparator(gtx, th)
				sepW = d.Size.X
				return d
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(2), Bottom: unit.Dp(2), Left: unit.Dp(5), Right: unit.Dp(5)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					lbl := widgets.MonoLabel(th, unit.Sp(12), label)
					lbl.MaxLines = 1
					if maxLabelW >= 0 {
						gtx.Constraints.Max.X = maxLabelW
						gtx.Constraints.Min.X = min(gtx.Constraints.Min.X, maxLabelW)
						lbl.Truncator = "…"
					}
					if active {
						lbl.Font.Weight = font.Bold
						lbl.Color = theme.Fg
					} else {
						lbl.Color = theme.FgMuted
					}
					return lbl.Layout(gtx)
				})
			}),
		)
		call := macro.Stop()
		size := image.Pt(dims.Size.X, max(dims.Size.Y, gtx.Dp(unit.Dp(28))))
		if clk.Hovered() {
			paint.FillShape(gtx.Ops, theme.BgHover, clip.Rect{Min: image.Pt(sepW, 0), Max: size}.Op())
		}
		off := op.Offset(image.Pt(0, (size.Y-dims.Size.Y)/2)).Push(gtx.Ops)
		call.Add(gtx.Ops)
		off.Pop()
		return layout.Dimensions{Size: size}
	})
}

func reqTabSeparator(gtx layout.Context, th *material.Theme) layout.Dimensions {
	lbl := widgets.MonoLabel(th, unit.Sp(12), "|")
	lbl.Color = theme.Border
	return lbl.Layout(gtx)
}

func (t *RequestTab) reqTabsChildren(gtx layout.Context, th *material.Theme) []layout.FlexChild {
	sep := layout.Rigid(func(gtx layout.Context) layout.Dimensions { return reqTabSeparator(gtx, th) })
	return []layout.FlexChild{
		layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return t.reqTab(gtx, th, &t.HeadersTabBtn, "Headers", t.reqSub() == reqSubHeaders)
		}),
		sep,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return t.reqTab(gtx, th, &t.ParamsTabBtn, "Params", t.reqSub() == reqSubParams)
		}),
		sep,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return t.reqTab(gtx, th, &t.AuthTabBtn, "Auth", t.reqSub() == reqSubAuth)
		}),
		sep,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return t.reqTab(gtx, th, &t.CookiesTabBtn, "Cookies", t.reqSub() == reqSubCookies)
		}),
	}
}

func (t *RequestTab) layoutAuthPanel(gtx layout.Context, th *material.Theme, env map[string]string) layout.Dimensions {
	return layout.UniformInset(unit.Dp(8)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						lbl := widgets.MonoLabel(th, unit.Sp(11), "Type")
						lbl.Color = theme.FgMuted
						return lbl.Layout(gtx)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return t.layoutAuthTypeSelector(gtx, th)
					}),
				)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				switch t.AuthType {
				case authBearer:
					return t.authField(gtx, th, "Token", &t.AuthToken, env)
				case authBasic:
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return t.authField(gtx, th, "Username", &t.AuthUser, env)
						}),
						layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return t.authField(gtx, th, "Password", &t.AuthPass, env)
						}),
					)
				default:
					lbl := widgets.MonoLabel(th, unit.Sp(11), "This request does not use authorization.")
					lbl.Color = theme.FgMuted
					return lbl.Layout(gtx)
				}
			}),
		)
	})
}

func (t *RequestTab) authField(gtx layout.Context, th *material.Theme, label string, ed *widget.Editor, env map[string]string) layout.Dimensions {
	labelW := gtx.Dp(unit.Dp(76))
	fieldH := widgets.KVRowHeight(gtx, th)
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.X = labelW
			gtx.Constraints.Max.X = labelW
			lbl := widgets.MonoLabel(th, unit.Sp(11), label)
			lbl.Color = theme.FgMuted
			return lbl.Layout(gtx)
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.Y = fieldH
			gtx.Constraints.Max.Y = fieldH
			return widgets.TextFieldOverlayBg(gtx, th, ed, label, true, env, 0, unit.Sp(11), widgets.KVSurface())
		}),
	)
}

func (t *RequestTab) layoutAuthTypeSelector(gtx layout.Context, th *material.Theme) layout.Dimensions {
	dims := material.Clickable(gtx, &t.AuthTypeBtn, func(gtx layout.Context) layout.Dimensions {
		pointer.CursorPointer.Add(gtx.Ops)
		macro := op.Record(gtx.Ops)
		dim := layout.Inset{Top: unit.Dp(5), Bottom: unit.Dp(5), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					lbl := widgets.MonoLabel(th, unit.Sp(11), authTypeNames[t.AuthType])
					lbl.Font.Weight = font.Bold
					return lbl.Layout(gtx)
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					s := gtx.Dp(unit.Dp(12))
					gtx.Constraints.Min = image.Pt(s, s)
					gtx.Constraints.Max = gtx.Constraints.Min
					return widgets.IconDropDown.Layout(gtx, theme.FgMuted)
				}),
			)
		})
		call := macro.Stop()
		if t.AuthTypeBtn.Hovered() {
			paint.FillShape(gtx.Ops, theme.BgHover, clip.Rect{Max: dim.Size}.Op())
		}
		call.Add(gtx.Ops)
		widgets.PaintBorder1px(gtx, dim.Size, theme.Border)
		return dim
	})
	if t.AuthTypeOpen {
		items := make([]widgets.MenuItem, len(authTypeNames))
		for i, name := range authTypeNames {
			items[i] = widgets.MenuItem{
				Label:   name,
				Click:   &t.AuthTypeChoices[i],
				Checked: t.AuthType == i,
				Mono:    true,
			}
		}
		deferPlacedMenu(gtx, th, &t.AuthTypeOpen, t.authTypeMenu, dims.Size, false, 160, items)
	}
	return dims
}
