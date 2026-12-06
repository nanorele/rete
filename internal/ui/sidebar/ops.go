package sidebar

import (
	"strconv"
	"strings"

	"math"
	"os"
	"path/filepath"

	"rete/internal/model"
	"rete/internal/persist"
	"rete/internal/ui/collections"
	"rete/internal/ui/environments"
	"rete/internal/ui/widgets"
)

func addNewCollection(host *Host) {
	id := persist.NewRandomID()
	root := &collections.CollectionNode{
		Name:     "New Collection",
		IsFolder: true,
		Depth:    0,
		Expanded: true,
	}
	root.NameEditor.SingleLine = true
	root.NameEditor.Submit = true
	root.NameEditor.SetText(root.Name)
	root.NameEditor.SetCaret(0, len([]rune(root.Name)))
	col := &collections.ParsedCollection{
		ID:   id,
		Name: "New Collection",
		Root: root,
	}
	collections.AssignParents(root, nil, col)
	*host.Collections = append(*host.Collections, &collections.CollectionUI{Data: col})
	*host.ColsExpanded = true
	if host.RenamingNode != nil {
		if prev := *host.RenamingNode; prev != nil && prev.IsRenaming {
			if name := strings.TrimSpace(prev.NameEditor.Text()); name != "" {
				prev.Name = name
				if prev.Request != nil {
					prev.Request.Name = name
				}
				if prev.Parent == nil && prev.Collection != nil {
					prev.Collection.Name = name
				}
				host.MarkCollectionDirty(prev.Collection)
			}
			prev.IsRenaming = false
			prev.RenamingFocused = false
		}
		root.IsRenaming = true
		*host.RenamingNode = root
	}
	host.MarkCollectionDirty(col)
	host.UpdateVisibleCols()
	if n := len(*host.VisibleCols); n > 0 && host.ColList != nil {
		host.ColList.Position.First = n - 1
		host.ColList.Position.Offset = 0
		host.ColList.Position.BeforeEnd = true
	}
	host.Window.Invalidate()
}

