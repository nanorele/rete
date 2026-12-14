package sidebar

import (
	"image"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"rete/internal/model"
	"rete/internal/persist"
	"rete/internal/ui/collections"
	"rete/internal/ui/environments"

	"github.com/nanorele/gio/io/pointer"
)

func TestNewCollectionStartsInRenameMode(t *testing.T) {
	rig := newSideRig(t, image.Pt(260, 900))
	rig.addCollection("Existing")
	rig.frames(2)
	addNewCollection(rig.host)
	cols := *rig.host.Collections
	root := cols[len(cols)-1].Data.Root
	if !root.IsRenaming || *rig.host.RenamingNode != root {
		t.Fatal("a new collection must open in rename mode like new requests and folders do")
	}
}

func TestClickableRowsShowHandCursor(t *testing.T) {
	rig := newSideRig(t, image.Pt(260, 800))
	*rig.host.EnvsExpanded = true
	*rig.host.ScriptsExpanded = true
	root := rig.addCollection("Col")
	fld := rig.addFolder(root, "Folder")
	req := rig.addRequest(root, "request", "GET")
	rig.addScript("s1", "One")
	rig.addEnv("e1", "Dev")
	rig.frames(3)
	for _, tc := range []struct {
		name string
		y    float32
	}{
		{"collection row", nodeY(rig, root)},
		{"folder row", nodeY(rig, fld)},
		{"request row", nodeY(rig, req)},
		{"script row", float32(rig.scriptRowY(0))},
		{"environment row", float32(rig.envRowY(0))},
	} {
		rig.moveTo(100, tc.y)
		if c := rig.r.Cursor(); c != pointer.CursorPointer {
			t.Errorf("%s: cursor %v, want the hand like pinned rows and headers", tc.name, c)
		}
	}
	rig.moveTo(260-19, nodeY(rig, req))
	if c := rig.r.Cursor(); !req.MenuBtn.Hovered() || c != pointer.CursorPointer {
		t.Errorf("row \"...\" button: hovered=%v cursor %v, want the hand", req.MenuBtn.Hovered(), c)
	}
	rig.moveTo(260-19, float32(rig.envRowY(0)))
	if c := rig.r.Cursor(); c != pointer.CursorPointer {
		t.Errorf("environment row \"...\" button: cursor %v, want the hand", c)
	}

	addCollectionSeparator(rig.host, nil)
	rig.rebuildVisible()
	rig.frames(3)
	vis := *rig.host.VisibleCols
	sep := vis[len(vis)-1]
	if !sep.IsSeparator {
		t.Fatal("setup: the last visible node is not the separator")
	}
	rig.moveTo(100, nodeY(rig, sep))
	if c := rig.r.Cursor(); c != pointer.CursorDefault {
		t.Errorf("separator row: cursor %v, a separator is not clickable and must keep the arrow", c)
	}
}

func TestDeletingAnEnvironmentWithVariablesAsks(t *testing.T) {
	rig := newSideRig(t, image.Pt(260, 900))
	empty := rig.addEnv("e1", "Empty")
	full := rig.addEnv("e2", "Full")
	full.Data.Vars = append(full.Data.Vars, model.EnvVar{Key: "host", Value: "x"})
	*rig.host.EnvsExpanded = true
	var ask askProbe
	ask.install(rig)
	rig.frames(2)
	if _, _, need := envDeletePrompt(empty); need {
		t.Fatal("an environment without variables has nothing to lose")
	}
	title, detail, need := envDeletePrompt(full)
	if !need || !strings.Contains(title, "Full") || !strings.Contains(detail, "1 variable") {
		t.Fatalf("prompt for a filled environment: need=%v title=%q detail=%q", need, title, detail)
	}
	full.MenuOpen = true
	rig.frames(1)
	rig.click(&full.DelBtn)
	rig.frames(2)
	if len(ask.do) != 1 || len(*rig.host.Environments) != 2 {
		t.Fatalf("deleting a filled environment: asked=%d environments=%d", len(ask.do), len(*rig.host.Environments))
	}
	ask.do[0]()
	if len(*rig.host.Environments) != 1 {
		t.Fatal("confirming did not delete the environment")
	}
}

