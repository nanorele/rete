package explorer

import (
	"fmt"
	"image"
	"image/color"
	"testing"

	"rete/internal/browser"
	"rete/internal/ui/theme"

	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/layout"
)

// useTheme switches the application palette for the duration of a test.
func useTheme(t *testing.T, p theme.Palette) {
	t.Helper()
	theme.Apply(p)
	t.Cleanup(func() { theme.Apply(theme.Dark) })
}

// auditedThemes is every built-in theme plus palettes built to be awkward:
// mid-tone surfaces, where neither light nor dark text is an obvious choice,
// and extreme ones.
func auditedThemes() []theme.Def {
	out := append([]theme.Def(nil), theme.Registry...)
	grey := func(v uint8) color.NRGBA { return color.NRGBA{R: v, G: v, B: v, A: 255} }
	blue := color.NRGBA{R: 30, G: 110, B: 200, A: 255}
	red := color.NRGBA{R: 200, G: 50, B: 50, A: 255}
	out = append(out,
		theme.Def{ID: "test-mid-dark", Name: "mid grey, dark side", Palette: theme.MakeTheme(grey(96), grey(235), blue, red, false)},
		theme.Def{ID: "test-mid-light", Name: "mid grey, light side", Palette: theme.MakeTheme(grey(150), grey(20), blue, red, true)},
		theme.Def{ID: "test-black", Name: "pure black", Palette: theme.MakeTheme(grey(0), grey(255), blue, red, false)},
		theme.Def{ID: "test-white", Name: "pure white", Palette: theme.MakeTheme(grey(255), grey(0), blue, red, true)},
		theme.Def{ID: "test-accent-like-bg", Name: "accent close to the background", Palette: theme.MakeTheme(color.NRGBA{R: 20, G: 40, B: 80, A: 255}, grey(230), color.NRGBA{R: 30, G: 60, B: 110, A: 255}, red, false)},
	)
	return out
}

// surfaces are the fills the section draws text on.
func surfaces() map[string]color.NRGBA {
	return map[string]color.NRGBA{
		"panel":            theme.BgDark,
		"content":          theme.Bg,
		"hovered row":      theme.BgHover,
		"field":            theme.BgField,
		"active hover tab": theme.BgSecondary,
		"selected row":     surface(theme.AccentDim, theme.BgDark),
		"active button":    surface(theme.AccentDim, theme.BgDark),
		"menu":             theme.BgMenu,
		"plain button":     theme.Border,
		"primary button":   surface(theme.BtnPrimary, theme.Bg),
		"hovered button":   theme.Mix(theme.Border, theme.Fg, 0.12),
		"pressed button":   theme.Mix(theme.Border, theme.Bg, 0.2),
		"disabled button":  theme.Mix(theme.Border, theme.Bg, 0.6),
		"close hover":      theme.Mix(theme.BgHover, theme.Fg, 0.14),
	}
}

func TestInksAreReadableOnEverySurfaceOfEveryTheme(t *testing.T) {
	for _, def := range auditedThemes() {
		t.Run(def.ID, func(t *testing.T) {
			useTheme(t, def.Palette)
			inks := map[string]struct {
				role ink
				fn   func(color.NRGBA) color.NRGBA
			}{
				"text":     {inkText, textOn},
				"muted":    {inkText, mutedOn},
				"disabled": {inkDisabled, disabledOn},
				"good":     {inkText, goodOn},
				"bad":      {inkText, badOn},
				"accent":   {inkText, accentOn},
			}
			for sn, bg := range surfaces() {
				for in, k := range inks {
					fg := k.fn(bg)
					if got := theme.ContrastRatio(fg, bg); got < k.role.min {
						t.Errorf("%s on %s: contrast %.2f < %.1f (fg %v, bg %v)", in, sn, got, k.role.min, fg, bg)
					}
				}
				for _, hex := range browser.ProfileColors {
					c := profileColor(hex)
					if got := theme.ContrastRatio(markOn(c, bg), bg); got < inkMark.min {
						t.Errorf("profile color %s as a marker on %s: contrast %.2f < %.1f", hex, sn, got, inkMark.min)
					}
					if got := theme.ContrastRatio(labelOn(c, bg), bg); got < inkText.min {
						t.Errorf("profile color %s as text on %s: contrast %.2f < %.1f", hex, sn, got, inkText.min)
					}
				}
			}
		})
	}
}

