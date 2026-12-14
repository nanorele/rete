package sidebar

import (
	"image"
	"strings"
	"testing"

	"rete/internal/persist"
	"rete/internal/ui/collections"
	"rete/internal/ui/environments"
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

func flatLabels(nodes []widgets.MenuNode) []string {
	out := make([]string, 0, len(nodes))
	for _, n := range nodes {
		if n.Item.Separator {
			out = append(out, "---")
			continue
		}
		out = append(out, n.Item.Label)
	}
	return out
}

func TestRootMenuHasExportTreeAndSeparator(t *testing.T) {
	rig := newSideRig(t, image.Pt(260, 700))
	root := rig.addCollection("c1")
	req := rig.addRequest(root, "r", "GET")

	labels := flatLabels(nodeMenuItems(root))
	want := []string{"Add request", "Add folder", "Rename", "Duplicate", "Export", "---", "Add separator", "---", "Delete"}
	if strings.Join(labels, ",") != strings.Join(want, ",") {
		t.Fatalf("root menu = %v, want %v", labels, want)
	}
	var export widgets.MenuNode
	for _, n := range nodeMenuItems(root) {
		if n.Item.Label == "Export" {
			export = n
		}
	}
	if len(export.Children) != 1 || export.Children[0].Item.Label != "Postman" {
		t.Fatalf("Export submenu = %+v", export.Children)
	}
	versions := flatLabels(export.Children[0].Children)
	if strings.Join(versions, ",") != "v2.0,v2.1" {
		t.Fatalf("versions = %v", versions)
	}
	if export.Children[0].Children[1].Item.Click != &root.ExportVerBtn[1] {
		t.Error("v2.1 entry must be wired to ExportVerBtn[1]")
	}

	reqLabels := flatLabels(nodeMenuItems(req))
	for _, l := range reqLabels {
		if l == "Export" || l == "Add separator" {
			t.Errorf("request menu must not offer %q: %v", l, reqLabels)
		}
	}

	sep := collections.NewSeparator("")
	if got := flatLabels(nodeMenuItems(sep.Data.Root)); strings.Join(got, ",") != "Delete" {
		t.Errorf("separator menu = %v", got)
	}
}

func TestSeparatorsFromHeaderAndRowMenus(t *testing.T) {
	rig := newSideRig(t, image.Pt(260, 700))
	*rig.host.EnvsExpanded = true
	*rig.host.ScriptsExpanded = true
	a := rig.addCollection("a")
	b := rig.addCollection("b")
	envA := rig.addEnv("e1", "Dev")
	rig.addEnv("e2", "Prod")
	var scriptSeps []string
	rig.host.AddScriptSep = func(afterID string) { scriptSeps = append(scriptSeps, afterID) }
	s1 := rig.addScript("s1", "Smoke")
	rig.addScript("s2", "Load")
	rig.frames(2)

	rig.click(rig.host.ColsAddSepBtn)
	cols := *rig.host.Collections
	if len(cols) != 3 || !cols[2].Data.IsSeparator() {
		t.Fatalf("header menu must append a collection separator: %d", len(cols))
	}
	if !persist.IsSeparatorID(cols[2].Data.ID) {
		t.Errorf("separator id = %q", cols[2].Data.ID)
	}
	if countCollections(cols) != 2 {
		t.Errorf("countCollections = %d", countCollections(cols))
	}
	sepNode := cols[2].Data.Root
	found := false
	for _, n := range *rig.host.VisibleCols {
		if n == sepNode {
			found = true
		}
	}
	if !found {
		t.Error("separator must appear in the visible rows")
	}

	a.MenuOpen = true
	rig.click(&a.SepBtn)
	cols = *rig.host.Collections
	if len(cols) != 4 || !cols[1].Data.IsSeparator() || cols[2].Data != b.Collection {
		t.Fatalf("row menu must insert a separator right after the collection: %v", cols)
	}
	if a.MenuOpen {
		t.Error("adding a separator must close the menu")
	}

	rig.click(rig.host.EnvsAddSepBtn)
	envs := *rig.host.Environments
	if len(envs) != 3 || !envs[2].IsSeparator {
		t.Fatalf("header menu must append an environment separator: %d", len(envs))
	}
	envA.MenuOpen = true
	rig.click(&envA.SepBtn)
	envs = *rig.host.Environments
	if len(envs) != 4 || !envs[1].IsSeparator || envs[2].Data.ID != "e2" {
		t.Fatalf("row menu must insert an environment separator after the row: %d", len(envs))
	}
	if countEnvironments(envs) != 2 {
		t.Errorf("countEnvironments = %d", countEnvironments(envs))
	}

	rig.click(rig.host.ScriptsAddSepBtn)
	s1.MenuOpen = true
	rig.click(&s1.SepBtn)
	if strings.Join(scriptSeps, "|") != "|s1" {
		t.Errorf("script separator requests = %q", scriptSeps)
	}
	if s1.MenuOpen {
		t.Error("adding a script separator must close the menu")
	}
}
