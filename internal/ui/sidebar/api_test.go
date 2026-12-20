package sidebar

import (
	"testing"

	"rete/internal/model"
	"rete/internal/ui/collections"
	"rete/internal/ui/environments"
	"rete/internal/ui/workspace"
)

func apiHost(t *testing.T) (*Host, *[]*collections.ParsedCollection) {
	t.Helper()
	host, cleanup := newTestHost()
	t.Cleanup(cleanup)
	dirty := &[]*collections.ParsedCollection{}
	host.MarkCollectionDirty = func(c *collections.ParsedCollection) { *dirty = append(*dirty, c) }
	return host, dirty
}

func TestAPIAddCollectionAndChildren(t *testing.T) {
	host, dirty := apiHost(t)
	col := AddCollection(host, "  ")
	if col.Name != "New Collection" || col.Root.Collection != col || len(*host.Collections) != 1 {
		t.Fatalf("collection = %+v", col)
	}
	named := AddCollection(host, "Api")
	if named.Name != "Api" {
		t.Errorf("name = %q", named.Name)
	}
	f := AddChild(host, named.Root, "", true, nil, -1)
	if f == nil || !f.IsFolder || f.Name != "New Folder" || f.Depth != 1 {
		t.Fatalf("folder = %+v", f)
	}
	r := AddChild(host, f, "Get", false, nil, -1)
	if r == nil || r.Request == nil || r.Request.Method != "GET" || r.Request.Name != "Get" || r.Depth != 2 {
		t.Fatalf("request = %+v", r)
	}
	first := AddChild(host, f, "", false, &model.ParsedRequest{Method: "POST"}, 0)
	if f.Children[0] != first || first.Name != "New Request" || first.Request.Method != "POST" {
		t.Error("index 0 must insert first")
	}
	if AddChild(host, r, "x", false, nil, -1) != nil {
		t.Error("a request cannot hold children")
	}
	if AddChild(host, nil, "x", false, nil, -1) != nil {
		t.Error("nil parent")
	}
	if len(*dirty) == 0 {
		t.Error("collections must be marked dirty")
	}
}

func TestAPIRenameDuplicateDelete(t *testing.T) {
	host, _ := apiHost(t)
	col := AddCollection(host, "C")
	req := AddChild(host, col.Root, "R", false, nil, -1)
	tab := workspace.NewRequestTab("R")
	tab.LinkedNode = req
	*host.Tabs = append(*host.Tabs, tab)
	req.IsRenaming = true
	if !RenameNode(host, req, " R2 ") || req.Name != "R2" || req.Request.Name != "R2" || tab.Title != "R2" || req.NameEditor.Text() != "R2" {
		t.Errorf("rename = %q %q", req.Name, tab.Title)
	}
	if RenameNode(host, req, " ") || RenameNode(host, nil, "x") {
		t.Error("blank or nil rename must fail")
	}
	if !RenameNode(host, col.Root, "C2") || col.Name != "C2" {
		t.Error("renaming the root renames the collection")
	}
	dup := DuplicateNode(host, req)
	if dup == nil || len(col.Root.Children) != 2 || col.Root.Children[1] != dup {
		t.Fatalf("dup = %+v", dup)
	}
	rootDup := DuplicateNode(host, col.Root)
	if rootDup == nil || len(*host.Collections) != 2 || rootDup.Collection.Name != "C2 Copy" {
		t.Fatalf("root dup = %+v", rootDup)
	}
	if DuplicateNode(host, nil) != nil {
		t.Error("nil dup")
	}
	if !DeleteNode(host, dup) || len(col.Root.Children) != 1 {
		t.Error("delete child")
	}
	if DeleteNode(host, dup) {
		t.Error("deleting a detached node must fail")
	}
	if !DeleteNode(host, rootDup) || len(*host.Collections) != 1 {
		t.Error("delete collection")
	}
}

