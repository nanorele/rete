package sidebar

import (
	"fmt"
	"image"
	"image/color"
	"strings"
	"testing"

	"rete/internal/ui/collections"
	"rete/internal/ui/environments"
	"rete/internal/ui/theme"
	"rete/internal/ui/widgets"

	"github.com/nanorele/gio/widget"
)

func TestSidebarMenuEntriesAllHaveIcons(t *testing.T) {
	rig := newSideRig(t, image.Pt(260, 700))
	root := rig.addCollection("c1")
	req := rig.addRequest(root, "r", "GET")
	host := rig.host
	for _, btn := range []**widget.Clickable{
		&host.ImportBtn, &host.ColsExpandAll, &host.ColsCollapseAll, &host.ColsAddSepBtn,
		&host.ImportEnvBtn, &host.EnvsAddSepBtn, &host.ImportScriptBtn, &host.ScriptsAddSepBtn,
	} {
		if *btn == nil {
			*btn = &widget.Clickable{}
		}
	}
	env := &environments.EnvironmentUI{}
	envSep := &environments.EnvironmentUI{IsSeparator: true}
	row := &ScriptRow{}
	rowSep := &ScriptRow{IsSeparator: true}
	sep := collections.NewSeparator("")

	flat := func(nodes []widgets.MenuNode) []widgets.MenuItem {
		out := make([]widgets.MenuItem, 0, len(nodes))
		for _, n := range nodes {
			out = append(out, n.Item)
		}
		return out
	}
	menus := map[string][]widgets.MenuItem{
		"collections header":  colsHeaderMenuItems(host),
		"environments header": envsHeaderMenuItems(host),
		"scripts header":      scriptsHeaderMenuItems(host),
		"collection root":     flat(nodeMenuItems(root)),
		"request":             flat(nodeMenuItems(req)),
		"collection sep":      flat(nodeMenuItems(sep.Data.Root)),
		"environment row":     envRowMenuItems(env),
		"environment sep":     envRowMenuItems(envSep),
		"script row":          scriptRowMenuItems(row),
		"script sep":          scriptRowMenuItems(rowSep),
	}
	separators := 0
	for name, items := range menus {
		for _, it := range items {
			if it.Separator {
				continue
			}
			if it.Icon == nil {
				t.Errorf("%s menu: entry %q has no icon while its neighbours do", name, it.Label)
			}
			if it.Click == nil {
				t.Errorf("%s menu: entry %q is not wired to a button", name, it.Label)
			}
			if strings.EqualFold(it.Label, "Add separator") {
				separators++
				if it.Icon != widgets.IconSeparator {
					t.Errorf("%s menu: %q must use the separator icon", name, it.Label)
				}
			}
		}
	}
	for name, items := range menus {
		for _, it := range items {
			if words := strings.Fields(it.Label); len(words) > 1 && words[1] != strings.ToLower(words[1]) && words[1] != strings.ToUpper(words[1]) {
				t.Errorf("%s menu: %q is not in the sentence case the other menus use", name, it.Label)
			}
		}
	}
	if separators != 6 {
		t.Errorf("expected the six \"add separator\" entries, found %d", separators)
	}
	if widgets.IconSeparator == nil {
		t.Fatal("widgets.IconSeparator is not initialised")
	}
	for name, want := range map[string]string{
		"collections header": "Add separator", "environments header": "Add separator", "scripts header": "Add separator",
		"environment row": "Add separator", "script row": "Add separator", "collection root": "Add separator",
	} {
		found := false
		for _, it := range menus[name] {
			found = found || it.Label == want
		}
		if !found {
			t.Errorf("%s menu: no entry labelled %q", name, want)
		}
	}
}

