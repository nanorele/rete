package workspace

import (
	"context"
	"image"
	"image/color"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"rete/internal/model"
	"rete/internal/ui/collections"
	"rete/internal/ui/theme"
	"rete/internal/ui/widgets"
	"rete/internal/ws"

	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/font/gofont"
	"github.com/nanorele/gio/io/input"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/text"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget"
	"github.com/nanorele/gio/widget/material"
)

func p5TabBand(rig *vstackRig) image.Rectangle {
	return image.Rect(0, rig.paneTop()+10, 360, rig.paneTop()+24)
}

func p5BtnBand(rig *vstackRig) image.Rectangle {
	return image.Rect(rig.size.X-70, rig.paneTop()+10, rig.size.X, rig.paneTop()+24)
}

func (rig *vstackRig) p5Find(btn *widget.Clickable, area image.Rectangle) (image.Point, bool) {
	box, ok := rig.hoverBox(btn, area, 3, 6)
	if !ok {
		return image.Point{}, false
	}
	return image.Pt((box.Min.X+box.Max.X)/2, (box.Min.Y+box.Max.Y)/2), true
}

func (rig *vstackRig) p5ClickSubTab(t *testing.T, name string, btn *widget.Clickable) {
	t.Helper()
	p, ok := rig.p5Find(btn, p5TabBand(rig))
	if !ok {
		t.Fatalf("the GraphQL pane has no %s sub-tab to click", name)
	}
	rig.clickXY(p.X, p.Y)
	rig.frames(2)
}

func (rig *vstackRig) p5ClickTextField(t *testing.T, name string, x, y0, y1 int) {
	t.Helper()
	runs := rig.cursorRuns(x, y0, y1, pointer.CursorText)
	if len(runs) == 0 {
		t.Fatalf("no %s field under x=%d between y=%d and y=%d", name, x, y0, y1)
	}
	rig.clickXY(x, (runs[0][0]+runs[0][1])/2)
	rig.frames(2)
}

func (rig *vstackRig) p5PickBearer(t *testing.T) {
	t.Helper()
	rig.p5ClickSubTab(t, "Auth", &rig.tab.AuthTabBtn)
	if rig.tab.ReqSubTab != reqSubAuth {
		t.Fatalf("a click on the Auth sub-tab left the pane on sub-tab %d", rig.tab.ReqSubTab)
	}
	top := rig.paneTop() + 34
	sel, ok := rig.p5Find(&rig.tab.AuthTypeBtn, image.Rect(0, top, 300, top+50))
	if !ok {
		t.Fatalf("the Auth panel shows no type selector")
	}
	rig.clickXY(sel.X, sel.Y)
	if !rig.tab.AuthTypeOpen {
		t.Fatalf("a click on the auth type selector did not open its menu")
	}
	box, ok := rig.hoverBox(&rig.tab.AuthTypeChoices[authBearer], image.Rect(sel.X, 0, sel.X+1, rig.size.Y), 1, 4)
	if !ok {
		t.Fatalf("the Bearer Token item is not reachable in the auth type menu")
	}
	rig.clickXY(sel.X, (box.Min.Y+box.Max.Y)/2)
	rig.frames(2)
	if rig.tab.AuthType != authBearer {
		t.Fatalf("picking Bearer Token left the auth type at %d", rig.tab.AuthType)
	}
	rig.p5ClickTextField(t, "Token", 300, top, top+rig.tab.headersRenderH)
}

