package workspace

import (
	"image"
	"testing"

	"rete/internal/model"
)

func TestL11ParamsWithReservedCharsRoundTrip(t *testing.T) {
	tab := NewRequestTab("t")
	tab.URLInput.SetText("http://example.com/p#frag")
	tab.syncParamsFromURL()
	tab.addParam("q", "a#b&c")
	tab.addParam("k=x", "v")
	tab.syncURLFromParams()
	if got := tab.URLInput.Text(); got != "http://example.com/p?q=a%23b%26c&k%3Dx=v#frag" {
		t.Errorf("URL after adding params = %q", got)
	}
	tab.syncParamsFromURL()
	if len(tab.Params) != 2 {
		t.Fatalf("reparsed %d params, want 2", len(tab.Params))
	}
	if k, v := tab.Params[0].Key.Text(), tab.Params[0].Value.Text(); k != "q" || v != "a#b&c" {
		t.Errorf("param 0 came back as %q=%q, want q=a#b&c", k, v)
	}
	if k, v := tab.Params[1].Key.Text(), tab.Params[1].Value.Text(); k != "k=x" || v != "v" {
		t.Errorf("param 1 came back as %q=%q, want k=x=v", k, v)
	}
}

func TestReview5ParamSyncKeepsUntouchedParamsEncoding(t *testing.T) {
	for _, u := range []string{
		"http://example.com/cb?sig=abc%3D%3D&b=1",
		"http://example.com/cb?next=a%3db&b=1",
	} {
		tab := NewRequestTab("p")
		tab.URLInput.SetText(u)
		tab.syncParamsFromURL()
		if len(tab.Params) != 2 {
			t.Fatalf("setup: %d params parsed from %q", len(tab.Params), u)
		}
		tab.Params[1].Value.SetText("2")
		tab.syncURLFromParams()
		want := u[:len(u)-1] + "2"
		if got := tab.URLInput.Text(); got != want {
			t.Errorf("editing param b rewrote the percent-encoding of another param:\n was:  %s\n want: %s\n got:  %s", u, want, got)
		}
	}
}

func TestActiveKVItemsFollowsSubTab(t *testing.T) {
	tab := NewRequestTab("t")
	tab.AddHeader("H", "1")
	tab.addParam("P", "2")
	tab.addCookie("C", "3")

	cases := []struct {
		sub  int
		want string
	}{
		{reqSubHeaders, "H"},
		{reqSubParams, "P"},
		{reqSubCookies, "C"},
		{reqSubAuth, "H"},
		{99, "H"},
	}
	for _, c := range cases {
		tab.ReqSubTab = c.sub
		items := tab.activeKVItems()
		if len(items) == 0 {
			t.Fatalf("sub-tab %d returned no items", c.sub)
		}
		if got := items[0].Key.Text(); got != c.want {
			t.Errorf("sub-tab %d -> first key %q, want %q", c.sub, got, c.want)
		}
		list := tab.activeKVList()
		if list == nil {
			t.Errorf("sub-tab %d returned a nil list", c.sub)
		}
	}
}

func TestRequestSubTabPanelsRender(t *testing.T) {
	cases := []struct {
		name     string
		sub      int
		authType int
		cookies  bool
		params   bool
	}{
		{"headers", reqSubHeaders, authNone, false, false},
		{"params", reqSubParams, authNone, false, true},
		{"params empty", reqSubParams, authNone, false, false},
		{"cookies", reqSubCookies, authNone, true, false},
		{"cookies empty", reqSubCookies, authNone, false, false},
		{"auth none", reqSubAuth, authNone, false, false},
		{"auth bearer", reqSubAuth, authBearer, false, false},
		{"auth basic", reqSubAuth, authBasic, false, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rig := newVStackRig()
			rig.size = image.Pt(1100, 700)
			rig.tab.HeadersExpanded = true
			rig.tab.ReqSubTab = c.sub
			rig.tab.AuthType = c.authType
			rig.tab.AuthToken.SetText("{{tok}}")
			rig.tab.AuthUser.SetText("user")
			rig.tab.AuthPass.SetText("pass")
			if c.cookies {
				rig.tab.ApplyCookies([]model.ParsedKV{{Key: "sid", Value: "1"}})
			}
			if c.params {
				rig.tab.URLInput.SetText("http://example.com?a=1&b=2")
			}
			for i := 0; i < 3; i++ {
				rig.frame()
			}
		})
	}
}