func TestSidebarRowsAreReadableOnEveryTheme(t *testing.T) {
	t.Cleanup(func() { theme.Apply(theme.Dark) })
	var fails []string
	for _, def := range theme.Registry {
		theme.Apply(theme.PaletteFor(def.ID, nil))
		check := func(what string, fg, bg color.NRGBA, min float32) {
			bg.A = 255
			if got := theme.ContrastRatio(fg, bg); got < min {
				fails = append(fails, fmt.Sprintf("%-20s %-52s %.2f < %.1f (%v on %v)", def.ID, what, got, min, fg, bg))
			}
		}
		states := []string{"plain", "selected+hover", "selected", "hover", "menu open"}
		for i, fill := range rowStateFills(theme.BgDark) {
			st := states[i]
			check("row name on "+st, theme.Fg, fill, theme.TextContrast)
			check("row icon on "+st, theme.FgMuted, fill, theme.IconContrast)
			check("section title and count on "+st, theme.FgHint, fill, theme.TextContrast)
			for _, m := range []string{"GET", "POST", "PUT", "DELETE", "HEAD", "PATCH", "OPTIONS", "QUERY", "WS"} {
				check("method "+m+" on "+st, theme.MethodColor(m), fill, theme.TextContrast)
			}
			over := theme.Composite(rowBtnHover, fill)
			check("hovered row button icon on "+st, theme.Fg, over, theme.IconContrast)
			check("active script icon on "+st, activeRowIconColor(), fill, theme.IconContrast)
		}
		for i, fill := range rowStateFills(theme.Bg) {
			check("active environment name on "+states[i], theme.Fg, fill, theme.TextContrast)
			check("active environment icon on "+states[i], theme.FgMuted, fill, theme.IconContrast)
		}
		ghost := ghostFill()
		check("drag ghost name", theme.Fg, ghost, theme.TextContrast)
		check("drag ghost method", theme.MethodColor("DELETE"), ghost, theme.TextContrast)
		check("drag ghost outline", dropLineColor(), ghost, theme.IconContrast)
		for name, bg := range map[string]color.NRGBA{"BgDark": theme.BgDark, "BgHover": theme.BgHover, "Bg": theme.Bg} {
			check("drop line on "+name, dropLineColor(), bg, theme.IconContrast)
		}
	}
	if len(fails) > 0 {
		t.Errorf("%d unreadable pairs:\n%s", len(fails), strings.Join(fails, "\n"))
	}
}

func TestConfirmedDeleteOfStaleNodeDoesNothing(t *testing.T) {
	rig := newSideRig(t, image.Pt(260, 700))
	root := rig.addCollection("Col")
	folder := rig.addFolder(root, "f")
	req := rig.addRequest(folder, "r", "GET")
	req.Request.URL = "https://example.test"
	other := rig.addRequest(root, "keep", "GET")

	var pending []func()
	rig.host.Confirm = func(_, _ string, do func()) { pending = append(pending, do) }
	var dirty []*collections.ParsedCollection
	rig.host.MarkCollectionDirty = func(c *collections.ParsedCollection) { dirty = append(dirty, c) }
	var deleted []string
	rig.host.DeleteCollection = func(id string) { deleted = append(deleted, id) }
	rig.frames(2)

	rig.click(&req.MenuBtn)
	rig.click(&req.DelBtn)
	if len(pending) != 1 {
		t.Fatalf("deleting a request with a URL must ask first, got %d prompts", len(pending))
	}

	deleteNode(rig.host, root)
	if len(*rig.host.Collections) != 0 || len(deleted) != 1 {
		t.Fatalf("setup: the collection must be gone (collections %d, deleted %v)", len(*rig.host.Collections), deleted)
	}
	dirty = nil

	pending[0]()
	if len(dirty) != 0 {
		t.Errorf("confirming the delete of a request whose collection is already gone saved that collection again (%d writes): it would come back on the next start", len(dirty))
	}
	if len(folder.Children) != 1 || folder.Children[0] != req {
		t.Errorf("a stale delete must not touch the detached tree, folder children = %d", len(folder.Children))
	}
	_ = other
}

func TestConfirmedDeleteOfStaleEnvironmentDoesNothing(t *testing.T) {
	rig := newSideRig(t, image.Pt(260, 700))
	env := rig.addEnv("e1", "prod")
	stale := &environments.EnvironmentUI{Data: env.Data}
	*rig.host.ActiveEnvID = "e1"
	*rig.host.ActiveEnvDirty = false

	deleteEnvironment(rig.host, stale)

	if got := *rig.host.ActiveEnvID; got != "e1" {
		t.Errorf("deleting an environment row that is no longer in the list deactivated the live one: ActiveEnvID=%q", got)
	}
	if len(*rig.host.Environments) != 1 {
		t.Errorf("environments = %d, want 1", len(*rig.host.Environments))
	}
}