func p5Request(t *testing.T, tab *RequestTab) *http.Request {
	t.Helper()
	req, _, cancel, err := tab.prepareRequest(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	return req
}

func TestP5W1GraphQLShowsHeadersAuthCookiesSubTabs(t *testing.T) {
	rig := newGQLRig(image.Pt(1000, 700))
	fixWindow(t, rig)
	rig.frames(3)

	if _, ok := rig.p5Find(&rig.tab.ParamsTabBtn, p5TabBand(rig)); ok {
		t.Errorf("the GraphQL pane shows a Params sub-tab, the URL field is the place for query params")
	}
	for _, c := range []struct {
		name string
		btn  *widget.Clickable
		sub  int
		plus bool
	}{
		{"Auth", &rig.tab.AuthTabBtn, reqSubAuth, false},
		{"Cookies", &rig.tab.CookiesTabBtn, reqSubCookies, true},
		{"Headers", &rig.tab.HeadersTabBtn, reqSubHeaders, true},
	} {
		p, ok := rig.p5Find(c.btn, p5TabBand(rig))
		if !ok {
			t.Errorf("the GraphQL pane has no %s sub-tab", c.name)
			continue
		}
		if cur := rig.cursorAt(p.X, p.Y); cur != pointer.CursorPointer {
			t.Errorf("%s sub-tab: cursor over it is %v, want the hand", c.name, cur)
		}
		rig.clickXY(p.X, p.Y)
		rig.frames(2)
		if rig.tab.ReqSubTab != c.sub {
			t.Errorf("a click on the %s sub-tab left the pane on sub-tab %d", c.name, rig.tab.ReqSubTab)
		}
		if !rig.tab.HeadersExpanded {
			t.Errorf("a click on the %s sub-tab collapsed the pane", c.name)
		}
		if _, ok := rig.p5Find(&rig.tab.AddHeaderBtn, p5BtnBand(rig)); ok != c.plus {
			t.Errorf("%s sub-tab: + button shown = %v, want %v", c.name, ok, c.plus)
		}
		if _, ok := rig.p5Find(&rig.tab.ViewGeneratedBtn, p5BtnBand(rig)); !ok {
			t.Errorf("%s sub-tab: the collapse chevron is gone", c.name)
		}
	}
}

func TestP5W1GraphQLActiveSubTabAndChevronTogglePane(t *testing.T) {
	rig := newGQLRig(image.Pt(1000, 700))
	fixWindow(t, rig)
	rig.frames(3)
	rig.p5ClickSubTab(t, "Cookies", &rig.tab.CookiesTabBtn)
	if !rig.tab.HeadersExpanded || rig.tab.ReqSubTab != reqSubCookies {
		t.Fatalf("setup: Cookies not selected (sub=%d expanded=%v)", rig.tab.ReqSubTab, rig.tab.HeadersExpanded)
	}
	rig.p5ClickSubTab(t, "Cookies", &rig.tab.CookiesTabBtn)
	if rig.tab.HeadersExpanded {
		t.Errorf("a click on the active sub-tab label did not collapse the pane")
	}
	rig.p5ClickSubTab(t, "Auth", &rig.tab.AuthTabBtn)
	if !rig.tab.HeadersExpanded || rig.tab.ReqSubTab != reqSubAuth {
		t.Errorf("a click on another sub-tab of a collapsed pane must select and expand it (sub=%d expanded=%v)", rig.tab.ReqSubTab, rig.tab.HeadersExpanded)
	}
	chev, ok := rig.p5Find(&rig.tab.ViewGeneratedBtn, p5BtnBand(rig))
	if !ok {
		t.Fatalf("no collapse chevron")
	}
	rig.clickXY(chev.X, chev.Y)
	rig.frames(2)
	if rig.tab.HeadersExpanded {
		t.Errorf("the chevron did not collapse the pane")
	}
	rig.clickXY(chev.X, chev.Y)
	rig.frames(2)
	if !rig.tab.HeadersExpanded || rig.tab.ReqSubTab != reqSubAuth {
		t.Errorf("the chevron did not expand the pane back on Auth (sub=%d expanded=%v)", rig.tab.ReqSubTab, rig.tab.HeadersExpanded)
	}
}

func TestP5W1GraphQLBearerTypedInAuthPanelIsSent(t *testing.T) {
	rig := newGQLRig(image.Pt(1000, 700))
	fixWindow(t, rig)
	rig.frames(3)
	rig.p5PickBearer(t)
	rig.typeText("tok-123")
	if got := rig.tab.AuthToken.Text(); got != "tok-123" {
		t.Fatalf("typing into the GraphQL Auth panel put %q into the token, want tok-123", got)
	}
	if got := p5Request(t, rig.tab).Header.Get("Authorization"); got != "Bearer tok-123" {
		t.Errorf("the GraphQL request is sent with Authorization %q, want Bearer tok-123", got)
	}
	spec, err := rig.tab.buildRunSpec(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	rreq, err := spec.newRequest(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := rreq.Header.Get("Authorization"); got != "Bearer tok-123" {
		t.Errorf("the runner sends Authorization %q, want Bearer tok-123", got)
	}
	if cmd := BuildCurlCommand(rig.tab, nil); !strings.Contains(cmd, "Authorization: Bearer tok-123") {
		t.Errorf("Copy as cURL lost the bearer token:\n%s", cmd)
	}
}

func TestP5W1GraphQLPlusOnCookiesAddsCookieThatIsSent(t *testing.T) {
	rig := newGQLRig(image.Pt(1000, 700))
	fixWindow(t, rig)
	rig.frames(3)
	rig.p5ClickSubTab(t, "Cookies", &rig.tab.CookiesTabBtn)
	headers := len(rig.tab.Headers)
	plus, ok := rig.p5Find(&rig.tab.AddHeaderBtn, p5BtnBand(rig))
	if !ok {
		t.Fatalf("the Cookies sub-tab has no + button")
	}
	rig.clickXY(plus.X, plus.Y)
	rig.frames(3)
	if len(rig.tab.Cookies) != 1 || len(rig.tab.Headers) != headers {
		t.Fatalf("+ on the Cookies sub-tab: %d cookies, %d headers (was %d), want one new cookie row", len(rig.tab.Cookies), len(rig.tab.Headers), headers)
	}
	rig.typeText("sid")
	if got := rig.tab.Cookies[0].Key.Text(); got != "sid" {
		t.Fatalf("typing right after + put %q into the new cookie name, want sid", got)
	}
	rig.focusTag(&rig.tab.Cookies[0].Value)
	rig.typeText("abc")
	if got := rig.tab.Cookies[0].Value.Text(); got != "abc" {
		t.Fatalf("the cookie value field took %q, want abc", got)
	}
	if got := p5Request(t, rig.tab).Header.Get("Cookie"); got != "sid=abc" {
		t.Errorf("the GraphQL request is sent with Cookie %q, want sid=abc", got)
	}
	if want := rig.tab.kvFitDp(1); rig.tab.HeadersAbsHeight < want {
		t.Errorf("the pane is %ddp after +, too low for the cookie row (%ddp)", rig.tab.HeadersAbsHeight, want)
	}
	del, ok := rig.hoverBox(&rig.tab.Cookies[0].DelBtn, image.Rect(rig.size.X-60, rig.paneTop()+34, rig.size.X, rig.paneTop()+34+rig.tab.headersRenderH), 3, 4)
	if !ok {
		t.Fatalf("the cookie row has no reachable delete button")
	}
	rig.hoverAt((del.Min.X+del.Max.X)/2, (del.Min.Y+del.Max.Y)/2)
	rig.frames(8)
	rig.clickXY((del.Min.X+del.Max.X)/2, (del.Min.Y+del.Max.Y)/2)
	rig.frames(2)
	if len(rig.tab.Cookies) != 0 {
		t.Errorf("the cookie row delete button left %d cookies", len(rig.tab.Cookies))
	}
}

func TestP5W1GraphQLSubTabSwitchFitsThePane(t *testing.T) {
	rig := newGQLRig(image.Pt(1000, 800))
	fixWindow(t, rig)
	rig.tab.HeadersAbsHeight = 120
	rig.frames(3)
	rig.p5ClickSubTab(t, "Auth", &rig.tab.AuthTabBtn)
	if got := rig.tab.HeadersAbsHeight; got != 100 {
		t.Errorf("Auth sub-tab: pane is %ddp, want the auth panel height 100dp", got)
	}
	if got := rig.tab.headersRenderH; got != rig.tab.HeadersAbsHeight {
		t.Errorf("Auth sub-tab: rendered %dpx, want %d", got, rig.tab.HeadersAbsHeight)
	}
	rig.p5ClickSubTab(t, "Cookies", &rig.tab.CookiesTabBtn)
	if got := rig.tab.HeadersAbsHeight; got != 32 {
		t.Errorf("empty Cookies sub-tab: pane is %ddp, want one row (32dp)", got)
	}
	rig.p5ClickSubTab(t, "Headers", &rig.tab.HeadersTabBtn)
	if want := len(rig.tab.Headers)*28 + 4; rig.tab.HeadersAbsHeight != want {
		t.Errorf("Headers sub-tab: pane is %ddp, want %ddp for %d rows", rig.tab.HeadersAbsHeight, want, len(rig.tab.Headers))
	}
	rig.tab.AuthType = authBasic
	rig.p5ClickSubTab(t, "Auth", &rig.tab.AuthTabBtn)
	if got := rig.tab.HeadersAbsHeight; got != 150 {
		t.Errorf("Basic auth: pane is %ddp, want 150dp", got)
	}
	top := rig.paneTop() + 34
	if runs := rig.cursorRuns(300, top, top+rig.tab.headersRenderH, pointer.CursorText); len(runs) != 2 {
		t.Errorf("Basic auth: %d text fields visible in the pane, want Username and Password", len(runs))
	}
}

func TestP5W1ProtocolSwitchKeepsAuthCookiesAndSubTabChoice(t *testing.T) {
	rig := newVStackRig()
	fixWindow(t, rig)
	rig.tab.ApplyAuth(model.ParsedAuth{Type: "bearer", Token: "T"})
	rig.tab.addCookie("a", "1")
	rig.tab.ReqSubTab = reqSubParams
	rig.frames(3)
	rig.tab.ProtocolClickables[2].Click()
	rig.frames(3)
	if rig.tab.Method != MethodGraphQL {
		t.Fatalf("setup: not in GraphQL mode")
	}
	if _, ok := rig.p5Find(&rig.tab.AuthTabBtn, p5TabBand(rig)); !ok {
		t.Errorf("GraphQL mode hides the Auth sub-tab although a bearer token will be sent")
	}
	headers := len(rig.tab.Headers)
	if plus, ok := rig.p5Find(&rig.tab.AddHeaderBtn, p5BtnBand(rig)); ok {
		rig.clickXY(plus.X, plus.Y)
		rig.frames(3)
	}
	if len(rig.tab.Headers) != headers+1 || len(rig.tab.Params) != 0 {
		t.Errorf("with Params chosen in HTTP mode, + in GraphQL mode made %d headers (was %d) and %d params, want a new header row", len(rig.tab.Headers), headers, len(rig.tab.Params))
	}
	req := p5Request(t, rig.tab)
	if got := req.Header.Get("Authorization"); got != "Bearer T" {
		t.Errorf("GraphQL request Authorization = %q, want Bearer T", got)
	}
	if got := req.Header.Get("Cookie"); got != "a=1" {
		t.Errorf("GraphQL request Cookie = %q, want a=1", got)
	}
	rig.tab.ProtocolClickables[0].Click()
	rig.frames(3)
	if rig.tab.ReqSubTab != reqSubParams {
		t.Errorf("back in HTTP mode the sub-tab is %d, want the Params choice kept", rig.tab.ReqSubTab)
	}
	if a := rig.tab.AuthModel(); a.Type != "bearer" || a.Token != "T" {
		t.Errorf("auth after HTTP -> GraphQL -> HTTP = %+v", a)
	}
	if c := rig.tab.CookieModels(); len(c) != 1 || c[0].Key != "a" || c[0].Value != "1" {
		t.Errorf("cookies after HTTP -> GraphQL -> HTTP = %+v", c)
	}
}

func TestP5W1ParamsChoiceRefitsForHeadersInGraphQL(t *testing.T) {
	rig := newVStackRig()
	fixWindow(t, rig)
	for i := 0; i < 4; i++ {
		rig.tab.AddHeader("X-H"+itoa(i), "v")
	}
	rig.frames(3)
	rig.tab.ParamsTabBtn.Click()
	rig.frames(3)
	if rig.tab.HeadersAbsHeight != 32 {
		t.Fatalf("setup: empty Params pane is %ddp, want 32", rig.tab.HeadersAbsHeight)
	}
	rig.tab.ProtocolClickables[2].Click()
	rig.frames(3)
	if want := rig.tab.kvFitDp(len(rig.tab.Headers)); rig.tab.HeadersAbsHeight != want {
		t.Errorf("GraphQL shows the Headers list in a pane of %ddp left over from the Params sub-tab, want %ddp for %d rows", rig.tab.HeadersAbsHeight, want, len(rig.tab.Headers))
	}
	rig.tab.ProtocolClickables[0].Click()
	rig.frames(3)
	if rig.tab.ReqSubTab != reqSubParams || rig.tab.HeadersAbsHeight != 32 {
		t.Errorf("back in HTTP mode: sub-tab %d, pane %ddp, want Params at 32dp", rig.tab.ReqSubTab, rig.tab.HeadersAbsHeight)
	}
}

func TestP5W1GraphQLAuthEditMarksDirtyAndPersists(t *testing.T) {
	rig := newGQLRig(image.Pt(1000, 700))
	fixWindow(t, rig)
	node := &model.ParsedRequest{
		Name:     "g",
		Method:   MethodGraphQL,
		URL:      rig.tab.URLInput.Text(),
		Body:     rig.tab.ReqEditor.Text(),
		BodyType: rig.tab.BodyType,
		Headers:  map[string]string{"Authorization": "secret"},

		GQLQuery:     rig.tab.GQL.Query.Text(),
		GQLVariables: rig.tab.GQL.Variables.Text(),
	}
	rig.tab.LinkedNode = &collections.CollectionNode{Request: node}
	rig.frames(3)
	rig.tab.checkDirty()
	if rig.tab.IsDirty {
		t.Fatalf("setup: the linked GraphQL tab is dirty before any edit")
	}
	rig.p5PickBearer(t)
	rig.typeText("tok")
	rig.frames(2)
	if !rig.tab.IsDirty {
		t.Errorf("editing the bearer token in GraphQL mode did not mark the tab dirty")
	}
	rig.tab.addCookie("sid", "1")
	rig.tab.SaveToCollection()
	if node.Auth.Type != "bearer" || node.Auth.Token != "tok" {
		t.Errorf("saved request auth = %+v, want the bearer token typed in GraphQL mode", node.Auth)
	}
	if len(node.Cookies) != 1 || node.Cookies[0].Key != "sid" {
		t.Errorf("saved request cookies = %+v", node.Cookies)
	}
	back := TabFromState(StateFromTab(rig.tab))
	if back.Method != MethodGraphQL {
		t.Fatalf("restored tab method = %q", back.Method)
	}
	if a := back.AuthModel(); a.Type != "bearer" || a.Token != "tok" {
		t.Errorf("restored GraphQL tab auth = %+v", a)
	}
	if c := back.CookieModels(); len(c) != 1 || c[0].Key != "sid" || c[0].Value != "1" {
		t.Errorf("restored GraphQL tab cookies = %+v", c)
	}
}

func TestP5W1WSHandshakeCarriesNoAuthOrCookiesFromSubTabs(t *testing.T) {
	tab := NewRequestTab("ws")
	tab.Method = MethodWS
	tab.URLInput.SetText("ws://example.com/socket")
	tab.ApplyAuth(model.ParsedAuth{Type: "bearer", Token: "T"})
	tab.addCookie("a", "1")
	tab.AddHeader("X-One", "1")
	h := tab.wsHandshakeHeaders(nil, nil)
	if got := h.Get("X-One"); got != "1" {
		t.Fatalf("setup: handshake headers = %v", h)
	}
	if v := h.Values("Authorization"); len(v) != 0 {
		t.Errorf("the WS handshake carries Authorization %v from the HTTP Auth sub-tab, which the WS tab cannot show", v)
	}
	if v := h.Values("Cookie"); len(v) != 0 {
		t.Errorf("the WS handshake carries Cookie %v from the HTTP Cookies sub-tab, which the WS tab cannot show", v)
	}
}

func TestP5W1CurlForGraphQLSendsThePayload(t *testing.T) {
	tab := NewRequestTab("g")
	tab.Method = MethodGraphQL
	tab.URLInput.SetText("http://api.test/graphql")
	tab.ReqEditor.SetText("raw http body")
	g := tab.EnsureGQL()
	g.Query.SetText("{ me }")
	tab.ApplyAuth(model.ParsedAuth{Type: "bearer", Token: "T"})
	tab.addCookie("a", "1")
	cmd := BuildCurlCommand(tab, nil)
	if strings.Contains(cmd, MethodGraphQL) {
		t.Errorf("Copy as cURL uses the pseudo method %s:\n%s", MethodGraphQL, cmd)
	}
	if !strings.Contains(cmd, "-X POST") {
		t.Errorf("Copy as cURL for GraphQL is not a POST:\n%s", cmd)
	}
	if !strings.Contains(cmd, `{"query":"{ me }"}`) || strings.Contains(cmd, "raw http body") {
		t.Errorf("Copy as cURL for GraphQL does not carry the GraphQL payload:\n%s", cmd)
	}
	for _, want := range []string{"Authorization: Bearer T", "Cookie: a=1", "Content-Type: application/json"} {
		if !strings.Contains(cmd, want) {
			t.Errorf("Copy as cURL for GraphQL lacks %q:\n%s", want, cmd)
		}
	}
}

func p5BinaryTab(t *testing.T, name string) (*RequestTab, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}
	tab := NewRequestTab("b")
	tab.Method = "POST"
	tab.URLInput.SetText("http://example.com/upload")
	tab.BodyType = model.BodyBinary
	tab.BinaryFilePath = path
	tab.UpdateSystemHeaders()
	return tab, path
}

func p5SentContentType(t *testing.T, tab *RequestTab) []string {
	t.Helper()
	req, _, cancel, err := tab.prepareRequest(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	if req.Body != nil {
		_ = req.Body.Close()
	}
	return req.Header.Values("Content-Type")
}

func p5RunnerContentType(t *testing.T, tab *RequestTab) []string {
	t.Helper()
	spec, err := tab.buildRunSpec(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if c, ok := spec.pending.(io.Closer); ok {
		_ = c.Close()
	}
	req, err := spec.newRequest(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	return req.Header.Values("Content-Type")
}

func p5ExtType(ext string) string {
	if ct := mime.TypeByExtension(ext); ct != "" {
		return ct
	}
	return "application/octet-stream"
}

func TestP5W2BinaryAutoContentTypeRowShowsWhatIsSent(t *testing.T) {
	for _, name := range []string{"pic.png", "doc.json", "blob.rete-unknown-ext", "noext"} {
		t.Run(name, func(t *testing.T) {
			tab, path := p5BinaryTab(t, name)
			want := p5ExtType(filepath.Ext(path))
			row := generatedHeader(tab, "Content-Type")
			if row == nil {
				t.Fatalf("no auto Content-Type row for a binary body")
			}
			sent := p5SentContentType(t, tab)
			if len(sent) != 1 || sent[0] != want {
				t.Fatalf("setup: the request is sent with Content-Type %v, want [%s]", sent, want)
			}
			if got := row.Value.Text(); got != sent[0] {
				t.Errorf("the auto row says Content-Type: %s, the request is sent with %s", got, sent[0])
			}
			if got := p5RunnerContentType(t, tab); len(got) != 1 || got[0] != want {
				t.Errorf("the runner sends Content-Type %v, want [%s]", got, want)
			}
			cmd := BuildCurlCommand(tab, nil)
			if n := strings.Count(cmd, "Content-Type: "); n != 1 || !strings.Contains(cmd, "-H 'Content-Type: "+want+"'") {
				t.Errorf("Copy as cURL prints %d Content-Type headers, want exactly %q:\n%s", n, want, cmd)
			}
		})
	}
}

func TestP5W2UserContentTypeWinsForBinaryBody(t *testing.T) {
	tab, _ := p5BinaryTab(t, "pic.png")
	tab.AddHeader("content-type", "application/x-custom")
	tab.UpdateSystemHeaders()
	if generatedHeader(tab, "Content-Type") != nil {
		t.Fatalf("setup: the auto Content-Type row stays next to the user's own row")
	}
	if got := p5SentContentType(t, tab); len(got) != 1 || got[0] != "application/x-custom" {
		t.Errorf("the request is sent with Content-Type %v, the Headers list shows the user's application/x-custom", got)
	}
	if got := p5RunnerContentType(t, tab); len(got) != 1 || got[0] != "application/x-custom" {
		t.Errorf("the runner sends Content-Type %v, the Headers list shows the user's application/x-custom", got)
	}
	if cmd := BuildCurlCommand(tab, nil); strings.Count(cmd, "ontent-") != 1 || !strings.Contains(cmd, "content-type: application/x-custom") {
		t.Errorf("Copy as cURL does not print the user's Content-Type once:\n%s", cmd)
	}

	edited, _ := p5BinaryTab(t, "pic.png")
	row := generatedHeader(edited, "Content-Type")
	row.Value.SetText("image/x-edited")
	if got := p5SentContentType(t, edited); len(got) != 1 || got[0] != "image/x-edited" {
		t.Errorf("after editing the auto row to image/x-edited the request is sent with Content-Type %v", got)
	}
}

func TestP5W2DeletedAutoContentTypeIsNotSentForBinaryBody(t *testing.T) {
	tab, _ := p5BinaryTab(t, "pic.png")
	tab.suppressAuto("Content-Type")
	tab.UpdateSystemHeaders()
	if generatedHeader(tab, "Content-Type") != nil {
		t.Fatalf("setup: the deleted auto row is back")
	}
	if got := p5SentContentType(t, tab); len(got) != 0 {
		t.Errorf("the auto Content-Type row was deleted, the list shows none, yet the request is sent with %v", got)
	}
	if got := p5RunnerContentType(t, tab); len(got) != 0 {
		t.Errorf("the auto Content-Type row was deleted, yet the runner sends %v", got)
	}
}

func TestP5W2MultipartKeepsItsGeneratedBoundary(t *testing.T) {
	tab := NewRequestTab("m")
	tab.Method = "POST"
	tab.URLInput.SetText("http://example.com/upload")
	tab.BodyType = model.BodyFormData
	tab.FormParts = append(tab.FormParts, NewFormPart("k", "v", model.FormPartText, "", 0))
	tab.AddHeader("Content-Type", "multipart/form-data")
	got := p5SentContentType(t, tab)
	if len(got) != 1 || !strings.HasPrefix(got[0], "multipart/form-data; boundary=") {
		t.Errorf("multipart request Content-Type = %v, want the generated boundary", got)
	}
	if got := p5RunnerContentType(t, tab); len(got) != 1 || !strings.HasPrefix(got[0], "multipart/form-data; boundary=") {
		t.Errorf("runner multipart Content-Type = %v, want the generated boundary", got)
	}
}

func TestP5W2ChosenFileRefreshesAutoRowAndDirtyInTheSameFrame(t *testing.T) {
	rig := newVStackRig()
	rig.tab.BodyType = model.BodyBinary
	rig.tab.UpdateSystemHeaders()
	rig.tab.LinkedNode = &collections.CollectionNode{Request: &model.ParsedRequest{
		Method: rig.tab.Method, URL: rig.tab.URLInput.Text(), Body: rig.tab.ReqEditor.Text(), BodyType: model.BodyBinary,
		Headers: map[string]string{"Authorization": "secret"},
	}}
	rig.frames(3)
	if rig.tab.IsDirty {
		t.Fatalf("setup: tab dirty before a file is chosen")
	}
	if row := generatedHeader(rig.tab, "Content-Type"); row == nil || row.Value.Text() != "application/octet-stream" {
		t.Fatalf("setup: no octet-stream auto row while no file is chosen")
	}
	for _, name := range []string{"a.png", "b.json", ""} {
		path := ""
		if name != "" {
			path = filepath.Join(t.TempDir(), name)
		}
		rig.tab.binaryFileChan <- binaryFileResult{path: path, size: 4}
		rig.frame()
		if rig.tab.BinaryFilePath != path {
			t.Fatalf("setup: chosen file not taken: %q", rig.tab.BinaryFilePath)
		}
		row := generatedHeader(rig.tab, "Content-Type")
		if want := p5ExtType(filepath.Ext(path)); row == nil || row.Value.Text() != want {
			got := "<none>"
			if row != nil {
				got = row.Value.Text()
			}
			t.Errorf("file %q chosen: the auto row says Content-Type: %s on the frame that shows the file, want %s", name, got, want)
		}
		if name == "a.png" && !rig.tab.IsDirty {
			t.Errorf("choosing a file did not mark the linked tab dirty on the frame that shows the file")
		}
	}
}

func TestP5W2RestoredBinaryTabShowsItsContentType(t *testing.T) {
	src, path := p5BinaryTab(t, "pic.png")
	back := TabFromState(StateFromTab(src))
	if back.BinaryFilePath != path || back.BodyType != model.BodyBinary {
		t.Fatalf("setup: restored tab lost the binary body: %q %v", back.BinaryFilePath, back.BodyType)
	}
	row := generatedHeader(back, "Content-Type")
	if row == nil {
		t.Fatalf("restored binary tab has no auto Content-Type row")
	}
	if want := p5ExtType(".png"); row.Value.Text() != want {
		t.Errorf("restored binary tab: auto Content-Type row says %s, want %s", row.Value.Text(), want)
	}
}

func TestP5W4ContextMenuClosesWhenTheResponseIsReplaced(t *testing.T) {
	b64 := testPNGBase64(t, 20, 12, false)
	rig := newRespBodyRig(t, "{\n  \"message\": \""+b64+"\"\n}")
	x, y := rig.linePos(1, 300)
	rig.press(pointer.ButtonSecondary, x, y)
	if !rig.tab.RespCtxOpen || previewItem(t, rig.tab).Disabled {
		t.Fatalf("setup: the context menu is not open with Preview enabled")
	}
	rig.tab.RespEditor.SetText("{\n  \"other\": \"a different response that is long enough to cover the old selection offsets, padded: " + strings.Repeat("x", 200) + "\"\n}")
	rig.frame()
	if rig.tab.RespCtxOpen {
		items := rig.tab.respContextItems()
		t.Errorf("the context menu stays open over a new response body; Copy (disabled=%v) and Preview (disabled=%v) still point at the old one and do nothing", items[0].Disabled, previewItem(t, rig.tab).Disabled)
	}
}

func TestP5W4ContextMenuFlagClearsWhenTheViewerIsHidden(t *testing.T) {
	rig := newVStackRig()
	fixWindow(t, rig)
	rig.tab.RespEditor.SetText("{\n  \"a\": 1\n}")
	rig.frames(3)
	x, y := 300, rig.size.Y-40
	rig.r.Queue(pointer.Event{Kind: pointer.Press, Position: f32.Pt(float32(x), float32(y)), Buttons: pointer.ButtonSecondary, Source: pointer.Mouse})
	rig.frame()
	rig.r.Queue(pointerRelease(x, y))
	rig.frames(2)
	if !rig.tab.RespCtxOpen {
		t.Fatalf("setup: a right-click at %d,%d did not open the response context menu", x, y)
	}
	rig.tab.PreviewEnabled = false
	rig.tab.respSize = 10
	rig.frames(2)
	if rig.tab.respViewerShown() {
		t.Fatalf("setup: the response viewer is still shown")
	}
	if rig.tab.RespCtxOpen {
		t.Errorf("the response viewer is gone (response saved to a file) but its context menu still counts as open, so the app keeps a popup backdrop that eats the next click")
	}
}

func TestP5W3WorkspaceColoursAreReadableOnEveryTheme(t *testing.T) {
	t.Cleanup(func() { theme.Apply(theme.Dark) })
	for _, def := range theme.Registry {
		theme.Apply(theme.PaletteFor(def.ID, nil))
		check := func(what string, min float32, c color.NRGBA, bgs ...color.NRGBA) {
			t.Helper()
			if c.A != 255 {
				t.Errorf("%s: %s is translucent (%v)", def.ID, what, c)
			}
			for _, bg := range bgs {
				bg.A = 255
				if got := theme.ContrastRatio(c, bg); got < min-0.005 {
					t.Errorf("%s: %s has contrast %.2f < %.1f on %v", def.ID, what, got, min, bg)
				}
			}
		}
		pane := widgets.KVSurface()
		rows := []color.NRGBA{theme.Bg, theme.BgHover, selectedRowFill()}
		header := []color.NRGBA{theme.Bg, theme.BgHover}
		for _, m := range []string{"GET", "POST", "PUT", "DELETE", "HEAD", "PATCH", "OPTIONS", "QUERY", "CUSTOM"} {
			check("method button "+m, minTextContrast, methodButtonColor(m), theme.BgSecondary, buttonHoverFill(theme.BgSecondary))
			check("method menu item "+m, minTextContrast, methodMenuColor(m), theme.BgMenu, theme.BgHover)
		}
		check("example name", minTextContrast, exampleNameColor(), theme.Bg)
		check("save-to-collection icon", minMarkContrast, saveIconColor(), header...)
		check("pinned layout border", minMarkContrast, pinnedLayoutBorder(), theme.Bg, theme.BgHover, selectedRowFill(), theme.Composite(theme.AccentDim, theme.BgHover))
		check("runner progress bar", minMarkContrast, runProgressFill(), theme.BgDark)
		check("runner Running", minTextContrast, runRunningColor(), pane)
		check("runner Finished / OK", minTextContrast, runOKColor(), pane)
		check("runner Fail count", minTextContrast, *failColor(1), pane)
		for _, code := range []int{0, 101, 200, 302, 404, 503} {
			check("runner status "+statusLabel(code), minTextContrast, runStatusColor(code), pane)
		}
		check("WS error status", minTextContrast, wsStatusErrorColor(), header...)
		check("WS error row", minTextContrast, wsRowErrorColor(), rows...)
		for _, d := range []ws.Dir{ws.DirIn, ws.DirOut} {
			check("WS direction mark", minTextContrast, wsDirColor(d), rows...)
		}
		for _, op := range []ws.Opcode{ws.OpText, ws.OpBinary, ws.OpPing, ws.OpPong, ws.OpClose, ws.Opcode(0)} {
			check("WS opcode "+op.String(), minTextContrast, wsOpColor(op), rows...)
		}
		for name, b := range map[string][2]color.NRGBA{
			"Disconnect": {theme.DangerFg, theme.Cancel},
			"Ping":       {theme.Fg, theme.BgField},
		} {
			label := miniBtnLabel(b[0], b[1])
			check("WS "+name+" button label", minTextContrast, label, b[1], miniBtnHoverFill(b[1], label))
			if miniBtnHoverFill(b[1], label) == b[1] {
				t.Errorf("%s: the %s button has no hover fill", def.ID, name)
			}
		}
	}
}

func TestP5W3ReadableKeepsColoursThatAlreadyWork(t *testing.T) {
	t.Cleanup(func() { theme.Apply(theme.Dark) })
	theme.Apply(theme.Dark)
	if got := runOKColor(); got != theme.MethodGet {
		t.Errorf("a readable method colour was changed: %v -> %v", theme.MethodGet, got)
	}
	if got := wsOpColor(ws.OpPing); got != theme.FgMuted {
		t.Errorf("the muted foreground was changed on its own rows: %v -> %v", theme.FgMuted, got)
	}
	if got := wsDirColor(ws.DirOut); got == theme.Accent {
		t.Errorf("the dark-theme accent (contrast %.2f) is used for text unchanged", theme.ContrastRatio(theme.Accent, theme.Bg))
	} else if !(got.B > got.G && got.G > got.R) {
		t.Errorf("the corrected accent lost its hue: %v", got)
	}
}

func TestP5R18TypingADeletedAutoHeaderAgainBringsItBack(t *testing.T) {
	rig := newVStackRig()
	rig.tab.UpdateSystemHeaders()
	rig.frames(2)
	ct := generatedHeader(rig.tab, "Content-Type")
	if ct == nil {
		t.Fatalf("setup: no auto Content-Type row")
	}
	ct.DelBtn.Click()
	rig.frames(2)
	if generatedHeader(rig.tab, "Content-Type") != nil || !rig.tab.suppressedAuto["content-type"] {
		t.Fatalf("setup: deleting the auto row did not suppress it")
	}
	if got := p5Request(t, rig.tab).Header.Values("Content-Type"); len(got) != 0 {
		t.Fatalf("setup: Content-Type still sent: %v", got)
	}

	rig.tab.AddHeaderBtn.Click()
	rig.frames(3)
	rig.typeText("content-type")
	rig.frames(2)
	own := rig.tab.Headers[len(rig.tab.Headers)-1]
	if own.IsGenerated || own.Key.Text() != "content-type" {
		t.Fatalf("setup: the typed row is %q (generated=%v)", own.Key.Text(), own.IsGenerated)
	}
	if rig.tab.suppressedAuto["content-type"] {
		t.Errorf("typing the header name again did not lift the suppression of the auto Content-Type row")
	}
	if generatedHeader(rig.tab, "Content-Type") != nil {
		t.Errorf("the auto row came back next to the user's own Content-Type row")
	}
	own.DelBtn.Click()
	rig.frames(2)
	back := generatedHeader(rig.tab, "Content-Type")
	if back == nil {
		t.Fatalf("after the user's own Content-Type row was removed the auto row is not back: a deleted auto header can never be restored")
	}
	if got := p5Request(t, rig.tab).Header.Get("Content-Type"); got != back.Value.Text() {
		t.Errorf("request Content-Type = %q, the restored auto row says %q", got, back.Value.Text())
	}
	for _, k := range StateFromTab(rig.tab).SuppressedAuto {
		if k == "content-type" {
			t.Errorf("the restored auto header is still persisted as suppressed")
		}
	}
	if !rig.tab.suppressedAuto["user-agent"] && generatedHeader(rig.tab, "User-Agent") == nil {
		t.Errorf("restoring Content-Type removed the auto User-Agent row")
	}
}

func TestP5M5EmptyNoWrapEditorWithLongHintHasNoScrollStrip(t *testing.T) {
	th := material.NewTheme()
	th.Shaper = text.NewShaper(text.WithCollection(gofont.Collection()))
	var r input.Router
	var ed widget.Editor
	ops := new(op.Ops)
	size := image.Pt(160, 40)
	hint := strings.Repeat("a very long placeholder ", 12)
	now := time.Unix(1700000000, 0)
	frame := func() {
		now = now.Add(16 * time.Millisecond)
		ops.Reset()
		gtx := layout.Context{
			Ops:         ops,
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(size),
			Now:         now,
			Source:      r.Source(),
		}
		es := material.Editor(th, &ed, hint)
		es.TextSize = unit.Sp(12)
		layoutNoWrapEditor(gtx, es)
		r.Frame(ops)
	}
	strip := func() (other []int) {
		for y := 0; y < size.Y; y++ {
			for x := 2; x < size.X; x += 6 {
				r.Queue(pointer.Event{Kind: pointer.Move, Position: f32.Pt(float32(x), float32(y)), Source: pointer.Mouse})
				frame()
				frame()
				if c := r.Cursor(); c != pointer.CursorText && c != pointer.CursorDefault {
					other = append(other, y)
					break
				}
			}
		}
		return other
	}
	frame()
	frame()
	if rows := strip(); len(rows) > 0 {
		t.Errorf("an empty no-wrap editor shows a horizontal scroll thumb (hand/resize cursor on rows %d..%d) sized for its placeholder", rows[0], rows[len(rows)-1])
	}
	r.Queue(pointer.Event{Kind: pointer.Scroll, Position: f32.Pt(40, 10), Source: pointer.Mouse, Scroll: f32.Pt(300, 0), Modifiers: 0})
	frame()
	frame()
	if x := widgets.GetEditorScrollX(&ed); x != 0 {
		t.Errorf("an empty no-wrap editor scrolled its placeholder sideways by %dpx", x)
	}
	ed.SetText(strings.Repeat("real text ", 40))
	frame()
	frame()
	if rows := strip(); len(rows) == 0 {
		t.Errorf("an editor with long text lost its horizontal scroll thumb")
	}
}

func TestP5NoTextBelowTenSp(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`unit\.Sp\((\d+(?:\.\d+)?)\)`)
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(src), "\n") {
			for _, m := range re.FindAllStringSubmatch(line, -1) {
				if sz, _ := strconv.ParseFloat(m[1], 64); sz < 10 {
					t.Errorf("%s:%d draws text at %ssp, below the 10sp floor: %s", f, i+1, m[1], strings.TrimSpace(line))
				}
			}
		}
	}
}
