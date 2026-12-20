package model

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func fullAppSettings() AppSettings {
	s := DefaultSettings()
	rv := reflect.ValueOf(&s).Elem()
	for i := 0; i < rv.NumField(); i++ {
		f := rv.Field(i)
		switch f.Kind() {
		case reflect.String:
			f.SetString("s-" + rv.Type().Field(i).Name)
		case reflect.Int:
			f.SetInt(int64(i + 1))
		case reflect.Bool:
			f.SetBool(true)
		case reflect.Float32:
			f.SetFloat(0.75)
		}
	}
	s.DefaultHeaders = []DefaultHeader{{Key: "X-A", Value: "1"}, {Key: "X-B", Value: "2"}}
	s.SyntaxOverrides = map[string]ThemeSyntaxOverride{"dark": {Plain: "#111"}}
	s.ThemeOverrides = map[string]ThemeColorOverride{"dark": {Bg: "#222"}}
	s.CustomThemes = []CustomTheme{{ID: "c1", Name: "C1", BasedOn: "dark", Palette: ThemeColorOverride{Accent: "#333"}}}
	return s
}

func TestAppSettings_MapAndSliceEdgeCases(t *testing.T) {
	cases := []struct {
		name  string
		seed  AppSettings
		in    string
		check func(t *testing.T, s AppSettings)
	}{
		{"empty-maps-become-nil", AppSettings{SyntaxOverrides: map[string]ThemeSyntaxOverride{"a": {}}},
			`{"syntax_overrides":{},"theme_overrides":{}}`,
			func(t *testing.T, s AppSettings) {
				if s.SyntaxOverrides != nil || s.ThemeOverrides != nil {
					t.Errorf("want nil maps, got %#v / %#v", s.SyntaxOverrides, s.ThemeOverrides)
				}
			}},
		{"null-maps-keep-existing", AppSettings{SyntaxOverrides: map[string]ThemeSyntaxOverride{"a": {Plain: "p"}}},
			`{"syntax_overrides":null,"theme_overrides":null,"custom_themes":null}`,
			func(t *testing.T, s AppSettings) {
				if len(s.SyntaxOverrides) != 1 {
					t.Errorf("null must be skipped, got %#v", s.SyntaxOverrides)
				}
			}},
		{"populated-maps", AppSettings{},
			`{"syntax_overrides":{"dark":{"plain":"#1"},"light":null},"theme_overrides":{"dark":{"bg":"#2"}}}`,
			func(t *testing.T, s AppSettings) {
				if s.SyntaxOverrides["dark"].Plain != "#1" {
					t.Errorf("syntax_overrides = %#v", s.SyntaxOverrides)
				}
				if s.SyntaxOverrides["light"] != (ThemeSyntaxOverride{}) {
					t.Errorf("null map value should decode to zero, got %#v", s.SyntaxOverrides["light"])
				}
				if s.ThemeOverrides["dark"].Bg != "#2" {
					t.Errorf("theme_overrides = %#v", s.ThemeOverrides)
				}
			}},
		{"headers-reset", AppSettings{DefaultHeaders: []DefaultHeader{{Key: "a"}, {Key: "b"}}},
			`{"default_headers":[{"key":"c","value":"1"}]}`,
			func(t *testing.T, s AppSettings) {
				if len(s.DefaultHeaders) != 1 || s.DefaultHeaders[0].Key != "c" {
					t.Errorf("DefaultHeaders = %#v", s.DefaultHeaders)
				}
			}},
		{"headers-empty-array", AppSettings{}, `{"default_headers":[]}`,
			func(t *testing.T, s AppSettings) {
				if s.DefaultHeaders == nil || len(s.DefaultHeaders) != 0 {
					t.Errorf("DefaultHeaders = %#v, want empty non-nil", s.DefaultHeaders)
				}
			}},
		{"headers-null", AppSettings{DefaultHeaders: []DefaultHeader{{Key: "a"}}}, `{"default_headers":null}`,
			func(t *testing.T, s AppSettings) {
				if s.DefaultHeaders != nil {
					t.Errorf("DefaultHeaders = %#v, want nil", s.DefaultHeaders)
				}
			}},
		{"custom-themes", AppSettings{},
			`{"custom_themes":[{"id":"a","name":"A","palette":{"bg":"#0"},"syntax":{"key":"#1"}},null]}`,
			func(t *testing.T, s AppSettings) {
				if len(s.CustomThemes) != 2 {
					t.Fatalf("CustomThemes = %#v", s.CustomThemes)
				}
				if s.CustomThemes[0].Palette.Bg != "#0" || s.CustomThemes[0].Syntax.Key != "#1" {
					t.Errorf("CustomThemes[0] = %+v", s.CustomThemes[0])
				}
				if s.CustomThemes[1].ID != "" {
					t.Errorf("null element should be zero, got %+v", s.CustomThemes[1])
				}
			}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := c.seed
			if err := s.UnmarshalJSON([]byte(c.in)); err != nil {
				t.Fatalf("UnmarshalJSON(%s): %v", c.in, err)
			}
			c.check(t, s)
		})
	}
}

