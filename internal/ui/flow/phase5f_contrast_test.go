package flow

import (
	"fmt"
	"image/color"
	"sort"
	"strings"
	"testing"

	"rete/internal/ui/theme"
)

type flowPair struct {
	group string
	what  string
	fg    color.NRGBA
	bg    color.NRGBA
	min   float32
}

var allKinds = []NodeKind{KindStart, KindRequest, KindWSRequest, KindWSSend, KindGQLRequest, KindCondition, KindLoop, KindDelay, KindSetVar, KindNote}

func stateName(st int) string {
	return [...]string{"idle", "running", "ok", "failed"}[st]
}

func flowPairs() []flowPair {
	const text, mark = theme.TextContrast, theme.IconContrast
	var out []flowPair
	add := func(group, what string, fg, bg color.NRGBA, min float32) {
		out = append(out, flowPair{group, what, fg, bg, min})
	}
	canvas, card := canvasFill(), cardFill()

	for st := StIdle; st <= StFail; st++ {
		for _, sel := range []bool{false, true} {
			name := stateName(st)
			if sel {
				name += "+selected"
			}
			add("arrow", "arrow "+name+" on canvas", edgeStroke(st, sel), canvas, mark)
			if st != StIdle || sel {
				add("node outline", "outline "+name+" on canvas", nodeOutline(st, sel), canvas, mark)
				add("node outline", "outline "+name+" on card", nodeOutline(st, sel), card, mark)
			}
		}
		add("node info", "info text "+stateName(st)+" on canvas", infoText(st), canvas, text)
	}

	for _, k := range allKinds {
		add("kind stripe", k.Title()+" stripe on card", kindStripe(k), card, mark)
		add("kind icon", k.Title()+" palette icon", kindIcon(k), theme.BgPopup, mark)
		add("kind icon", k.Title()+" palette icon hovered", kindIcon(k), theme.BgHover, mark)
		add("kind title", k.Title()+" panel title", kindTitle(k), theme.Bg, text)
	}
	add("kind icon", "condition free slot on canvas", kindSlot(KindCondition), canvas, mark)
	add("loop labels", "iteration start label", loopText(), loopFill(), text)
	add("loop labels", "iteration end label", loopText(), loopFootFill(), text)

	for _, bg := range []struct {
		name string
		col  color.NRGBA
	}{{"card", card}, {"panel", theme.Bg}} {
		add("warning", "warning mark on "+bg.name, warnMark(bg.col), bg.col, mark)
		add("warning", "exclamation inside the mark on "+bg.name, bg.col, warnMark(bg.col), mark)
	}
	add("warning", "warning text on panel", warnText(theme.Bg), theme.Bg, text)
	add("warning", "warning text in tooltip", warnText(theme.BgMenu), theme.BgMenu, text)

	for _, bg := range []struct {
		name string
		col  color.NRGBA
	}{{"canvas", canvas}, {"card", card}, {"loop body", loopFill()}, {"panel", theme.Bg}, {"hovered row", theme.BgHover}, {"palette button", theme.BgPopup}} {
		add("accent mark", "accent mark on "+bg.name, accentMark(), bg.col, mark)
	}
	add("focus", "focused field border on field", focusBorder(), theme.BgField, mark)
	add("focus", "focused field border on panel", focusBorder(), theme.Bg, mark)

	for _, c := range []struct {
		name string
		code int
		ok   bool
	}{{"2xx", 200, true}, {"3xx", 302, true}, {"failed", 500, false}} {
		for i, bg := range entryFills() {
			add("history status", fmt.Sprintf("%s status text on entry fill %d", c.name, i), statusCodeColor(c.code, c.ok), bg, text)
		}
	}
	for _, c := range []struct {
		name string
		st   runState
	}{{"running", runState{}}, {"ok", runState{done: true}}, {"failed", runState{done: true, failed: true}}, {"stopped", runState{done: true, stopped: true}}} {
		for i, bg := range panelRowFills() {
			add("run dot", fmt.Sprintf("%s run dot on row fill %d", c.name, i), runDot(c.st), bg, mark)
		}
	}
	add("block delete", "block delete icon on its hover fill", blockDeleteIcon(), blockDeleteFill(), mark)

	for _, b := range []struct {
		name   string
		bg, fg color.NRGBA
	}{
		{"primary", theme.BtnPrimary, theme.BtnPrimaryFg},
		{"stop", theme.Danger, theme.DangerFg},
		{"secondary", theme.BgSecondary, theme.Fg},
		{"secondary muted", theme.BgSecondary, theme.FgMuted},
	} {
		add("icon buttons", b.name+" icon button", b.fg, b.bg, mark)
		add("icon buttons", b.name+" icon button hovered", b.fg, hoverFill(b.bg), mark)
	}

	for _, c := range []struct {
		name            string
		active, hovered bool
	}{{"active", true, false}, {"active hovered", true, true}, {"idle", false, false}, {"hovered", false, true}} {
		bg, fg := chipColors(c.active, c.hovered)
		add("chips", c.name+" chip text", fg, theme.Composite(bg, theme.Bg), text)
	}
	idleChip, _ := chipColors(false, false)
	hoverChip, _ := chipColors(false, true)
	activeChip, _ := chipColors(true, false)
	add("chip state", "active chip mark against an idle chip", chipStateMark(), idleChip, mark)
	add("chip state", "active chip mark against a hovered chip", chipStateMark(), hoverChip, mark)
	add("chip state", "active chip mark against the panel", chipStateMark(), theme.Bg, mark)
	if ring := chipStateMark(); ring != activeChip {
		add("chip state", "active chip ring on its own fill", ring, activeChip, mark)
	}

	add("theme text", "card title", theme.Fg, card, text)
	add("theme text", "card summary", theme.FgMuted, card, text)
	add("theme text", "loop title", theme.Fg, theme.BgPopup, text)
	add("theme text", "arrow condition pill", theme.Fg, theme.BgPopup, text)
	add("theme text", "canvas body hint", theme.FgDim, theme.BgField, text)
	add("theme text", "view badge", theme.FgMuted, theme.BgPopup, text)
	add("theme text", "section label", theme.FgMuted, theme.Bg, text)
	add("theme text", "panel hint", theme.FgDim, theme.Bg, text)
	add("theme text", "history body", theme.FgMuted, theme.BgDark, text)
	add("theme text", "idle port ring", theme.FgMuted, canvas, mark)
	return out
}