func TestCookieDeleteButtonRemovesRow(t *testing.T) {
	rig := newVStackRig()
	rig.size = image.Pt(1100, 700)
	rig.tab.HeadersExpanded = true
	rig.tab.ReqSubTab = reqSubCookies
	rig.tab.ApplyCookies([]model.ParsedKV{{Key: "a", Value: "1"}, {Key: "b", Value: "2"}})
	rig.frame()

	rig.tab.Cookies[0].DelBtn.Click()
	rig.frame()
	rig.frame()
	if len(rig.tab.Cookies) != 1 {
		t.Fatalf("cookies = %d, want 1 after deleting a row", len(rig.tab.Cookies))
	}
	if rig.tab.Cookies[0].Key.Text() != "b" {
		t.Errorf("remaining cookie = %q, want b", rig.tab.Cookies[0].Key.Text())
	}
}

func TestSplitURLQuery(t *testing.T) {
	cases := []struct {
		in                    string
		base, query, fragment string
	}{
		{"https://x/y", "https://x/y", "", ""},
		{"https://x/y?a=1&b=2", "https://x/y", "a=1&b=2", ""},
		{"https://x/y?a=1#frag", "https://x/y", "a=1", "#frag"},
		{"https://x/y#frag", "https://x/y", "", "#frag"},
	}
	for _, c := range cases {
		b, q, f := splitURLQuery(c.in)
		if b != c.base || q != c.query || f != c.fragment {
			t.Errorf("splitURLQuery(%q) = (%q,%q,%q), want (%q,%q,%q)", c.in, b, q, f, c.base, c.query, c.fragment)
		}
	}
}

func TestParamsSyncToURL(t *testing.T) {
	tab := NewRequestTab("t")
	tab.URLInput.SetText("https://api.example.com/users#top")
	tab.addParam("q", "gophers")
	tab.addParam("n", "10")
	tab.addParam("", "")
	tab.syncURLFromParams()
	got := tab.URLInput.Text()
	want := "https://api.example.com/users?q=gophers&n=10#top"
	if got != want {
		t.Errorf("URL = %q, want %q", got, want)
	}
}

func TestAuthHeaderValue(t *testing.T) {
	tab := NewRequestTab("t")
	if v := tab.authHeaderValue(nil); v != "" {
		t.Errorf("none auth = %q, want empty", v)
	}

	tab.AuthType = authBearer
	tab.AuthToken.SetText("abc.def")
	if v := tab.authHeaderValue(nil); v != "Bearer abc.def" {
		t.Errorf("bearer = %q", v)
	}

	tab.AuthType = authBasic
	tab.AuthUser.SetText("user")
	tab.AuthPass.SetText("pass")
	if v := tab.authHeaderValue(nil); v != "Basic dXNlcjpwYXNz" {
		t.Errorf("basic = %q, want Basic dXNlcjpwYXNz", v)
	}
}

func TestCookieHeaderValue(t *testing.T) {
	tab := NewRequestTab("t")
	if v := tab.cookieHeaderValue(nil); v != "" {
		t.Errorf("empty cookies = %q", v)
	}
	tab.addCookie("session_id", "abc123")
	tab.addCookie("theme", "dark")
	tab.addCookie("", "ignored")
	if v := tab.cookieHeaderValue(nil); v != "session_id=abc123; theme=dark" {
		t.Errorf("cookies = %q", v)
	}
}

func TestAuthTypeModelRoundTrip(t *testing.T) {
	for _, at := range []int{authNone, authBearer, authBasic} {
		s := authTypeToModel(at)
		if got := authTypeFromModel(s); got != at {
			t.Errorf("round trip auth %d -> %q -> %d", at, s, got)
		}
	}
	if got := authTypeFromModel("nonsense"); got != authNone {
		t.Errorf("authTypeFromModel(nonsense) = %d, want authNone", got)
	}
	if got := authTypeFromModel(""); got != authNone {
		t.Errorf("authTypeFromModel(empty) = %d, want authNone", got)
	}
	if got := authTypeToModel(99); got != "" {
		t.Errorf("authTypeToModel(99) = %q, want empty", got)
	}
}

func TestApplyAuthRoundTrip(t *testing.T) {
	cases := []model.ParsedAuth{
		{Type: "bearer", Token: "tok"},
		{Type: "basic", Username: "u", Password: "p"},
		{Type: "", Token: "", Username: "", Password: ""},
		{Type: "bearer", Token: "токен ünïcode"},
	}
	for _, want := range cases {
		tab := NewRequestTab("t")
		tab.ApplyAuth(want)
		got := tab.AuthModel()
		if got.Type != want.Type || got.Token != want.Token ||
			got.Username != want.Username || got.Password != want.Password {
			t.Errorf("ApplyAuth/AuthModel round trip: got %+v, want %+v", got, want)
		}
	}
}