// Text is light on the dark surfaces of a dark theme and dark on the light
// surfaces of a light one, whatever the theme's own colours would give.
func TestTextGoesLightOnDarkAndDarkOnLight(t *testing.T) {
	for _, def := range auditedThemes() {
		t.Run(def.ID, func(t *testing.T) {
			useTheme(t, def.Palette)
			for sn, bg := range surfaces() {
				lum := theme.RelLuminance(bg)
				if lum > 0.18 && lum < 0.4 {
					// A mid-tone surface: either direction may be the
					// readable one.
					continue
				}
				for in, fn := range map[string]func(color.NRGBA) color.NRGBA{"text": textOn, "muted": mutedOn, "disabled": disabledOn} {
					fg := theme.RelLuminance(fn(bg))
					if lum <= 0.18 && fg <= lum {
						t.Errorf("%s on %s: dark text on a dark surface (text %.3f, surface %.3f)", in, sn, fg, lum)
					}
					if lum >= 0.4 && fg >= lum {
						t.Errorf("%s on %s: light text on a light surface (text %.3f, surface %.3f)", in, sn, fg, lum)
					}
				}
			}
		})
	}
}

// A colour the theme already makes readable is used as it is: correcting is
// for the cases a theme does not cover, not a second palette.
func TestReadableThemeColorsAreKept(t *testing.T) {
	useTheme(t, theme.Dark)
	if got := textOn(theme.Bg); got != withAlpha(theme.Fg) {
		t.Errorf("text on the content area = %v, want the theme foreground %v", got, theme.Fg)
	}
	if got := mutedOn(theme.BgDark); got != withAlpha(theme.FgMuted) {
		t.Errorf("secondary text on a panel = %v, want the theme's %v", got, theme.FgMuted)
	}
	blue := profileColor(browser.ProfileColors[0])
	if got := markOn(blue, theme.BgDark); got != blue {
		t.Errorf("a profile color that stands out was changed: %v -> %v", blue, got)
	}
	useTheme(t, theme.Light)
	if got := textOn(theme.Bg); got != withAlpha(theme.Fg) {
		t.Errorf("light theme: text on the content area = %v, want %v", got, theme.Fg)
	}
	// The yellow of the profile list is nearly invisible on a light panel;
	// it is darkened, not replaced by another hue.
	yellow := profileColor("#F5A623")
	got := markOn(yellow, theme.BgDark)
	if got == yellow {
		t.Fatalf("a profile color with contrast %.2f on a light panel was left alone", theme.ContrastRatio(yellow, theme.BgDark))
	}
	if !(got.R > got.G && got.G > got.B) {
		t.Errorf("the corrected yellow lost its hue: %v", got)
	}
}

func withAlpha(c color.NRGBA) color.NRGBA {
	c.A = 255
	return c
}