func flowContrastFailures(id string) []string {
	type worst struct {
		ratio, min float32
		what       string
		n          int
	}
	groups := map[string]*worst{}
	for _, p := range flowPairs() {
		bg := p.bg
		bg.A = 255
		got := theme.ContrastRatio(p.fg, bg)
		if got >= p.min {
			continue
		}
		w := groups[p.group]
		if w == nil {
			w = &worst{ratio: got, min: p.min, what: p.what}
			groups[p.group] = w
		}
		w.n++
		if got < w.ratio {
			w.ratio, w.min, w.what = got, p.min, p.what
		}
	}
	names := make([]string, 0, len(groups))
	for g := range groups {
		names = append(names, g)
	}
	sort.Strings(names)
	var out []string
	for _, g := range names {
		w := groups[g]
		out = append(out, fmt.Sprintf("%-20s %-15s %2d pairs, worst %.2f < %.1f  %s", id, g, w.n, w.ratio, w.min, w.what))
	}
	return out
}

func TestF5FlowContrastOnEveryTheme(t *testing.T) {
	t.Cleanup(func() { theme.Apply(theme.Dark) })
	var all []string
	for _, def := range theme.Registry {
		theme.Apply(theme.PaletteFor(def.ID, nil))
		all = append(all, flowContrastFailures(def.ID)...)
	}
	if len(all) > 0 {
		t.Errorf("%d contrast failures (theme, group, failing pairs, worst pair):\n%s", len(all), strings.Join(all, "\n"))
	}
}
