package settings

import (
	"testing"

	"rete/internal/model"
)

func TestSanitize_ThemeFallback(t *testing.T) {
	s := model.AppSettings{Theme: "bogus"}
	out := Sanitize(s)
	if out.Theme != "dark" {
		t.Errorf("invalid theme should fall back to dark, got %q", out.Theme)
	}

	s.Theme = "light"
	out = Sanitize(s)
	if out.Theme != "light" {
		t.Errorf("valid theme should be kept, got %q", out.Theme)
	}

	s.Theme = "custom-x"
	s.CustomThemes = []model.CustomTheme{{ID: "custom-x", Name: "Custom"}}
	out = Sanitize(s)
	if out.Theme != "custom-x" {
		t.Errorf("custom theme should be kept, got %q", out.Theme)
	}
}

func TestSanitize_TextSizes(t *testing.T) {
	cases := []struct {
		ui, body         int
		wantUI, wantBody int
	}{
		{0, 0, 14, 13},
		{9, 9, 14, 13},
		{10, 10, 10, 10},
		{14, 13, 14, 13},
		{28, 28, 28, 28},
		{29, 99, 28, 28},
	}
	for _, c := range cases {
		out := Sanitize(model.AppSettings{Theme: "dark", UITextSize: c.ui, BodyTextSize: c.body})
		if out.UITextSize != c.wantUI {
			t.Errorf("UITextSize in=%d → %d, want %d", c.ui, out.UITextSize, c.wantUI)
		}
		if out.BodyTextSize != c.wantBody {
			t.Errorf("BodyTextSize in=%d → %d, want %d", c.body, out.BodyTextSize, c.wantBody)
		}
	}
}

func TestSanitize_UIScale(t *testing.T) {
	cases := []struct {
		in, want float32
	}{
		{0, 1.0},
		{-1, 1.0},
		{0.5, 0.75},
		{0.74, 0.75},
		{0.75, 0.75},
		{1.5, 1.5},
		{2.0, 2.0},
		{2.5, 2.0},
	}
	for _, c := range cases {
		out := Sanitize(model.AppSettings{Theme: "dark", UIScale: c.in})
		if out.UIScale != c.want {
			t.Errorf("UIScale %v → %v, want %v", c.in, out.UIScale, c.want)
		}
	}
}

func TestSanitize_Timeouts(t *testing.T) {
	out := Sanitize(model.AppSettings{Theme: "dark", RequestTimeoutSec: -5})
	if out.RequestTimeoutSec != 0 {
		t.Errorf("negative RequestTimeoutSec should be 0, got %d", out.RequestTimeoutSec)
	}
	out = Sanitize(model.AppSettings{Theme: "dark", RequestTimeoutSec: 9999})
	if out.RequestTimeoutSec != 3600 {
		t.Errorf("huge RequestTimeoutSec should clamp to 3600, got %d", out.RequestTimeoutSec)
	}
	out = Sanitize(model.AppSettings{Theme: "dark", ConnectTimeoutSec: -1})
	if out.ConnectTimeoutSec != 0 {
		t.Errorf("negative ConnectTimeoutSec should be 0, got %d", out.ConnectTimeoutSec)
	}
	out = Sanitize(model.AppSettings{Theme: "dark", ConnectTimeoutSec: 9999})
	if out.ConnectTimeoutSec != 600 {
		t.Errorf("huge ConnectTimeoutSec should clamp to 600, got %d", out.ConnectTimeoutSec)
	}
	out = Sanitize(model.AppSettings{Theme: "dark", TLSHandshakeTimeoutSec: -1})
	if out.TLSHandshakeTimeoutSec != 0 {
		t.Errorf("negative TLS should be 0, got %d", out.TLSHandshakeTimeoutSec)
	}
	out = Sanitize(model.AppSettings{Theme: "dark", TLSHandshakeTimeoutSec: 9999})
	if out.TLSHandshakeTimeoutSec != 600 {
		t.Errorf("huge TLS should clamp to 600, got %d", out.TLSHandshakeTimeoutSec)
	}
	out = Sanitize(model.AppSettings{Theme: "dark", IdleConnTimeoutSec: -1})
	if out.IdleConnTimeoutSec != 0 {
		t.Errorf("negative idle should be 0, got %d", out.IdleConnTimeoutSec)
	}
	out = Sanitize(model.AppSettings{Theme: "dark", IdleConnTimeoutSec: 9999})
	if out.IdleConnTimeoutSec != 3600 {
		t.Errorf("huge idle should clamp to 3600, got %d", out.IdleConnTimeoutSec)
	}
}

