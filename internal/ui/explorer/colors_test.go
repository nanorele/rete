package explorer

import (
	"image/color"
	"testing"

	"rete/internal/browser/profile"
	"rete/internal/ui/theme"
)

func useTheme(t *testing.T, p theme.Palette) {
	t.Helper()
	theme.Apply(p)
	t.Cleanup(func() { theme.Apply(theme.Dark) })
}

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
				for _, hex := range profile.Colors {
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

func TestTextGoesLightOnDarkAndDarkOnLight(t *testing.T) {
	for _, def := range auditedThemes() {
		t.Run(def.ID, func(t *testing.T) {
			useTheme(t, def.Palette)
			for sn, bg := range surfaces() {
				lum := theme.RelLuminance(bg)
				if lum > 0.18 && lum < 0.4 {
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

func TestReadableThemeColorsAreKept(t *testing.T) {
	useTheme(t, theme.Dark)
	if got := textOn(theme.Bg); got != withAlpha(theme.Fg) {
		t.Errorf("text on the content area = %v, want the theme foreground %v", got, theme.Fg)
	}
	if got := mutedOn(theme.BgDark); got != withAlpha(theme.FgMuted) {
		t.Errorf("secondary text on a panel = %v, want the theme's %v", got, theme.FgMuted)
	}
	blue := profileColor(profile.Colors[0])
	if got := markOn(blue, theme.BgDark); got != blue {
		t.Errorf("a profile color that stands out was changed: %v -> %v", blue, got)
	}
	useTheme(t, theme.Light)
	if got := textOn(theme.Bg); got != withAlpha(theme.Fg) {
		t.Errorf("light theme: text on the content area = %v, want %v", got, theme.Fg)
	}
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

func TestFieldPlaceholdersAreReadableOnEveryTheme(t *testing.T) {
	for _, def := range auditedThemes() {
		t.Run(def.ID, func(t *testing.T) {
			useTheme(t, def.Palette)
			th := newRig(t).host.Theme
			th.Fg = theme.Fg
			got := fieldTheme(th, theme.BgField)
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
