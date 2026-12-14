package workspace

import (
	"image/color"
	"testing"

	"rete/internal/ui/theme"
	"rete/internal/ui/widgets"
	"rete/pkg/ws"
)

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