func TestSanitize_AcceptEncoding(t *testing.T) {
	valid := []string{"", "identity", "gzip", "deflate", "br", "gzip, deflate", "gzip, deflate, br"}
	for _, v := range valid {
		out := Sanitize(model.AppSettings{Theme: "dark", DefaultAcceptEncoding: v})
		if out.DefaultAcceptEncoding != v {
			t.Errorf("valid encoding %q changed to %q", v, out.DefaultAcceptEncoding)
		}
	}
	out := Sanitize(model.AppSettings{Theme: "dark", DefaultAcceptEncoding: "garbage"})
	if out.DefaultAcceptEncoding != "gzip" {
		t.Errorf("garbage encoding should default to gzip, got %q", out.DefaultAcceptEncoding)
	}
}

func TestSanitize_UserAgent(t *testing.T) {
	out := Sanitize(model.AppSettings{Theme: "dark", UserAgent: ""})
	if out.UserAgent == "" {
		t.Error("empty UserAgent should be replaced with default")
	}
	out = Sanitize(model.AppSettings{Theme: "dark", UserAgent: "MyAgent/1.0"})
	if out.UserAgent != "MyAgent/1.0" {
		t.Errorf("explicit UserAgent should be kept, got %q", out.UserAgent)
	}
}

func TestSanitize_Redirects(t *testing.T) {
	out := Sanitize(model.AppSettings{Theme: "dark", MaxRedirects: -1})
	if out.MaxRedirects != 0 {
		t.Errorf("negative MaxRedirects → 0, got %d", out.MaxRedirects)
	}
	out = Sanitize(model.AppSettings{Theme: "dark", MaxRedirects: 100})
	if out.MaxRedirects != 50 {
		t.Errorf("huge MaxRedirects → 50, got %d", out.MaxRedirects)
	}
}

func TestSanitize_JSONIndent(t *testing.T) {
	out := Sanitize(model.AppSettings{Theme: "dark", JSONIndentSpaces: -1})
	if out.JSONIndentSpaces != 2 {
		t.Errorf("negative JSONIndentSpaces → 2, got %d", out.JSONIndentSpaces)
	}
	out = Sanitize(model.AppSettings{Theme: "dark", JSONIndentSpaces: 16})
	if out.JSONIndentSpaces != 8 {
		t.Errorf("huge JSONIndentSpaces → 8, got %d", out.JSONIndentSpaces)
	}
}

func TestSanitize_PreviewMaxMB(t *testing.T) {
	out := Sanitize(model.AppSettings{Theme: "dark", PreviewMaxMB: 0})
	if out.PreviewMaxMB != 100 {
		t.Errorf("zero PreviewMaxMB → 100, got %d", out.PreviewMaxMB)
	}
	out = Sanitize(model.AppSettings{Theme: "dark", PreviewMaxMB: 9999})
	if out.PreviewMaxMB != 500 {
		t.Errorf("huge PreviewMaxMB → 500, got %d", out.PreviewMaxMB)
	}
}

func TestSanitize_LinkPreviewMaxMB(t *testing.T) {
	out := Sanitize(model.AppSettings{Theme: "dark", LinkPreviewMaxMB: 0})
	if out.LinkPreviewMaxMB != 100 {
		t.Errorf("zero LinkPreviewMaxMB → 100, got %d", out.LinkPreviewMaxMB)
	}
	out = Sanitize(model.AppSettings{Theme: "dark", LinkPreviewMaxMB: 5000})
	if out.LinkPreviewMaxMB != 1024 {
		t.Errorf("huge LinkPreviewMaxMB → 1024, got %d", out.LinkPreviewMaxMB)
	}
	out = Sanitize(model.AppSettings{Theme: "dark", LinkPreviewMaxMB: 7})
	if out.LinkPreviewMaxMB != 7 {
		t.Errorf("in-range LinkPreviewMaxMB must be kept, got %d", out.LinkPreviewMaxMB)
	}
}

func TestSanitize_ResponseBodyPadding(t *testing.T) {
	out := Sanitize(model.AppSettings{Theme: "dark", ResponseBodyPadding: -1})
	if out.ResponseBodyPadding != 0 {
		t.Errorf("negative ResponseBodyPadding → 0, got %d", out.ResponseBodyPadding)
	}
	out = Sanitize(model.AppSettings{Theme: "dark", ResponseBodyPadding: 100})
	if out.ResponseBodyPadding != 32 {
		t.Errorf("huge ResponseBodyPadding → 32, got %d", out.ResponseBodyPadding)
	}
}

