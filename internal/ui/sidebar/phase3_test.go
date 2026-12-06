package sidebar

import (
	"image"
	"testing"

	"rete/internal/ui/collections"
	"rete/internal/ui/workspace"

	"github.com/nanorele/gio/io/key"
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

func TestAddRequestOpensItAfterNaming(t *testing.T) {
	rig := newSideRig(t, image.Pt(260, 900))
	root := rig.addCollection("Col")
	var opened []*collections.CollectionNode
	rig.host.OpenRequestInTab = func(n *collections.CollectionNode) { opened = append(opened, n) }
	rig.frames(2)
	rig.click(&root.MenuBtn)
	rig.click(&root.AddReqBtn)
	rig.frames(3)
	if len(root.Children) != 1 {
		t.Fatalf("setup: %d children", len(root.Children))
	}
	node := root.Children[0]
	if !node.IsRenaming {
		t.Fatal("setup: new request not in rename mode")
	}
	node.NameEditor.SetText("Created")
	rig.r.Queue(key.Event{Name: key.NameReturn, State: key.Press})
	rig.frames(3)
	if node.IsRenaming || node.Name != "Created" {
		t.Fatalf("setup: rename not committed (renaming=%v name=%q)", node.IsRenaming, node.Name)
	}
	if len(opened) != 1 || opened[0] != node {
		t.Fatalf("a freshly added request must open in a tab once it is named, opened=%d", len(opened))
	}
}

func TestDeletingAFolderKeepsTabsWithUnsavedChanges(t *testing.T) {
	rig := newSideRig(t, image.Pt(260, 900))
	root := rig.addCollection("Col")
	clean := rig.addRequest(root, "clean", "GET")
	dirty := rig.addRequest(root, "dirty", "GET")
	cleanTab := workspace.NewRequestTab("clean")
	cleanTab.LinkedNode = clean
	cleanTab.SaveToCollection()
	dirtyTab := workspace.NewRequestTab("dirty")
	dirtyTab.LinkedNode = dirty
	dirtyTab.SaveToCollection()
	dirtyTab.URLInput.SetText("https://typed-and-unsaved.test")
	tabs := []*workspace.RequestTab{cleanTab, dirtyTab}
	rig.host.Tabs = &tabs
	rig.host.CloseTab = func(i int) { tabs = append(tabs[:i], tabs[i+1:]...) }
	rig.host.DeleteCollection = func(string) {}
	rig.frames(2)
	rig.click(&root.MenuBtn)
	rig.click(&root.DelBtn)
	rig.frames(2)
	found := false
	for _, tb := range tabs {
		if tb == dirtyTab {
			found = true
		}
	}
	if !found {
		t.Fatal("deleting the collection silently closed a tab with unsaved changes")
	}
	if len(tabs) != 1 {
		t.Fatalf("the unchanged linked tab must be closed, %d tabs left", len(tabs))
	}
	if dirtyTab.LinkedNode != nil {
		t.Fatal("the surviving tab must be detached from the deleted request")
	}
	if got := dirtyTab.URLInput.Text(); got != "https://typed-and-unsaved.test" {
		t.Fatalf("unsaved content lost: %q", got)
	}
}

func TestInlineEnvRenameReachesTheOpenEditor(t *testing.T) {
	rig := newSideRig(t, image.Pt(260, 900))
	env := rig.addEnv("e1", "Old")
	env.InitEditor()
	*rig.host.EnvsExpanded = true
	*rig.host.EditingEnv = env
	rig.frames(2)
	env.InlineNameEd.SingleLine = true
	env.InlineNameEd.Submit = true
	env.InlineNameEd.SetText("  Renamed  ")
	env.IsRenaming = true
	rig.frames(3)
	rig.r.Queue(key.Event{Name: key.NameReturn, State: key.Press})
	rig.frames(3)
	if env.IsRenaming {
		t.Fatal("setup: rename not committed")
	}
	if env.Data.Name != "Renamed" {
		t.Fatalf("inline rename must trim the name, got %q", env.Data.Name)
	}
	env.Commit(nil)
	if env.Data.Name != "Renamed" {
		t.Fatalf("closing the environment editor reverted the inline rename to %q", env.Data.Name)
	}
}
