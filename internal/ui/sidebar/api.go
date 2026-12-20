package sidebar

import (
	"strings"

	"rete/internal/model"
	"rete/internal/persist"
	"rete/internal/ui/collections"
	"rete/internal/ui/environments"
)

func invalidate(host *Host) {
	if host.Window != nil {
		host.Window.Invalidate()
	}
}

func newNameEditorNode(n *collections.CollectionNode) *collections.CollectionNode {
	n.NameEditor.SingleLine = true
	n.NameEditor.Submit = true
	return n
}

func AddCollection(host *Host, name string) *collections.ParsedCollection {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "New Collection"
	}
	root := newNameEditorNode(&collections.CollectionNode{Name: name, IsFolder: true, Expanded: true})
	col := &collections.ParsedCollection{ID: persist.NewRandomID(), Name: name, Root: root}
	collections.AssignParents(root, nil, col)
	*host.Collections = append(*host.Collections, &collections.CollectionUI{Data: col})
	if host.ColsExpanded != nil {
		*host.ColsExpanded = true
	}
	host.MarkCollectionDirty(col)
	host.UpdateVisibleCols()
	host.SaveState()
	invalidate(host)
	return col
}

func AddChild(host *Host, parent *collections.CollectionNode, name string, folder bool, req *model.ParsedRequest, index int) *collections.CollectionNode {
	if parent == nil || !(parent.IsFolder || parent.Parent == nil) || parent.IsSeparator {
		return nil
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = "New Request"
		if folder {
			name = "New Folder"
		}
	}
	n := newNameEditorNode(&collections.CollectionNode{
		Name:       name,
		IsFolder:   folder,
		Depth:      parent.Depth + 1,
		Parent:     parent,
		Collection: parent.Collection,
	})
	if !folder {
		if req == nil {
			req = &model.ParsedRequest{Method: "GET"}
		}
		req.Name = name
		n.Request = req
	}
	if index < 0 || index > len(parent.Children) {
		index = len(parent.Children)
	}
	parent.Children = append(parent.Children[:index:index], append([]*collections.CollectionNode{n}, parent.Children[index:]...)...)
	parent.Expanded = true
	host.MarkCollectionDirty(parent.Collection)
	host.UpdateVisibleCols()
	invalidate(host)
	return n
}

func RenameNode(host *Host, node *collections.CollectionNode, name string) bool {
	name = strings.TrimSpace(name)
	if node == nil || name == "" || node.IsSeparator {
		return false
	}
	node.Name = name
	if node.Request != nil {
		node.Request.Name = name
	}
	if node.Parent == nil && node.Collection != nil {
		node.Collection.Name = name
	}
	if node.IsRenaming {
		node.NameEditor.SetText(name)
	}
	for _, t := range *host.Tabs {
		if t.LinkedNode == node {
			t.Title = name
		}
	}
	host.MarkCollectionDirty(node.Collection)
	host.UpdateVisibleCols()
	invalidate(host)
	return true
}

func duplicateNode(host *Host, node *collections.CollectionNode) *collections.CollectionNode {
	if node == nil || node.IsSeparator {
		return nil
	}
	if node.Parent != nil {
		dup := collections.CloneNode(node, node.Parent)
		recalcDepth(dup, node.Depth)
		at := siblingIndex(node) + 1
		if at <= 0 || at > len(node.Parent.Children) {
			at = len(node.Parent.Children)
		}
		sibs := node.Parent.Children
		node.Parent.Children = append(sibs[:at:at], append([]*collections.CollectionNode{dup}, sibs[at:]...)...)
		host.MarkCollectionDirty(node.Collection)
		return dup
	}
	newCol := &collections.ParsedCollection{
		ID:         persist.NewRandomID(),
		Name:       node.Name + " Copy",
		InfoExtras: cloneRawExtras(node.Collection.InfoExtras, "_postman_id"),
		TopExtras:  cloneRawExtras(node.Collection.TopExtras),
	}
	dupRoot := collections.CloneNode(node, nil)
	dupRoot.Collection = newCol
	newCol.Root = dupRoot
	collections.AssignParents(dupRoot, nil, newCol)
	recalcDepth(dupRoot, 0)
	at := len(*host.Collections)
	for i, c := range *host.Collections {
		if c != nil && c.Data == node.Collection {
			at = i + 1
			break
		}
	}
	cols := *host.Collections
	*host.Collections = append(cols[:at:at], append([]*collections.CollectionUI{{Data: newCol}}, cols[at:]...)...)
	host.MarkCollectionDirty(newCol)
	host.SaveState()
	return dupRoot
}