func TestSanitize_DefaultMethod(t *testing.T) {
	for _, m := range Methods {
		out := Sanitize(model.AppSettings{Theme: "dark", DefaultMethod: m})
		if out.DefaultMethod != m {
			t.Errorf("valid method %q changed to %q", m, out.DefaultMethod)
		}
	}
	out := Sanitize(model.AppSettings{Theme: "dark", DefaultMethod: "FOO"})
	if out.DefaultMethod != "GET" {
		t.Errorf("invalid method → GET, got %q", out.DefaultMethod)
	}
	out = Sanitize(model.AppSettings{Theme: "dark", DefaultMethod: ""})
	if out.DefaultMethod != "GET" {
		t.Errorf("empty method → GET, got %q", out.DefaultMethod)
	}
}

func TestSanitize_DefaultSplitRatio(t *testing.T) {
	cases := []struct{ in, want float32 }{
		{0, 0.5},
		{0.1, 0.5},
		{0.19, 0.5},
		{0.2, 0.2},
		{0.5, 0.5},
		{0.8, 0.8},
		{0.9, 0.8},
	}
	for _, c := range cases {
		out := Sanitize(model.AppSettings{Theme: "dark", DefaultSplitRatio: c.in})
		if out.DefaultSplitRatio != c.want {
			t.Errorf("DefaultSplitRatio %v → %v, want %v", c.in, out.DefaultSplitRatio, c.want)
		}
	}
}

func TestSanitize_MaxConnsPerHost(t *testing.T) {
	out := Sanitize(model.AppSettings{Theme: "dark", MaxConnsPerHost: -1})
	if out.MaxConnsPerHost != 0 {
		t.Errorf("negative MaxConnsPerHost → 0, got %d", out.MaxConnsPerHost)
	}
	out = Sanitize(model.AppSettings{Theme: "dark", MaxConnsPerHost: 999999})
	if out.MaxConnsPerHost != 10000 {
		t.Errorf("huge MaxConnsPerHost → 10000, got %d", out.MaxConnsPerHost)
	}
}

func TestSanitize_StackBreakpointDp(t *testing.T) {
	out := Sanitize(model.AppSettings{Theme: "dark", StackBreakpointDp: -1})
	if out.StackBreakpointDp != 0 {
		t.Errorf("negative StackBreakpointDp → 0, got %d", out.StackBreakpointDp)
	}
	out = Sanitize(model.AppSettings{Theme: "dark", StackBreakpointDp: 300})
	if out.StackBreakpointDp != 400 {
		t.Errorf("StackBreakpointDp 300 → 400, got %d", out.StackBreakpointDp)
	}
	out = Sanitize(model.AppSettings{Theme: "dark", StackBreakpointDp: 9999})
	if out.StackBreakpointDp != 2000 {
		t.Errorf("huge StackBreakpointDp → 2000, got %d", out.StackBreakpointDp)
	}
	out = Sanitize(model.AppSettings{Theme: "dark", StackBreakpointDp: 0})
	if out.StackBreakpointDp != 0 {
		t.Errorf("zero StackBreakpointDp should stay 0, got %d", out.StackBreakpointDp)
	}
}

func TestSanitize_DefaultSidebarWidthPx(t *testing.T) {
	out := Sanitize(model.AppSettings{Theme: "dark", DefaultSidebarWidthPx: -1})
	if out.DefaultSidebarWidthPx != 0 {
		t.Errorf("negative DefaultSidebarWidthPx → 0, got %d", out.DefaultSidebarWidthPx)
	}
	out = Sanitize(model.AppSettings{Theme: "dark", DefaultSidebarWidthPx: 100})
	if out.DefaultSidebarWidthPx != 160 {
		t.Errorf("DefaultSidebarWidthPx 100 → 160, got %d", out.DefaultSidebarWidthPx)
	}
	out = Sanitize(model.AppSettings{Theme: "dark", DefaultSidebarWidthPx: 9999})
	if out.DefaultSidebarWidthPx != 1000 {
		t.Errorf("huge DefaultSidebarWidthPx → 1000, got %d", out.DefaultSidebarWidthPx)
	}
}

func TestSanitize_TabAutoClose(t *testing.T) {
	for in, want := range map[string]string{"": "2w", "nope": "2w", "off": "off", "3d": "3d"} {
		if got := Sanitize(model.AppSettings{Theme: "dark", TabAutoClose: in}).TabAutoClose; got != want {
			t.Errorf("%q -> %q, want %q", in, got, want)
		}
	}
}