func setAllCollectionsExpanded(host *Host, expanded bool) {
	var walk func(n *collections.CollectionNode)
	walk = func(n *collections.CollectionNode) {
		if n == nil {
			return
		}
		if n.IsFolder {
			n.Expanded = expanded
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	for _, cu := range *host.Collections {
		if cu == nil || cu.Data == nil || cu.Data.Root == nil {
			continue
		}
		walk(cu.Data.Root)
	}
	host.UpdateVisibleCols()
	host.SaveState()
	host.Window.Invalidate()
}

func addNewEnvironment(host *Host) {
	if *host.EditingEnv != nil && host.CommitEditingEnv != nil {
		host.CommitEditingEnv()
	}
	id := persist.NewRandomID()
	env := &model.ParsedEnvironment{
		ID:   id,
		Name: "New Environment",
	}
	envUI := &environments.EnvironmentUI{Data: env}
	_ = persist.SaveEnvironment(env)
	*host.Environments = append(*host.Environments, envUI)
	*host.EnvsExpanded = true
	*host.EditingEnv = envUI
	envUI.InitEditor()
	if *host.ActiveEnvID == "" || (host.Settings != nil && host.Settings.SelectEnvOnEdit) {
		*host.ActiveEnvID = id
		*host.ActiveEnvDirty = true
	}
	host.SaveState()
	host.Window.Invalidate()
}

func deleteEnvironment(host *Host, env *environments.EnvironmentUI) {
	if env == nil || env.Data == nil {
		return
	}
	listed := false
	for i, e := range *host.Environments {
		if e == env {
			*host.Environments = append((*host.Environments)[:i], (*host.Environments)[i+1:]...)
			listed = true
			break
		}
	}
	if !listed {
		return
	}
	widgets.ResetEditorHScroll(&env.NameEditor)
	widgets.ResetEditorHScroll(&env.ColorEditor)
	widgets.ResetEditorHScroll(&env.InlineNameEd)
	for _, r := range env.Rows {
		widgets.ResetEditorHScroll(&r.KeyEditor)
		widgets.ResetEditorHScroll(&r.ValEditor)
	}
	if *host.ActiveEnvID == env.Data.ID {
		*host.ActiveEnvID = ""
		*host.ActiveEnvDirty = true
	}
	if *host.EditingEnv == env {
		*host.EditingEnv = nil
	}
	if env.Data.ID != "" {
		_ = os.Remove(filepath.Join(persist.EnvironmentsDir(), env.Data.ID+".json"))
	}
	host.SaveState()
	host.Window.Invalidate()
}

func duplicateEnvironment(host *Host, src *environments.EnvironmentUI) {
	if src == nil || src.Data == nil {
		return
	}
	id := persist.NewRandomID()
	dup := &model.ParsedEnvironment{
		ID:             id,
		Name:           src.Data.Name + " (copy)",
		HighlightColor: src.Data.HighlightColor,
	}
	dup.Vars = append(dup.Vars, src.Data.Vars...)
	envUI := &environments.EnvironmentUI{Data: dup}
	_ = persist.SaveEnvironment(dup)
	envs := *host.Environments
	at := len(envs)
	for i, e := range envs {
		if e == src {
			at = i + 1
			break
		}
	}
	*host.Environments = append(envs[:at:at], append([]*environments.EnvironmentUI{envUI}, envs[at:]...)...)
	*host.EnvsExpanded = true
	if *host.ActiveEnvID == "" {
		*host.ActiveEnvID = id
		*host.ActiveEnvDirty = true
	}
	host.SaveState()
	host.Window.Invalidate()
}

func dragEnvDropTargetIdx(host *Host) int {
	if *host.DraggedEnv == nil || !*host.DragEnvActive || *host.EnvRowH <= 0 {
		return -1
	}
	srcIdx := -1
	for i, e := range *host.Environments {
		if e == *host.DraggedEnv {
			srcIdx = i
			break
		}
	}
	if srcIdx < 0 {
		return -1
	}
	rowsDelta := int(math.Round(float64(*host.DragEnvCurrentY-*host.DragEnvOriginY) / float64(*host.EnvRowH)))
	target := srcIdx + rowsDelta
	if target < 0 {
		target = 0
	}
	if target >= len(*host.Environments) {
		target = len(*host.Environments) - 1
	}
	return target
}

func commitEnvDrop(host *Host, src *environments.EnvironmentUI) {
	target := dragEnvDropTargetIdx(host)
	if target < 0 {
		return
	}
	srcIdx := -1
	for i, e := range *host.Environments {
		if e == src {
			srcIdx = i
			break
		}
	}
	if srcIdx < 0 || srcIdx == target {
		return
	}
	envs := make([]*environments.EnvironmentUI, 0, len(*host.Environments))
	moved := (*host.Environments)[srcIdx]
	for i, e := range *host.Environments {
		if i == srcIdx {
			continue
		}
		envs = append(envs, e)
	}
	insertIdx := target
	if insertIdx > len(envs) {
		insertIdx = len(envs)
	}
	envs = append(envs[:insertIdx], append([]*environments.EnvironmentUI{moved}, envs[insertIdx:]...)...)
	*host.Environments = envs
	host.SaveState()
	host.Window.Invalidate()
}

func dragScriptDropTargetIdx(host *Host) int {
	if host.DraggedScript == nil || *host.DraggedScript == nil || !*host.DragScriptActive || *host.ScriptRowH <= 0 {
		return -1
	}
	srcIdx := -1
	for i, r := range *host.Scripts {
		if r == *host.DraggedScript {
			srcIdx = i
			break
		}
	}
	if srcIdx < 0 {
		return -1
	}
	rowsDelta := int(math.Round(float64(*host.DragScriptCurrentY-*host.DragScriptOriginY) / float64(*host.ScriptRowH)))
	target := srcIdx + rowsDelta
	if target < 0 {
		target = 0
	}
	if target >= len(*host.Scripts) {
		target = len(*host.Scripts) - 1
	}
	return target
}

func commitScriptDrop(host *Host, src *ScriptRow) {
	target := dragScriptDropTargetIdx(host)
	if target < 0 {
		return
	}
	srcIdx := -1
	for i, r := range *host.Scripts {
		if r == src {
			srcIdx = i
			break
		}
	}
	if srcIdx < 0 || srcIdx == target {
		return
	}
	rows := make([]*ScriptRow, 0, len(*host.Scripts))
	for i, r := range *host.Scripts {
		if i != srcIdx {
			rows = append(rows, r)
		}
	}
	insertIdx := min(target, len(rows))
	rows = append(rows[:insertIdx], append([]*ScriptRow{src}, rows[insertIdx:]...)...)
	*host.Scripts = rows
	if host.ReorderScripts != nil {
		ids := make([]string, 0, len(rows))
		for _, r := range rows {
			ids = append(ids, r.ID)
		}
		host.ReorderScripts(ids)
	}
	host.Window.Invalidate()
}

func addCollectionSeparator(host *Host, after *collections.ParsedCollection) {
	sep := collections.NewSeparator("")
	cols := *host.Collections
	at := len(cols)
	if after != nil {
		for i, c := range cols {
			if c != nil && c.Data == after {
				at = i + 1
				break
			}
		}
	}
	*host.Collections = append(cols[:at:at], append([]*collections.CollectionUI{sep}, cols[at:]...)...)
	*host.ColsExpanded = true
	host.UpdateVisibleCols()
	host.SaveState()
	host.Window.Invalidate()
}

func addEnvSeparator(host *Host, after *environments.EnvironmentUI) {
	sep := &environments.EnvironmentUI{
		Data:        &model.ParsedEnvironment{ID: persist.NewSeparatorID()},
		IsSeparator: true,
	}
	envs := *host.Environments
	at := len(envs)
	if after != nil {
		for i, e := range envs {
			if e == after {
				at = i + 1
				break
			}
		}
	}
	*host.Environments = append(envs[:at:at], append([]*environments.EnvironmentUI{sep}, envs[at:]...)...)
	*host.EnvsExpanded = true
	host.SaveState()
	host.Window.Invalidate()
}

func writeExport(host *Host, name string, data []byte) {
	if host.CreateFile == nil || len(data) == 0 {
		return
	}
	create := host.CreateFile
	win := host.Window
	go func() {
		w, err := create(name)
		if err != nil || w == nil {
			return
		}
		_, _ = w.Write(data)
		_ = w.Close()
		if win != nil {
			win.Invalidate()
		}
	}()
}

func exportCollection(host *Host, col *collections.ParsedCollection, version string) {
	if col == nil || col.IsSeparator() {
		return
	}
	writeExport(host, collections.ExportFileName(col), collections.ExportPostman(col, version))
}

func exportEnvironment(host *Host, env *environments.EnvironmentUI) {
	if env == nil || env.Data == nil || env.IsSeparator {
		return
	}
	writeExport(host, environments.ExportFileName(env.Data), environments.ExportPostman(env.Data))
}

const deleteNoUndo = "This cannot be undone."

func confirmDelete(host *Host, title, detail string, do func()) {
	if host.Confirm == nil {
		do()
		return
	}
	host.Confirm(title, detail, do)
}

func countRequests(node *collections.CollectionNode) int {
	n := 0
	for sub := range collections.CollectSubtree(node) {
		if sub != node && !sub.IsFolder && !sub.IsSeparator {
			n++
		}
	}
	return n
}

func nodeDeletePrompt(node *collections.CollectionNode) (title, detail string, ask bool) {
	if node.IsSeparator {
		return "", "", false
	}
	if !node.IsFolder {
		req := node.Request
		ask = req != nil && (strings.TrimSpace(req.URL) != "" || req.Body != "" || len(req.Headers) > 0)
		return "Delete request \"" + node.Name + "\"?", deleteNoUndo, ask
	}
	kind := "folder"
	if node.Parent == nil {
		kind = "collection"
	}
	title = "Delete " + kind + " \"" + node.Name + "\"?"
	detail = deleteNoUndo
	switch n := countRequests(node); {
	case n == 1:
		detail = "1 request inside it will be deleted. " + deleteNoUndo
	case n > 1:
		detail = strconv.Itoa(n) + " requests inside it will be deleted. " + deleteNoUndo
	}
	return title, detail, len(node.Children) > 0
}

func envDeletePrompt(env *environments.EnvironmentUI) (title, detail string, ask bool) {
	if env == nil || env.Data == nil || env.IsSeparator {
		return "", "", false
	}
	n := 0
	for _, v := range env.Data.Vars {
		if strings.TrimSpace(v.Key) != "" || v.Value != "" {
			n++
		}
	}
	detail = deleteNoUndo
	switch {
	case n == 1:
		detail = "1 variable will be deleted. " + deleteNoUndo
	case n > 1:
		detail = strconv.Itoa(n) + " variables will be deleted. " + deleteNoUndo
	}
	return "Delete environment \"" + env.Data.Name + "\"?", detail, n > 0
}

func nodeAttached(host *Host, node *collections.CollectionNode) bool {
	n := node
	for n != nil && n.Parent != nil {
		held := false
		for _, c := range n.Parent.Children {
			if c == n {
				held = true
				break
			}
		}
		if !held {
			return false
		}
		n = n.Parent
	}
	if n == nil || n.Collection == nil {
		return false
	}
	for _, c := range *host.Collections {
		if c != nil && c.Data == n.Collection {
			return c.Data.Root == n
		}
	}
	return false
}

func deleteNode(host *Host, node *collections.CollectionNode) {
	if node == nil || !nodeAttached(host, node) {
		return
	}
	removed := collections.CollectSubtree(node)
	if *host.RenamingNode != nil {
		if _, isRemoved := removed[*host.RenamingNode]; isRemoved {
			*host.RenamingNode = nil
		}
	}
	if node.Parent != nil {
		found := false
		for idx, c := range node.Parent.Children {
			if c == node {
				node.Parent.Children = append(node.Parent.Children[:idx], node.Parent.Children[idx+1:]...)
				found = true
				break
			}
		}
		if !found {
			return
		}
		host.MarkCollectionDirty(node.Collection)
	} else {
		found := false
		colID := node.Collection.ID
		for idx, c := range *host.Collections {
			if c.Data == node.Collection {
				*host.Collections = append((*host.Collections)[:idx], (*host.Collections)[idx+1:]...)
				found = true
				break
			}
		}
		if !found {
			return
		}
		host.DeleteCollection(colID)
		host.SaveState()
	}
	for i := len((*host.Tabs)) - 1; i >= 0; i-- {
		t := (*host.Tabs)[i]
		if _, ok := removed[t.LinkedNode]; !ok {
			continue
		}
		t.RefreshDirty()
		if t.IsDirty {
			t.LinkedNode = nil
			t.IsDirty = false
			continue
		}
		host.CloseTab(i)
	}
	for n := range removed {
		widgets.ResetEditorHScroll(&n.NameEditor)
		n.IsRenaming = false
		n.RenamingFocused = false
	}
	node.MenuOpen = false
	if host.UpdateVisibleCols != nil {
		host.UpdateVisibleCols()
	}
	if host.Window != nil {
		host.Window.Invalidate()
	}
}