func DuplicateNode(host *Host, node *collections.CollectionNode) *collections.CollectionNode {
	dup := duplicateNode(host, node)
	if dup != nil {
		host.UpdateVisibleCols()
		invalidate(host)
	}
	return dup
}

func DeleteNode(host *Host, node *collections.CollectionNode) bool {
	if node == nil || !nodeAttached(host, node) {
		return false
	}
	deleteNode(host, node)
	return true
}

func moveCollectionTo(host *Host, src *collections.CollectionNode, insertIdx int) bool {
	oldIdx := -1
	var moved *collections.CollectionUI
	for i, c := range *host.Collections {
		if c != nil && c.Data != nil && c.Data.Root == src {
			moved = c
			oldIdx = i
			break
		}
	}
	if moved == nil || insertIdx == oldIdx {
		return false
	}
	insertIdx = max(insertIdx, 0)
	cols := append((*host.Collections)[:oldIdx], (*host.Collections)[oldIdx+1:]...)
	insertIdx = min(insertIdx, len(cols))
	*host.Collections = append(cols[:insertIdx], append([]*collections.CollectionUI{moved}, cols[insertIdx:]...)...)
	return true
}

func moveNodeTo(host *Host, src, newParent *collections.CollectionNode, insertIdx int, expand bool) bool {
	if newParent == nil || src.Parent == nil || isAncestorOrSelf(src, newParent) {
		return false
	}
	oldParent := src.Parent
	oldIdx := siblingIndex(src)
	if oldIdx < 0 {
		return false
	}
	srcCol := src.Collection
	dstCol := newParent.Collection
	if oldParent == newParent {
		if insertIdx == oldIdx || insertIdx == oldIdx+1 {
			return false
		}
		oldParent.Children = append(oldParent.Children[:oldIdx], oldParent.Children[oldIdx+1:]...)
		if insertIdx > oldIdx {
			insertIdx--
		}
		insertIdx = min(max(insertIdx, 0), len(oldParent.Children))
		oldParent.Children = append(oldParent.Children[:insertIdx], append([]*collections.CollectionNode{src}, oldParent.Children[insertIdx:]...)...)
	} else {
		oldParent.Children = append(oldParent.Children[:oldIdx], oldParent.Children[oldIdx+1:]...)
		src.Parent = newParent
		insertIdx = min(max(insertIdx, 0), len(newParent.Children))
		newParent.Children = append(newParent.Children[:insertIdx], append([]*collections.CollectionNode{src}, newParent.Children[insertIdx:]...)...)
		recalcDepth(src, newParent.Depth+1)
		if srcCol != dstCol {
			collections.AssignParents(src, newParent, dstCol)
		}
		if expand && !newParent.Expanded {
			newParent.Expanded = true
		}
	}
	host.MarkCollectionDirty(srcCol)
	if dstCol != srcCol {
		host.MarkCollectionDirty(dstCol)
	}
	return true
}

func MoveCollection(host *Host, root *collections.CollectionNode, index int) bool {
	if root == nil || root.Parent != nil {
		return false
	}
	oldIdx := -1
	for i, c := range *host.Collections {
		if c != nil && c.Data != nil && c.Data.Root == root {
			oldIdx = i
		}
	}
	if oldIdx < 0 {
		return false
	}
	if index < 0 || index >= len(*host.Collections) {
		index = len(*host.Collections) - 1
	}
	if index == oldIdx {
		return true
	}
	if !moveCollectionTo(host, root, index) {
		return false
	}
	host.UpdateVisibleCols()
	host.SaveState()
	invalidate(host)
	return true
}

func MoveNode(host *Host, src, newParent *collections.CollectionNode, index int) bool {
	if src == nil || newParent == nil || src.Parent == nil {
		return false
	}
	if !(newParent.IsFolder || newParent.Parent == nil) || newParent.IsSeparator {
		return false
	}
	if isAncestorOrSelf(src, newParent) {
		return false
	}
	n := len(newParent.Children)
	if src.Parent == newParent {
		n--
	}
	if index < 0 || index > n {
		index = n
	}
	if src.Parent == newParent {
		old := siblingIndex(src)
		if index == old {
			return true
		}
		if index > old {
			index++
		}
	}
	if !moveNodeTo(host, src, newParent, index, true) {
		return false
	}
	host.UpdateVisibleCols()
	host.SaveState()
	invalidate(host)
	return true
}