func TestAPIMoveNodeAndCollection(t *testing.T) {
	host, _ := apiHost(t)
	a := AddCollection(host, "A")
	b := AddCollection(host, "B")
	r1 := AddChild(host, a.Root, "r1", false, nil, -1)
	r2 := AddChild(host, a.Root, "r2", false, nil, -1)
	r3 := AddChild(host, a.Root, "r3", false, nil, -1)
	if !MoveNode(host, r1, a.Root, 2) || a.Root.Children[2] != r1 {
		t.Errorf("move down: %v", names(a.Root))
	}
	if !MoveNode(host, r1, a.Root, 0) || a.Root.Children[0] != r1 {
		t.Errorf("move up: %v", names(a.Root))
	}
	if !MoveNode(host, r1, a.Root, 0) {
		t.Error("moving onto itself is a successful no-op")
	}
	fold := AddChild(host, b.Root, "f", true, nil, -1)
	if !MoveNode(host, r2, fold, -1) || r2.Parent != fold || r2.Collection != b || r2.Depth != 2 {
		t.Errorf("cross move: parent=%v col=%v depth=%d", r2.Parent == fold, r2.Collection == b, r2.Depth)
	}
	if MoveNode(host, fold, fold, 0) {
		t.Error("cannot move into itself")
	}
	if MoveNode(host, r3, r2, 0) {
		t.Error("cannot move into a request")
	}
	if MoveNode(host, a.Root, b.Root, 0) {
		t.Error("collections move with MoveCollection")
	}
	if !MoveCollection(host, b.Root, 0) || (*host.Collections)[0].Data != b {
		t.Error("move collection to front")
	}
	if !MoveCollection(host, b.Root, 0) {
		t.Error("same index is a no-op success")
	}
	if !MoveCollection(host, b.Root, 99) || (*host.Collections)[1].Data != b {
		t.Error("out of range moves to the end")
	}
	if MoveCollection(host, r3, 0) || MoveCollection(host, nil, 0) {
		t.Error("non-roots cannot move as collections")
	}
	if MoveCollection(host, &collections.CollectionNode{}, 0) {
		t.Error("unknown root")
	}
}

func names(n *collections.CollectionNode) []string {
	var out []string
	for _, c := range n.Children {
		out = append(out, c.Name)
	}
	return out
}

func TestAPIExpandSeparatorsReorder(t *testing.T) {
	host, _ := apiHost(t)
	a := AddCollection(host, "A")
	f := AddChild(host, a.Root, "f", true, nil, -1)
	SetAllExpanded(host, false)
	if a.Root.Expanded || f.Expanded {
		t.Error("collapse all")
	}
	b := AddCollection(host, "B")
	sep := AddCollectionSeparator(host, a)
	if sep == nil || (*host.Collections)[1].Data != sep {
		t.Fatalf("separator placement")
	}
	tail := AddCollectionSeparator(host, nil)
	if tail == nil || (*host.Collections)[3].Data != tail {
		t.Error("separator at the end")
	}
	ReorderCollections(host, []string{b.ID, "missing", a.ID, b.ID})
	cols := *host.Collections
	if cols[0].Data != b || cols[1].Data != a || len(cols) != 4 {
		t.Errorf("reorder = %v", cols)
	}
}

func TestAPIEnvironments(t *testing.T) {
	host, _ := apiHost(t)
	e := AddEnvironment(host, "", []model.EnvVar{{Key: "k", Value: "v"}}, "#112233")
	if e.Data.Name != "New Environment" || *host.ActiveEnvID != e.Data.ID || e.Data.HighlightColor != "#112233" {
		t.Fatalf("env = %+v active=%q", e.Data, *host.ActiveEnvID)
	}
	e2 := AddEnvironment(host, "Two", nil, "")
	if *host.ActiveEnvID != e.Data.ID {
		t.Error("the active environment must not change")
	}
	dup := DuplicateEnvironment(host, e)
	if dup == nil || (*host.Environments)[1] != dup || len(dup.Data.Vars) != 1 {
		t.Fatalf("dup = %+v", dup)
	}
	if DuplicateEnvironment(host, nil) != nil {
		t.Error("nil dup")
	}
	sep := AddEnvironmentSeparator(host, e)
	if sep == nil || !sep.IsSeparator || (*host.Environments)[1] != sep {
		t.Error("separator after e")
	}
	tail := AddEnvironmentSeparator(host, nil)
	if tail == nil || (*host.Environments)[len(*host.Environments)-1] != tail {
		t.Error("separator at the end")
	}
	ReorderEnvironments(host, []string{e2.Data.ID, e.Data.ID})
	if (*host.Environments)[0] != e2 || (*host.Environments)[1] != e {
		t.Error("reorder")
	}
	if !DeleteEnvironment(host, e) || *host.ActiveEnvID != "" {
		t.Error("deleting the active environment clears the selection")
	}
	if DeleteEnvironment(host, &environments.EnvironmentUI{Data: &model.ParsedEnvironment{ID: "x"}}) {
		t.Error("unknown env")
	}
}