// TestLayoutUsesOnlyReadableColors lays the whole section out, in the states
// that change its fills, on every theme, and checks every colour that was
// actually handed out for text, icons and markers.
func TestLayoutUsesOnlyReadableColors(t *testing.T) {
	for _, def := range auditedThemes() {
		t.Run(def.ID, func(t *testing.T) {
			useTheme(t, def.Palette)
			var bad []string
			seen := map[string]bool{}
			total := 0
			inkAudit = func(role ink, fg, bg color.NRGBA) {
				total++
				if got := theme.ContrastRatio(fg, bg); got < role.min {
					msg := fmt.Sprintf("%s: contrast %.2f < %.1f (fg %v on %v)", role.name, got, role.min, fg, bg)
					if !seen[msg] {
						seen[msg] = true
						bad = append(bad, msg)
					}
				}
			}
			defer func() { inkAudit = nil }()

			rg := newRig(t)
			rg.frame()
			first := rg.s.SelectedID
			rg.s.addProfile()
			second := rg.s.SelectedID
			rg.s.profile(second).Data.Proxy = browser.Proxy{Enabled: true, Scheme: browser.ProxySOCKS5, Host: "proxy.example", Port: 1080}
			rg.s.profile(second).Data.Color = "#F5A623"
			rg.s.newTabFor(first, "https://example.com/")
			rg.s.newTabFor(second, "https://example.org/")
			rg.s.newTabFor(second, "")
			rg.s.Tabs[0].errText = "Chrome is not installed on this computer."
			rg.s.NetOpen = true
			rg.frame()

			// Pointer over a tab, its close button, a profile row and the
			// toolbar: the hovered fills.
			for _, p := range []f32.Point{{X: 60, Y: 18}, {X: 170, Y: 18}, {X: 300, Y: 50}, {X: 20, Y: 50}} {
				rg.r.Queue(pointer.Event{Kind: pointer.Move, Position: p, Source: pointer.Mouse})
				rg.frame()
			}
			// Every tab active in turn, with the menus open.
			for i := range rg.s.Tabs {
				rg.s.setActive(i)
				rg.s.profileMenu = true
				rg.s.ctxOpen, rg.s.ctxIdx, rg.s.ctxPos = true, i, image.Pt(40, 20)
				rg.frame()
				rg.s.CloseMenus()
				rg.frame()
			}
			// The proxy form with unsaved changes, an error and a check.
			rg.s.proxyOpen = true
			rg.s.HostEd.SetText("another.example")
			rg.frame()
			rg.s.proxyNote, rg.s.proxyNoteErr = "Enter the proxy host and port.", true
			rg.frame()
			rg.s.check = proxyCheck{text: "Proxy works: tunnel opened in 120ms."}
			rg.frame()
			rg.s.check = proxyCheck{text: "Proxy check failed.", failed: true}
			rg.frame()
			// The whole settings form, scrolled through, for an isolated
			// Firefox profile and for a Chromium one that is not isolated.
			for _, v := range []struct {
				engine browser.EngineKind
				open   bool
			}{{browser.EngineFirefox, false}, {browser.EngineChrome, true}} {
				p := rg.s.profile(second)
				p.Data.Engine, p.Data.Open = v.engine, v.open
				// With the proxy settings folded away and unfolded, and
				// with the list of engines open.
				for _, unfolded := range []bool{false, true} {
					rg.s.proxyOpen = unfolded
					for row := 0; row < 52; row += 3 {
						rg.s.FormList.Position = layout.Position{First: row}
						rg.frame()
					}
				}
				rg.s.FormList.Position = layout.Position{}
				rg.s.engineMenu = true
				rg.frame()
				rg.s.CloseMenus()
			}
			// No tabs, then no profiles.
			for len(rg.s.Tabs) > 0 {
				rg.s.closeTab(0)
			}
			rg.frame()
			rg.s.deleteProfile(first)
			rg.s.deleteProfile(second)
			rg.frame()

			if total < 300 {
				t.Errorf("only %d colours were audited: the layout is not going through the contrast layer", total)
			}
			for _, msg := range bad {
				t.Error(msg)
			}
		})
	}
}

// The placeholder of a text field is drawn translucent over the field. On a
// low-contrast theme that leaves it hard to read unless the field is given a
// stronger text colour.
func TestFieldPlaceholdersAreReadableOnEveryTheme(t *testing.T) {
	for _, def := range auditedThemes() {
		t.Run(def.ID, func(t *testing.T) {
			useTheme(t, def.Palette)
			th := newRig(t).host.Theme
			th.Fg = theme.Fg
			got := fieldTheme(th, theme.BgField)
			// Every built-in theme gets the contrast of text. A palette
			// with a mid-tone field cannot: a translucent colour over mid
			// grey tops out below it, and the floor applies.
			want := inkText.min
			if lum := theme.RelLuminance(theme.BgField); lum > 0.1 && lum < 0.4 {
				want = inkHint.min
			}
			if c := theme.ContrastRatio(hintOver(got.Fg, theme.BgField), theme.BgField); c < want {
				t.Errorf("placeholder contrast %.2f < %.1f", c, want)
			}
			if c := theme.ContrastRatio(got.Fg, theme.BgField); c < inkText.min {
				t.Errorf("field text contrast %.2f < %.1f", c, inkText.min)
			}
			plain := theme.ContrastRatio(hintOver(theme.Fg, theme.BgField), theme.BgField)
			if plain >= inkText.min && got != th {
				t.Errorf("the theme was replaced although its placeholder already has contrast %.2f", plain)
			}
			if th.Fg != theme.Fg {
				t.Errorf("the application theme itself was modified")
			}
		})
	}
}