func TestNewEnvironmentFollowsTheSelectOnEditSetting(t *testing.T) {
	rig := newSideRig(t, image.Pt(260, 900))
	first := rig.addEnv("e1", "First")
	*rig.host.ActiveEnvID = first.Data.ID
	rig.host.Settings = &model.AppSettings{SelectEnvOnEdit: true}
	addNewEnvironment(rig.host)
	envs := *rig.host.Environments
	created := envs[len(envs)-1]
	if *rig.host.EditingEnv != created {
		t.Fatal("setup: the new environment must open in the editor")
	}
	if *rig.host.ActiveEnvID != created.Data.ID {
		t.Fatal("with \"select environment on edit\" on, the + button opened the editor without selecting the new environment (opening any other environment does select it)")
	}

	rig.host.Settings.SelectEnvOnEdit = false
	*rig.host.EditingEnv = nil
	addNewEnvironment(rig.host)
	if *rig.host.ActiveEnvID != created.Data.ID {
		t.Fatal("with the setting off, + must keep the active environment")
	}
}

func TestFirstEnvironmentBecomesActiveHoweverItIsCreated(t *testing.T) {
	rig := newSideRig(t, image.Pt(260, 900))
	rig.host.Settings = &model.AppSettings{SelectEnvOnEdit: false}
	addNewEnvironment(rig.host)
	envs := *rig.host.Environments
	if *rig.host.ActiveEnvID != envs[0].Data.ID {
		t.Fatal("the only environment must become active when nothing is selected (an imported one already does)")
	}
	*rig.host.ActiveEnvID = ""
	duplicateEnvironment(rig.host, envs[0])
	envs = *rig.host.Environments
	if *rig.host.ActiveEnvID != envs[1].Data.ID {
		t.Fatal("a duplicate made while nothing is selected must become active, like an import")
	}
	duplicateEnvironment(rig.host, envs[0])
	if *rig.host.ActiveEnvID != envs[1].Data.ID {
		t.Fatal("a duplicate must not steal the active environment")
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

func TestDuplicateEnvironmentKeepsVariableFlags(t *testing.T) {
	rig := newSideRig(t, image.Pt(260, 900))
	src := rig.addEnv("e1", "First")
	src.Data.Vars = []model.EnvVar{
		{Key: "host", Value: "a.example.com"},
		{Key: "host", Value: "b.example.com", Disabled: true},
		{Key: "token", Value: "s", Type: "secret", Disabled: true},
	}
	duplicateEnvironment(rig.host, src)
	envs := *rig.host.Environments
	dup := envs[len(envs)-1]
	if dup == src || len(dup.Data.Vars) != 3 {
		t.Fatalf("duplicate not created: %+v", dup.Data)
	}
	for i, v := range dup.Data.Vars {
		if v != src.Data.Vars[i] {
			t.Errorf("variable %d copied as %+v, want %+v", i, v, src.Data.Vars[i])
		}
	}
	if dup.SaveErr() != nil {
		t.Errorf("duplicate not saved: %v", dup.SaveErr())
	}
}

func TestNewAndDuplicatedEnvironmentsRememberAFailedSave(t *testing.T) {
	rig := newSideRig(t, image.Pt(260, 900))
	cfg := filepath.Join(t.TempDir(), "cfg")
	if err := os.MkdirAll(cfg, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg, "environments"), []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	persist.SetConfigOverride(cfg)
	t.Cleanup(func() { persist.SetConfigOverride("") })

	addNewEnvironment(rig.host)
	envs := *rig.host.Environments
	created := envs[len(envs)-1]
	if created.SaveErr() == nil {
		t.Fatal("a new environment that could not be written must remember the save error")
	}
	if !created.EditorDirty() {
		t.Error("an unsaved new environment must show as dirty in its editor")
	}
	duplicateEnvironment(rig.host, created)
	envs = *rig.host.Environments
	if dup := envs[len(envs)-1]; dup.SaveErr() == nil {
		t.Error("a duplicate that could not be written must remember the save error")
	}
}