func TestExplicitNoauthSurvivesOpenAndSave(t *testing.T) {
	tab := linkedTab("GET", "https://example.com/public", "", model.BodyRaw)
	tab.LinkedNode.Request.Auth = model.ParsedAuth{Type: model.AuthNone}
	tab.ApplyAuth(tab.LinkedNode.Request.Auth)
	if tab.AuthType != authNone {
		t.Fatalf("AuthType = %d, want authNone", tab.AuthType)
	}
	tab.checkDirty()
	if tab.IsDirty {
		t.Error("opening a request with explicit noauth must not mark it dirty")
	}
	tab.SaveToCollection()
	if got := tab.LinkedNode.Request.Auth.Type; got != model.AuthNone {
		t.Errorf("saved auth type = %q, explicit noauth turned into inherited auth", got)
	}
}

func TestMissingAuthStaysInheritedAfterTabSave(t *testing.T) {
	tab := linkedTab("GET", "https://example.com/private", "", model.BodyRaw)
	tab.ApplyAuth(tab.LinkedNode.Request.Auth)
	tab.checkDirty()
	if tab.IsDirty {
		t.Error("a request without auth must not be dirty after opening")
	}
	tab.SaveToCollection()
	if got := tab.LinkedNode.Request.Auth.Type; got != "" {
		t.Errorf("saved auth type = %q, a request without an auth key must keep inheriting", got)
	}
}

func TestChoosingNoAuthAfterBearerSavesExplicitNoauth(t *testing.T) {
	tab := linkedTab("GET", "https://example.com/public", "", model.BodyRaw)
	tab.LinkedNode.Request.Auth = model.ParsedAuth{Type: "bearer", Token: "T"}
	tab.ApplyAuth(tab.LinkedNode.Request.Auth)

	rig := newVStackRig()
	tab.AuthTypeChoices[authNone].Click()
	tab.updateReqSubTabs(rig.gtx())

	if tab.AuthType != authNone {
		t.Fatalf("AuthType = %d, want authNone after choosing No Auth", tab.AuthType)
	}
	tab.SaveToCollection()
	if got := tab.LinkedNode.Request.Auth.Type; got != model.AuthNone {
		t.Errorf("saved auth type = %q, want explicit noauth so the request stops inheriting", got)
	}

	tab.AuthTypeChoices[authBearer].Click()
	tab.updateReqSubTabs(rig.gtx())
	if got := tab.AuthModel().Type; got != "bearer" {
		t.Errorf("AuthModel().Type = %q after choosing bearer again", got)
	}
}

func TestApplyAuthUnknownTypeNormalizes(t *testing.T) {
	tab := NewRequestTab("t")
	tab.ApplyAuth(model.ParsedAuth{Type: "oauth2", Token: "tok"})
	if tab.AuthType != authNone {
		t.Errorf("AuthType = %d, want authNone for unknown type", tab.AuthType)
	}
	if got := tab.AuthModel().Type; got != "" {
		t.Errorf("AuthModel().Type = %q, want empty", got)
	}
}

func TestApplyCookiesRoundTrip(t *testing.T) {
	in := []model.ParsedKV{
		{Key: "session", Value: "abc"},
		{Key: "theme", Value: "dark"},
	}
	tab := NewRequestTab("t")
	tab.ApplyCookies(in)
	got := tab.CookieModels()
	if len(got) != len(in) {
		t.Fatalf("CookieModels() len = %d, want %d", len(got), len(in))
	}
	for i := range in {
		if got[i] != in[i] {
			t.Errorf("cookie[%d] = %+v, want %+v", i, got[i], in[i])
		}
	}
}

func TestApplyCookiesReplacesPrevious(t *testing.T) {
	tab := NewRequestTab("t")
	tab.ApplyCookies([]model.ParsedKV{{Key: "a", Value: "1"}, {Key: "b", Value: "2"}})
	tab.ApplyCookies([]model.ParsedKV{{Key: "c", Value: "3"}})
	got := tab.CookieModels()
	if len(got) != 1 || got[0].Key != "c" {
		t.Errorf("CookieModels() = %+v, want only cookie c", got)
	}
}

func TestCookieModelsSkipsEmptyKeys(t *testing.T) {
	tab := NewRequestTab("t")
	tab.ApplyCookies([]model.ParsedKV{{Key: "", Value: "orphan"}, {Key: "k", Value: "v"}})
	got := tab.CookieModels()
	if len(got) != 1 || got[0].Key != "k" {
		t.Errorf("CookieModels() = %+v, want only cookie k", got)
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
