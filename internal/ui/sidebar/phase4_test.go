package sidebar

import (
	"image"
	"strings"
	"testing"

	"rete/internal/model"
)

type askProbe struct {
	titles  []string
	details []string
	do      []func()
}

func (p *askProbe) install(rig *sideRig) {
	rig.host.Confirm = func(title, detail string, do func()) {
		p.titles = append(p.titles, title)
		p.details = append(p.details, detail)
		p.do = append(p.do, do)
	}
}

func TestDeletingACollectionWithRequestsAsksFirst(t *testing.T) {
	rig := newSideRig(t, image.Pt(260, 900))
	root := rig.addCollection("Col")
	rig.addRequest(root, "one", "GET")
	rig.addRequest(root, "two", "GET")
	rig.host.DeleteCollection = func(string) {}
	var ask askProbe
	ask.install(rig)
	rig.frames(2)
	rig.click(&root.MenuBtn)
	rig.click(&root.DelBtn)
	rig.frames(2)
	if len(ask.do) != 1 {
		t.Fatalf("deleting a collection with 2 requests asked %d times, want 1", len(ask.do))
	}
	if len(*rig.host.Collections) != 1 {
		t.Fatal("the collection was deleted before the answer")
	}
	if !strings.Contains(ask.titles[0], "collection") || !strings.Contains(ask.titles[0], root.Name) {
		t.Fatalf("title %q must name the collection", ask.titles[0])
	}
	if !strings.Contains(ask.details[0], "2 requests") {
		t.Fatalf("detail %q must say how much is lost", ask.details[0])
	}
	ask.do[0]()
	rig.frames(2)
	if len(*rig.host.Collections) != 0 {
		t.Fatal("confirming did not delete the collection")
	}
	ask.do[0]()
	rig.frames(2)
}

func TestDeletingAnEmptyFolderDoesNotAsk(t *testing.T) {
	rig := newSideRig(t, image.Pt(260, 900))
	root := rig.addCollection("Col")
	folder := rig.addFolder(root, "empty")
	var ask askProbe
	ask.install(rig)
	rig.frames(2)
	rig.click(&folder.MenuBtn)
	rig.click(&folder.DelBtn)
	rig.frames(2)
	if len(ask.do) != 0 {
		t.Fatal("an empty folder has nothing to lose: no question expected")
	}
	if len(root.Children) != 0 {
		t.Fatal("the empty folder was not deleted")
	}
}

func TestDeletingARequestWithContentAsks(t *testing.T) {
	rig := newSideRig(t, image.Pt(260, 900))
	root := rig.addCollection("Col")
	blank := rig.addRequest(root, "blank", "GET")
	blank.Request.URL = ""
	full := rig.addRequest(root, "full", "GET")
	full.Request.URL = "https://example.test/a"
	var ask askProbe
	ask.install(rig)
	rig.frames(2)
	rig.click(&blank.MenuBtn)
	rig.click(&blank.DelBtn)
	rig.frames(2)
	if len(ask.do) != 0 || len(root.Children) != 1 {
		t.Fatalf("a request without content must go at once (asked=%d children=%d)", len(ask.do), len(root.Children))
	}
	rig.click(&full.MenuBtn)
	rig.click(&full.DelBtn)
	rig.frames(2)
	if len(ask.do) != 1 || len(root.Children) != 1 {
		t.Fatalf("a request with a URL must be confirmed first (asked=%d children=%d)", len(ask.do), len(root.Children))
	}
	ask.do[0]()
	if len(root.Children) != 0 {
		t.Fatal("confirming did not delete the request")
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

func TestDeletingAScriptAsksUnlessItIsEmpty(t *testing.T) {
	rig := newSideRig(t, image.Pt(260, 900))
	a := rig.addScript("s1", "Alpha")
	b := rig.addScript("s2", "Beta")
	var deleted []string
	rig.host.DeleteScript = func(id string) { deleted = append(deleted, id) }
	rig.host.ScriptIsEmpty = func(id string) bool { return id == "s2" }
	*rig.host.ScriptsExpanded = true
	var ask askProbe
	ask.install(rig)
	rig.frames(2)
	a.MenuOpen = true
	rig.frames(1)
	rig.click(&a.DelBtn)
	rig.frames(2)
	if len(ask.do) != 1 || len(deleted) != 0 {
		t.Fatalf("a script with steps must be confirmed (asked=%d deleted=%v)", len(ask.do), deleted)
	}
	if !strings.Contains(ask.titles[0], "Alpha") {
		t.Fatalf("title %q must name the script", ask.titles[0])
	}
	ask.do[0]()
	if len(deleted) != 1 || deleted[0] != "s1" {
		t.Fatalf("confirming deleted %v, want s1", deleted)
	}
	b.MenuOpen = true
	rig.frames(1)
	rig.click(&b.DelBtn)
	rig.frames(2)
	if len(ask.do) != 1 || len(deleted) != 2 {
		t.Fatalf("an empty script must go at once (asked=%d deleted=%v)", len(ask.do), deleted)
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