func SetAllExpanded(host *Host, expanded bool) {
	setAllCollectionsExpanded(host, expanded)
}

func AddCollectionSeparator(host *Host, after *collections.ParsedCollection) *collections.ParsedCollection {
	addCollectionSeparator(host, after)
	cols := *host.Collections
	at := len(cols) - 1
	if after != nil {
		for i, c := range cols {
			if c != nil && c.Data == after && i+1 < len(cols) {
				at = i + 1
				break
			}
		}
	}
	if at >= 0 && cols[at] != nil && cols[at].Data.IsSeparator() {
		return cols[at].Data
	}
	return nil
}

func AddEnvironment(host *Host, name string, vars []model.EnvVar, color string) *environments.EnvironmentUI {
	if *host.EditingEnv != nil && host.CommitEditingEnv != nil {
		host.CommitEditingEnv()
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = "New Environment"
	}
	env := &model.ParsedEnvironment{ID: persist.NewRandomID(), Name: name, Vars: vars, HighlightColor: color}
	envUI := &environments.EnvironmentUI{Data: env}
	_ = envUI.Save()
	*host.Environments = append(*host.Environments, envUI)
	if host.EnvsExpanded != nil {
		*host.EnvsExpanded = true
	}
	if *host.ActiveEnvID == "" {
		*host.ActiveEnvID = env.ID
		*host.ActiveEnvDirty = true
	}
	host.SaveState()
	invalidate(host)
	return envUI
}

func DuplicateEnvironment(host *Host, src *environments.EnvironmentUI) *environments.EnvironmentUI {
	before := len(*host.Environments)
	duplicateEnvironment(host, src)
	if len(*host.Environments) == before {
		return nil
	}
	for i, e := range *host.Environments {
		if e == src && i+1 < len(*host.Environments) {
			return (*host.Environments)[i+1]
		}
	}
	return nil
}

func DeleteEnvironment(host *Host, env *environments.EnvironmentUI) bool {
	before := len(*host.Environments)
	deleteEnvironment(host, env)
	return len(*host.Environments) < before
}

func AddEnvironmentSeparator(host *Host, after *environments.EnvironmentUI) *environments.EnvironmentUI {
	addEnvSeparator(host, after)
	envs := *host.Environments
	at := len(envs) - 1
	if after != nil {
		for i, e := range envs {
			if e == after && i+1 < len(envs) {
				at = i + 1
				break
			}
		}
	}
	if at >= 0 && envs[at].IsSeparator {
		return envs[at]
	}
	return nil
}

func ReorderEnvironments(host *Host, ids []string) bool {
	envs := *host.Environments
	byID := make(map[string]*environments.EnvironmentUI, len(envs))
	for _, e := range envs {
		if e != nil && e.Data != nil {
			byID[e.Data.ID] = e
		}
	}
	out := make([]*environments.EnvironmentUI, 0, len(envs))
	used := make(map[*environments.EnvironmentUI]bool, len(envs))
	for _, id := range ids {
		if e, ok := byID[id]; ok && !used[e] {
			out = append(out, e)
			used[e] = true
		}
	}
	for _, e := range envs {
		if !used[e] {
			out = append(out, e)
		}
	}
	*host.Environments = out
	host.SaveState()
	invalidate(host)
	return true
}

func ReorderCollections(host *Host, ids []string) bool {
	cols := *host.Collections
	byID := make(map[string]*collections.CollectionUI, len(cols))
	for _, c := range cols {
		if c != nil && c.Data != nil {
			byID[c.Data.ID] = c
		}
	}
	out := make([]*collections.CollectionUI, 0, len(cols))
	used := make(map[*collections.CollectionUI]bool, len(cols))
	for _, id := range ids {
		if c, ok := byID[id]; ok && !used[c] {
			out = append(out, c)
			used[c] = true
		}
	}
	for _, c := range cols {
		if !used[c] {
			out = append(out, c)
		}
	}
	*host.Collections = out
	host.UpdateVisibleCols()
	host.SaveState()
	invalidate(host)
	return true
}
