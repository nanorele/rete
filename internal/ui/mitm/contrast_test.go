package mitm

import (
	"image/color"
	"testing"

	"rete/internal/ui/theme"
)

func TestP5M3_TextAndMarksStayReadableOnEveryTheme(t *testing.T) {
	t.Cleanup(func() { theme.Apply(theme.Dark) })
	for _, def := range theme.Registry {
		theme.Apply(def.Palette)
		check := func(what string, fg, bg color.NRGBA, min float32) {
			t.Helper()
			bg.A = 255
			if got := theme.ContrastRatio(fg, bg); got < min {
				t.Errorf("%s: %s has contrast %.2f < %.1f (fg %v on %v)", def.ID, what, got, min, fg, bg)
			}
		}

		type rowState struct {
			name      string
			highlight string
			sel, hov  bool
		}
		states := []rowState{{name: "plain"}, {name: "hovered", hov: true}, {name: "selected", sel: true}}
		for _, k := range annotateColorKeys() {
			if k != "" {
				states = append(states, rowState{name: "highlight " + k, highlight: k})
			}
		}
		flows := []*Flow{
			{Error: "x"}, {}, {StatusCode: 101}, {StatusCode: 200}, {StatusCode: 302}, {StatusCode: 404}, {StatusCode: 503},
		}
		for _, st := range states {
			bg := rowFill(st.highlight, st.sel, st.hov)
			row := "history row (" + st.name + "): "
			check(row+"muted cell", readable(theme.FgMuted, bg), bg, minTextContrast)
			check(row+"host", readable(theme.Fg, bg), bg, minTextContrast)
			check(row+"src rev", readable(theme.Accent, bg), bg, minTextContrast)
			for _, m := range []string{"GET", "POST", "PUT", "DELETE", "HEAD", "PATCH", "OPTIONS", "QUERY", "CONNECT"} {
				check(row+"method "+m, readable(theme.MethodColor(m), bg), bg, minTextContrast)
			}
			for _, f := range flows {
				txt, col := statusTone(f)
				check(row+"status "+txt, readable(col, bg), bg, minTextContrast)
			}
			check(row+"menu button", rowMoreIcon(theme.FgMuted, bg, false), bg, minMarkContrast)
			check(row+"menu button hovered", rowMoreIcon(theme.Fg, bg, true), theme.Composite(rowBtnHover, bg), minMarkContrast)
			if st.highlight == "" {
				for _, toServer := range []bool{true, false} {
					_, col := wsDirTone(toServer)
					check("websocket row ("+st.name+"): direction", readable(col, bg), bg, minTextContrast)
				}
			}
		}

		check("active tab label on the inspector", tabAccent(), theme.Bg, minTextContrast)
		check("active tab label in the sidebar", tabAccent(), theme.BgDark, minTextContrast)
		check("active view-mode chip", chipAccent(), selectedFill(), minTextContrast)
		check("header name in the inspector", onPane(theme.Accent), theme.Bg, minTextContrast)
		check("held message title", onPane(theme.Accent), theme.Bg, minTextContrast)
		check("body error", onField(theme.Danger), theme.BgField, minTextContrast)
		check("error status strip", onBar(theme.Danger), theme.BgDark, minTextContrast)
		check("status strip", theme.FgMuted, theme.BgDark, minTextContrast)
		check("hovered target domain", onBar(theme.Accent), theme.BgDark, minTextContrast)
		check("scope include", onBar(theme.MethodGet), theme.BgDark, minTextContrast)
		check("scope exclude", onBar(theme.Danger), theme.BgDark, minTextContrast)
		for name, c := range map[string]color.NRGBA{"error": theme.Danger, "success": theme.MethodGet, "neutral": theme.FgMuted} {
			check("sidebar form banner ("+name+")", onGroup(c), groupBg(), minTextContrast)
		}
		check("section counter text", badgeFg(), theme.Accent, minTextContrast)
		check("checked rule box tick", checkMark(), theme.Accent, minMarkContrast)
		check("unchecked rule box outline against its fill", checkBorder(), theme.BgField, minMarkContrast)
		check("unchecked rule box outline against the sidebar", checkBorder(), bodyBg(), minMarkContrast)

		buttons := []struct {
			name   string
			fg, bg color.NRGBA
		}{
			{"neutral button", theme.Fg, theme.Border},
			{"Remove CA", theme.Danger, theme.Border},
			{"primary button", theme.BtnPrimaryFg, theme.BtnPrimary},
			{"Stop / Drop / Clear", theme.DangerFg, theme.Cancel},
		}
		for _, b := range buttons {
			for i, fill := range btnFills(b.bg) {
				state := [...]string{"idle", "hovered", "pressed"}[i]
				check(b.name+" ("+state+")", readable(b.fg, fill), fill, minTextContrast)
			}
		}
	}
}

func TestP5M3_ReadableKeepsColoursThatAlreadyWork(t *testing.T) {
	t.Cleanup(func() { theme.Apply(theme.Dark) })
	theme.Apply(theme.Dark)
	bg := rowFill("", false, false)
	for name, c := range map[string]color.NRGBA{"foreground": theme.Fg, "muted": theme.FgMuted, "GET": theme.MethodGet, "POST": theme.MethodPost} {
		if got := readable(c, bg); got != c {
			t.Errorf("%s already reads on a plain row but was changed: %v -> %v", name, c, got)
		}
	}
	if got := readable(theme.Fg, theme.Border); got != theme.Fg {
		t.Errorf("the label of a neutral button was changed: %v -> %v", theme.Fg, got)
	}
	if got := onPane(theme.Accent); !(got.B > got.G && got.G > got.R) {
		t.Errorf("the corrected accent lost its hue: %v", got)
	}
}