func TestAppSettings_PartialDecodePreservesUnmentionedFields(t *testing.T) {
	s := DefaultSettings()
	if err := s.UnmarshalJSON([]byte(`{"theme":"light","ui_text_size":20}`)); err != nil {
		t.Fatalf("UnmarshalJSON: %v", err)
	}
	if s.Theme != "light" || s.UITextSize != 20 {
		t.Errorf("mentioned fields not applied: %+v", s)
	}
	def := DefaultSettings()
	if s.UserAgent != def.UserAgent || s.MaxRedirects != def.MaxRedirects || !s.VerifySSL {
		t.Errorf("unmentioned fields were reset: %+v", s)
	}
}

func TestAppSettings_OmitemptyZeroFields(t *testing.T) {
	s := DefaultSettings()
	s.StackBreakpointDp = 0
	s.DefaultSidebarWidthPx = 0
	s.StickyMaxLines = 0
	data, err := s.MarshalJSON()
	if err != nil {
		t.Fatalf("MarshalJSON: %v", err)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	for _, k := range []string{"default_sidebar_width_px", "sticky_max_lines", "syntax_overrides", "theme_overrides", "custom_themes"} {
		if _, ok := m[k]; ok {
			t.Errorf("%s present in JSON despite zero value: %s", k, data)
		}
	}
	for _, k := range []string{"theme", "ui_text_size", "verify_ssl", "default_headers", "ui_scale"} {
		if _, ok := m[k]; !ok {
			t.Errorf("%s missing from JSON: %s", k, data)
		}
	}
	if _, ok := m["stack_breakpoint_dp"]; !ok {
		t.Errorf("stack_breakpoint_dp omitted at zero, so the settings UI's documented "+
			"\"0 = never stack\" choice cannot be saved: %s", data)
	}
}

func TestAppSettings_StackBreakpointZeroSurvivesRoundTrip(t *testing.T) {
	s := DefaultSettings()
	s.StackBreakpointDp = 0
	data, err := s.MarshalJSON()
	if err != nil {
		t.Fatalf("MarshalJSON: %v", err)
	}
	back := DefaultSettings()
	if err := back.UnmarshalJSON(data); err != nil {
		t.Fatalf("UnmarshalJSON: %v", err)
	}
	if back.StackBreakpointDp != 0 {
		t.Errorf("StackBreakpointDp = %d after round trip onto defaults, want 0", back.StackBreakpointDp)
	}
}

func TestAppSettings_AllTaggedFieldsAppearInJSON(t *testing.T) {
	s := fullAppSettings()
	data, err := s.MarshalJSON()
	if err != nil {
		t.Fatalf("MarshalJSON: %v", err)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	rt := reflect.TypeOf(s)
	for i := 0; i < rt.NumField(); i++ {
		tag := strings.Split(rt.Field(i).Tag.Get("json"), ",")[0]
		if tag == "" || tag == "-" {
			continue
		}
		if _, ok := m[tag]; !ok {
			t.Errorf("field %s (tag %q) missing from marshalled settings", rt.Field(i).Name, tag)
		}
	}
	if len(m) != rt.NumField() {
		t.Errorf("marshalled %d keys, struct has %d fields", len(m), rt.NumField())
	}
}

func TestThemeOverride_AllTaggedFieldsRoundTrip(t *testing.T) {
	types := []reflect.Type{
		reflect.TypeOf(ThemeColorOverride{}),
		reflect.TypeOf(ThemeSyntaxOverride{}),
	}
	for _, rt := range types {
		t.Run(rt.Name(), func(t *testing.T) {
			pv := reflect.New(rt)
			for i := 0; i < rt.NumField(); i++ {
				pv.Elem().Field(i).SetString("#" + rt.Field(i).Name)
			}
			data, err := pv.Interface().(json.Marshaler).MarshalJSON()
			if err != nil {
				t.Fatalf("MarshalJSON: %v", err)
			}
			var m map[string]string
			if err := json.Unmarshal(data, &m); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if len(m) != rt.NumField() {
				t.Errorf("%s marshalled %d keys, struct has %d fields", rt.Name(), len(m), rt.NumField())
			}
			back := reflect.New(rt)
			if err := back.Interface().(json.Unmarshaler).UnmarshalJSON(data); err != nil {
				t.Fatalf("UnmarshalJSON: %v", err)
			}
			if !reflect.DeepEqual(back.Elem().Interface(), pv.Elem().Interface()) {
				t.Errorf("%s round-trip mismatch", rt.Name())
			}
			for i := 0; i < rt.NumField(); i++ {
				tag := strings.Split(rt.Field(i).Tag.Get("json"), ",")[0]
				single := []byte(`{` + strconvQuote(tag) + `:"solo"}`)
				one := reflect.New(rt)
				if err := one.Interface().(json.Unmarshaler).UnmarshalJSON(single); err != nil {
					t.Fatalf("UnmarshalJSON(%s): %v", single, err)
				}
				if one.Elem().Field(i).String() != "solo" {
					t.Errorf("%s.%s not decoded from key %q", rt.Name(), rt.Field(i).Name, tag)
				}
			}
		})
	}
}

func strconvQuote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func TestCustomTheme_Omitempty(t *testing.T) {
	cases := []struct {
		in   CustomTheme
		want string
	}{
		{CustomTheme{}, `{"id":"","name":"","palette":{},"syntax":{}}`},
		{CustomTheme{ID: "a", Name: "A"}, `{"id":"a","name":"A","palette":{},"syntax":{}}`},
		{CustomTheme{ID: "a", Name: "A", BasedOn: "dark"}, `{"id":"a","name":"A","based_on":"dark","palette":{},"syntax":{}}`},
	}
	for _, c := range cases {
		data, err := c.in.MarshalJSON()
		if err != nil {
			t.Fatalf("MarshalJSON: %v", err)
		}
		if string(data) != c.want {
			t.Errorf("%+v marshalled to %s, want %s", c.in, data, c.want)
		}
	}
}

func TestDefaultSettings_IsStableAndIndependent(t *testing.T) {
	a := DefaultSettings()
	b := DefaultSettings()
	if !reflect.DeepEqual(a, b) {
		t.Fatal("DefaultSettings() is not deterministic")
	}
	a.Theme = "mutated"
	a.DefaultHeaders = append(a.DefaultHeaders, DefaultHeader{Key: "x"})
	if DefaultSettings().Theme != "dark" || DefaultSettings().DefaultHeaders != nil {
		t.Error("mutating a returned value affected later DefaultSettings() calls")
	}
}

func TestDefaultSettings_WithinSaneRanges(t *testing.T) {
	s := DefaultSettings()
	checks := []struct {
		name     string
		got      int
		min, max int
	}{
		{"UITextSize", s.UITextSize, 10, 28},
		{"BodyTextSize", s.BodyTextSize, 10, 28},
		{"MaxTabRows", s.MaxTabRows, 1, 10},
		{"MaxRedirects", s.MaxRedirects, 0, 50},
		{"JSONIndentSpaces", s.JSONIndentSpaces, 0, 8},
		{"PreviewMaxMB", s.PreviewMaxMB, 1, 500},
		{"LinkPreviewMaxMB", s.LinkPreviewMaxMB, 1, 1024},
		{"SyntaxHighlightMaxMB", s.SyntaxHighlightMaxMB, 1, 500},
		{"ResponseBodyPadding", s.ResponseBodyPadding, 0, 32},
		{"StackBreakpointDp", s.StackBreakpointDp, 400, 2000},
		{"DefaultSidebarWidthPx", s.DefaultSidebarWidthPx, 160, 1000},
		{"StickyMaxLines", s.StickyMaxLines, 1, 12},
		{"RequestTimeoutSec", s.RequestTimeoutSec, 0, 3600},
		{"ConnectTimeoutSec", s.ConnectTimeoutSec, 0, 600},
		{"TLSHandshakeTimeoutSec", s.TLSHandshakeTimeoutSec, 0, 600},
		{"IdleConnTimeoutSec", s.IdleConnTimeoutSec, 0, 3600},
		{"MaxConnsPerHost", s.MaxConnsPerHost, 0, 10000},
	}
	for _, c := range checks {
		if c.got < c.min || c.got > c.max {
			t.Errorf("%s = %d, outside accepted range [%d, %d]", c.name, c.got, c.min, c.max)
		}
	}
	if s.UIScale < 0.75 || s.UIScale > 2.0 {
		t.Errorf("UIScale = %v, outside [0.75, 2.0]", s.UIScale)
	}
	if s.DefaultSplitRatio < 0.2 || s.DefaultSplitRatio > 0.8 {
		t.Errorf("DefaultSplitRatio = %v, outside [0.2, 0.8]", s.DefaultSplitRatio)
	}
	if s.DefaultMethod != strings.ToUpper(s.DefaultMethod) {
		t.Errorf("DefaultMethod = %q, want upper case", s.DefaultMethod)
	}
}

func TestDefaultSettings_SurvivesJSONRoundTrip(t *testing.T) {
	s := DefaultSettings()
	data, err := s.MarshalJSON()
	if err != nil {
		t.Fatalf("MarshalJSON: %v", err)
	}
	var back AppSettings
	if err := back.UnmarshalJSON(data); err != nil {
		t.Fatalf("UnmarshalJSON: %v", err)
	}
	if !reflect.DeepEqual(back, s) {
		t.Errorf("round-trip changed defaults\n got  %+v\n want %+v", back, s)
	}
}

func TestThemeOverride_EachFieldMarshalsAlone(t *testing.T) {
	types := []reflect.Type{
		reflect.TypeOf(ThemeColorOverride{}),
		reflect.TypeOf(ThemeSyntaxOverride{}),
	}
	for _, rt := range types {
		t.Run(rt.Name(), func(t *testing.T) {
			for i := 0; i < rt.NumField(); i++ {
				tag := strings.Split(rt.Field(i).Tag.Get("json"), ",")[0]
				pv := reflect.New(rt)
				pv.Elem().Field(i).SetString("#solo")
				data, err := pv.Interface().(json.Marshaler).MarshalJSON()
				if err != nil {
					t.Fatalf("MarshalJSON: %v", err)
				}
				want := `{` + strconvQuote(tag) + `:"#solo"}`
				if string(data) != want {
					t.Errorf("%s.%s alone = %s, want %s", rt.Name(), rt.Field(i).Name, data, want)
				}
				back := reflect.New(rt)
				if err := back.Interface().(json.Unmarshaler).UnmarshalJSON(data); err != nil {
					t.Fatalf("UnmarshalJSON(%s): %v", data, err)
				}
				if !reflect.DeepEqual(back.Elem().Interface(), pv.Elem().Interface()) {
					t.Errorf("%s.%s solo round-trip mismatch", rt.Name(), rt.Field(i).Name)
				}
			}
		})
	}
}

func TestDefaultSettings_Values(t *testing.T) {
	s := DefaultSettings()
	checks := []struct {
		name string
		got  any
		want any
	}{
		{"Theme", s.Theme, "dark"},
		{"UITextSize", s.UITextSize, 14},
		{"BodyTextSize", s.BodyTextSize, 13},
		{"HideTabBar", s.HideTabBar, false},
		{"HideSidebar", s.HideSidebar, false},
		{"UIScale", s.UIScale, float32(1.0)},
		{"RequestTimeoutSec", s.RequestTimeoutSec, 0},
		{"ConnectTimeoutSec", s.ConnectTimeoutSec, 0},
		{"TLSHandshakeTimeoutSec", s.TLSHandshakeTimeoutSec, 0},
		{"IdleConnTimeoutSec", s.IdleConnTimeoutSec, 0},
		{"DefaultMethod", s.DefaultMethod, "GET"},
		{"FollowRedirects", s.FollowRedirects, true},
		{"MaxRedirects", s.MaxRedirects, 10},
		{"VerifySSL", s.VerifySSL, true},
		{"KeepAlive", s.KeepAlive, true},
		{"DisableHTTP2", s.DisableHTTP2, false},
		{"CookieJarEnabled", s.CookieJarEnabled, false},
		{"SendConnectionClose", s.SendConnectionClose, false},
		{"DefaultAcceptEncoding", s.DefaultAcceptEncoding, "gzip"},
		{"MaxConnsPerHost", s.MaxConnsPerHost, 0},
		{"Proxy", s.Proxy, ""},
		{"JSONIndentSpaces", s.JSONIndentSpaces, 2},
		{"WrapLinesDefault", s.WrapLinesDefault, false},
		{"PreviewMaxMB", s.PreviewMaxMB, 100},
		{"LinkPreviewMaxMB", s.LinkPreviewMaxMB, 100},
		{"SyntaxHighlightMaxMB", s.SyntaxHighlightMaxMB, 100},
		{"ResponseBodyPadding", s.ResponseBodyPadding, 4},
		{"DefaultSplitRatio", s.DefaultSplitRatio, float32(0.5)},
		{"AutoFormatJSON", s.AutoFormatJSON, true},
		{"AutoFormatJSONRequest", s.AutoFormatJSONRequest, false},
		{"StripJSONComments", s.StripJSONComments, true},
		{"TrimTrailingWhitespace", s.TrimTrailingWhitespace, false},
		{"BracketPairColorization", s.BracketPairColorization, true},
		{"StackBreakpointDp", s.StackBreakpointDp, 700},
		{"DefaultSidebarWidthPx", s.DefaultSidebarWidthPx, 250},
		{"RestoreTabsOnStartup", s.RestoreTabsOnStartup, true},
		{"TabAutoClose", s.TabAutoClose, "2w"},
		{"TabAutoCloseUnsaved", s.TabAutoCloseUnsaved, false},
	}
	for _, c := range checks {
		if c.got != c.want {
			t.Errorf("%s = %v, want %v", c.name, c.got, c.want)
		}
	}
	if s.UserAgent == "" {
		t.Error("UserAgent must not be empty")
	}
	if s.DefaultHeaders != nil {
		t.Errorf("DefaultHeaders = %v, want nil", s.DefaultHeaders)
	}
	if s.SyntaxOverrides != nil || s.ThemeOverrides != nil || s.CustomThemes != nil {
		t.Error("override maps and CustomThemes must be nil by default")
	}
}

func TestAppSettings_JSONRoundTrip(t *testing.T) {
	in := DefaultSettings()
	in.DefaultHeaders = []DefaultHeader{{Key: "X-Test", Value: "1"}}
	in.SyntaxOverrides = map[string]ThemeSyntaxOverride{
		"dark": {String: "#abcdef", Bracket0: "#fff"},
	}
	in.ThemeOverrides = map[string]ThemeColorOverride{
		"dark": {Bg: "#101010", Accent: "#22aaff"},
	}
	in.CustomThemes = []CustomTheme{{
		ID: "my", Name: "My", BasedOn: "dark",
		Palette: ThemeColorOverride{Bg: "#000"},
		Syntax:  ThemeSyntaxOverride{Key: "#0f0"},
	}}
	data, err := json.Marshal(in)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var out AppSettings
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if out.Theme != in.Theme || out.UITextSize != in.UITextSize {
		t.Errorf("basic fields differ after round-trip")
	}
	if len(out.DefaultHeaders) != 1 || out.DefaultHeaders[0].Key != "X-Test" {
		t.Errorf("DefaultHeaders lost: %+v", out.DefaultHeaders)
	}
	if out.SyntaxOverrides["dark"].String != "#abcdef" {
		t.Errorf("SyntaxOverrides lost: %+v", out.SyntaxOverrides)
	}
	if out.ThemeOverrides["dark"].Accent != "#22aaff" {
		t.Errorf("ThemeOverrides lost: %+v", out.ThemeOverrides)
	}
	if len(out.CustomThemes) != 1 || out.CustomThemes[0].ID != "my" {
		t.Errorf("CustomThemes lost: %+v", out.CustomThemes)
	}
}

func TestThemeOverrides_Omitempty(t *testing.T) {
	empty := ThemeColorOverride{}
	data, err := json.Marshal(empty)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if string(data) != "{}" {
		t.Errorf("empty ThemeColorOverride marshalled to %s, want {}", data)
	}
	emptySyntax := ThemeSyntaxOverride{}
	data, err = json.Marshal(emptySyntax)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if string(data) != "{}" {
		t.Errorf("empty ThemeSyntaxOverride marshalled to %s, want {}", data)
	}
}

func TestDefaultHeader_JSONRoundTrip(t *testing.T) {
	h := DefaultHeader{Key: "X-A", Value: "B"}
	data, err := json.Marshal(h)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if string(data) != `{"key":"X-A","value":"B"}` {
		t.Errorf("unexpected marshal: %s", data)
	}
	var out DefaultHeader
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if out != h {
		t.Errorf("round-trip mismatch")
	}
}
