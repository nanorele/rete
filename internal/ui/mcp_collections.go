package ui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"rete/internal/model"
	"rete/internal/persist"
	"rete/internal/ui/collections"
	"rete/internal/ui/sidebar"
	"rete/internal/ui/workspace"
	"rete/pkg/mcp"
)

type mcpNodeRef struct {
	CollectionID string   `json:"collection_id"`
	Path         []int    `json:"path"`
	NamePath     []string `json:"name_path"`
}

type mcpKV struct {
	Key         string `json:"key"`
	Value       string `json:"value"`
	Disabled    bool   `json:"disabled,omitempty"`
	Description string `json:"description,omitempty"`
}

type mcpFormPart struct {
	Key         string `json:"key"`
	Value       string `json:"value,omitempty"`
	Type        string `json:"type,omitempty"`
	FilePath    string `json:"file_path,omitempty"`
	ContentType string `json:"content_type,omitempty"`
	Disabled    bool   `json:"disabled,omitempty"`
	Description string `json:"description,omitempty"`
}

type mcpAuth struct {
	Type     string `json:"type"`
	Token    string `json:"token,omitempty"`
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"`
}

type mcpGraphQL struct {
	Query     string `json:"query"`
	Variables string `json:"variables,omitempty"`
}

type mcpRequestView struct {
	Name       string        `json:"name"`
	Method     string        `json:"method"`
	URL        string        `json:"url"`
	Params     []mcpKV       `json:"params"`
	Headers    []mcpKV       `json:"headers"`
	BodyType   string        `json:"body_type"`
	Body       string        `json:"body,omitempty"`
	FormData   []mcpFormPart `json:"form_data,omitempty"`
	URLEncoded []mcpKV       `json:"urlencoded,omitempty"`
	BinaryPath string        `json:"binary_path,omitempty"`
	Auth       mcpAuth       `json:"auth"`
	Cookies    []mcpKV       `json:"cookies"`
	GraphQL    *mcpGraphQL   `json:"graphql,omitempty"`
	Examples   []string      `json:"examples,omitempty"`
}

type mcpRequestPatch struct {
	Method     *string        `json:"method"`
	URL        *string        `json:"url"`
	Params     *[]mcpKV       `json:"params"`
	Headers    *[]mcpKV       `json:"headers"`
	BodyType   *string        `json:"body_type"`
	Body       *string        `json:"body"`
	FormData   *[]mcpFormPart `json:"form_data"`
	URLEncoded *[]mcpKV       `json:"urlencoded"`
	BinaryPath *string        `json:"binary_path"`
	Auth       *mcpAuth       `json:"auth"`
	Cookies    *[]mcpKV       `json:"cookies"`
	GraphQL    *mcpGraphQL    `json:"graphql"`
}

type mcpTreeNode struct {
	Name     string        `json:"name"`
	Kind     string        `json:"kind"`
	Path     []int         `json:"path"`
	Method   string        `json:"method,omitempty"`
	URL      string        `json:"url,omitempty"`
	Expanded bool          `json:"expanded,omitempty"`
	Children []mcpTreeNode `json:"children,omitempty"`
}

type mcpCollectionInfo struct {
	ID        string       `json:"id"`
	Name      string       `json:"name"`
	Separator bool         `json:"separator,omitempty"`
	Requests  int          `json:"requests"`
	Tree      *mcpTreeNode `json:"tree,omitempty"`
}

var errNotARequest = errors.New("the node is not a request")

func nodeRefProps(extra map[string]any) map[string]any {
	p := map[string]any{
		"collection_id": pStr("Collection id or exact collection name"),
		"path":          pArr("Child indices from the collection root; [] or omitted = the collection root", map[string]any{"type": "integer"}),
		"name_path":     pArr("Alternative to path: child names from the collection root", map[string]any{"type": "string"}),
	}
	for k, v := range extra {
		p[k] = v
	}
	return p
}

func kvItem() map[string]any {
	return pObj("key/value row", map[string]any{
		"key": pStr(""), "value": pStr(""), "disabled": pBool(""), "description": pStr(""),
	})
}

func requestPatchProps(extra map[string]any) map[string]any {
	p := map[string]any{
		"method":    pStr("HTTP method (GET, POST, PUT, PATCH, DELETE, HEAD, OPTIONS, ...), GRAPHQL or WS"),
		"url":       pStr("Request URL; may contain {{variables}}"),
		"params":    pArr("Query parameters; replaces the URL query string", kvItem()),
		"headers":   pArr("Request headers (replaces all headers)", kvItem()),
		"body_type": pEnum("Body type", "none", "raw", "form-data", "x-www-form-urlencoded", "binary"),
		"body":      pStr("Raw body text (body_type raw)"),
		"form_data": pArr("multipart/form-data parts", pObj("part", map[string]any{
			"key": pStr(""), "value": pStr(""), "type": pEnum("", "text", "file"), "file_path": pStr("Local file for type=file"),
			"content_type": pStr(""), "disabled": pBool(""), "description": pStr(""),
		})),
		"urlencoded":  pArr("x-www-form-urlencoded fields", kvItem()),
		"binary_path": pStr("Local file sent as the body (body_type binary)"),
		"auth": pObj("Authorization", map[string]any{
			"type":  pEnum("inherit = nothing set, noauth = explicitly none", "inherit", "noauth", "bearer", "basic"),
			"token": pStr("Bearer token"), "username": pStr("Basic user"), "password": pStr("Basic password"),
		}),
		"cookies": pArr("Cookies sent with the request", pObj("cookie", map[string]any{"key": pStr(""), "value": pStr("")})),
		"graphql": pObj("GraphQL query (method GRAPHQL)", map[string]any{"query": pStr(""), "variables": pStr("JSON text")}),
	}
	for k, v := range extra {
		p[k] = v
	}
	return p
}

func (ui *AppUI) findCollection(id string) (*collections.ParsedCollection, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, errors.New("collection_id is required")
	}
	var byName []*collections.ParsedCollection
	for _, c := range ui.Collections {
		if c == nil || c.Data == nil {
			continue
		}
		if c.Data.ID == id {
			return c.Data, nil
		}
		if !c.Data.IsSeparator() && c.Data.Name == id {
			byName = append(byName, c.Data)
		}
	}
	switch len(byName) {
	case 1:
		return byName[0], nil
	case 0:
		return nil, errors.New("collection not found: " + id)
	}
	return nil, errors.New("several collections are named " + strconv.Quote(id) + "; use the id")
}

func childByName(n *collections.CollectionNode, name string) *collections.CollectionNode {
	for _, c := range n.Children {
		if c.Name == name {
			return c
		}
	}
	for _, c := range n.Children {
		if strings.EqualFold(c.Name, name) {
			return c
		}
	}
	return nil
}

func (ui *AppUI) resolveNode(ref mcpNodeRef) (*collections.CollectionNode, error) {
	col, err := ui.findCollection(ref.CollectionID)
	if err != nil {
		return nil, err
	}
	n := col.Root
	if len(ref.NamePath) > 0 {
		for i, name := range ref.NamePath {
			next := childByName(n, name)
			if next == nil {
				return nil, errors.New("no node named " + strconv.Quote(name) + " at name_path[" + strconv.Itoa(i) + "]")
			}
			n = next
		}
		return n, nil
	}
	for i, idx := range ref.Path {
		if idx < 0 || idx >= len(n.Children) {
			return nil, errors.New("path[" + strconv.Itoa(i) + "] = " + strconv.Itoa(idx) + " is out of range")
		}
		n = n.Children[idx]
	}
	return n, nil
}

func nodeKind(n *collections.CollectionNode) string {
	switch {
	case n.IsSeparator:
		return "separator"
	case n.Parent == nil:
		return "collection"
	case n.IsFolder:
		return "folder"
	}
	return "request"
}

func nodePath(n *collections.CollectionNode) []int {
	var rev []int
	for c := n; c != nil && c.Parent != nil; c = c.Parent {
		idx := -1
		for i, s := range c.Parent.Children {
			if s == c {
				idx = i
				break
			}
		}
		rev = append(rev, idx)
	}
	out := make([]int, len(rev))
	for i := range rev {
		out[i] = rev[len(rev)-1-i]
	}
	return out
}

func treeOf(n *collections.CollectionNode, path []int, depth int) mcpTreeNode {
	t := mcpTreeNode{Name: n.Name, Kind: nodeKind(n), Path: append([]int{}, path...), Expanded: n.Expanded && (n.IsFolder || n.Parent == nil)}
	if n.Request != nil && !n.IsFolder {
		t.Method = n.Request.Method
		t.URL = n.Request.URL
	}
	if depth == 0 {
		return t
	}
	for i, c := range n.Children {
		t.Children = append(t.Children, treeOf(c, append(path, i), depth-1))
	}
	return t
}

func countRequests(n *collections.CollectionNode) int {
	total := 0
	for _, c := range n.Children {
		if c.IsFolder {
			total += countRequests(c)
		} else if !c.IsSeparator {
			total++
		}
	}
	return total
}

func headerRowsAll(req *model.ParsedRequest) []mcpKV {
	if len(req.RawHeaders) > 0 {
		var arr []map[string]json.RawMessage
		if err := json.Unmarshal(req.RawHeaders, &arr); err == nil {
			out := make([]mcpKV, 0, len(arr))
			for _, h := range arr {
				var kv mcpKV
				_ = json.Unmarshal(h["key"], &kv.Key)
				_ = json.Unmarshal(h["value"], &kv.Value)
				_ = json.Unmarshal(h["disabled"], &kv.Disabled)
				if d, ok := h["description"]; ok {
					_ = json.Unmarshal(d, &kv.Description)
				}
				if kv.Key != "" {
					out = append(out, kv)
				}
			}
			if len(out) > 0 || len(req.Headers) == 0 {
				return out
			}
		}
	}
	out := []mcpKV{}
	for _, kv := range workspace.RequestHeaderRows(req) {
		out = append(out, mcpKV{Key: kv.Key, Value: kv.Value})
	}
	return out
}

func setHeaderRows(req *model.ParsedRequest, rows []mcpKV) {
	req.Headers = map[string]string{}
	arr := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		k := strings.TrimSpace(r.Key)
		if k == "" {
			continue
		}
		h := map[string]any{"key": k, "value": r.Value}
		if r.Disabled {
			h["disabled"] = true
		} else {
			req.Headers[k] = r.Value
		}
		if r.Description != "" {
			h["description"] = r.Description
		}
		arr = append(arr, h)
	}
	req.RawHeaders, _ = json.Marshal(arr)
}

func splitURLQuery(raw string) (base, query, frag string) {
	base = raw
	if i := strings.IndexByte(base, '#'); i >= 0 {
		base, frag = base[:i], base[i:]
	}
	if i := strings.IndexByte(base, '?'); i >= 0 {
		base, query = base[:i], base[i+1:]
	}
	return base, query, frag
}

func urlParams(raw string) []mcpKV {
	_, q, _ := splitURLQuery(raw)
	out := []mcpKV{}
	if q == "" {
		return out
	}
	for _, part := range strings.Split(q, "&") {
		if part == "" {
			continue
		}
		k, v, _ := strings.Cut(part, "=")
		out = append(out, mcpKV{Key: k, Value: v})
	}
	return out
}

func withURLParams(raw string, params []mcpKV) string {
	base, _, frag := splitURLQuery(raw)
	var parts []string
	for _, p := range params {
		if p.Disabled || p.Key == "" {
			continue
		}
		parts = append(parts, p.Key+"="+p.Value)
	}
	if len(parts) == 0 {
		return base + frag
	}
	return base + "?" + strings.Join(parts, "&") + frag
}

func descToModel(text string) string {
	if text == "" {
		return ""
	}
	data, _ := json.Marshal(text)
	return string(data)
}

func descFromModel(raw string) string {
	var text string
	if raw == "" || json.Unmarshal([]byte(raw), &text) == nil {
		return text
	}
	return raw
}

func cookiesToModel(rows []mcpKV) ([]model.ParsedKV, error) {
	out := make([]model.ParsedKV, 0, len(rows))
	for _, r := range rows {
		if r.Disabled {
			return nil, errors.New("cookie " + strconv.Quote(r.Key) + ": cookies cannot be disabled, leave the row out instead")
		}
		if r.Key != "" {
			out = append(out, model.ParsedKV{Key: r.Key, Value: r.Value})
		}
	}
	return out, nil
}

func kvToModel(rows []mcpKV) []model.ParsedKV {
	out := make([]model.ParsedKV, 0, len(rows))
	for _, r := range rows {
		if r.Key == "" {
			continue
		}
		out = append(out, model.ParsedKV{Key: r.Key, Value: r.Value, Disabled: r.Disabled, Description: descToModel(r.Description)})
	}
	return out
}

func kvFromModel(rows []model.ParsedKV) []mcpKV {
	out := make([]mcpKV, 0, len(rows))
	for _, r := range rows {
		out = append(out, mcpKV{Key: r.Key, Value: r.Value, Disabled: r.Disabled, Description: descFromModel(r.Description)})
	}
	return out
}

func authType(t string) string {
	if t == "" {
		return "inherit"
	}
	return t
}

func requestView(name string, req *model.ParsedRequest) mcpRequestView {
	v := mcpRequestView{
		Name:       name,
		Method:     req.Method,
		URL:        req.URL,
		Params:     urlParams(req.URL),
		Headers:    headerRowsAll(req),
		BodyType:   req.BodyType.String(),
		Body:       req.Body,
		URLEncoded: kvFromModel(req.URLEncoded),
		BinaryPath: req.BinaryPath,
		Auth:       mcpAuth{Type: authType(req.Auth.Type), Token: req.Auth.Token, Username: req.Auth.Username, Password: req.Auth.Password},
		Cookies:    kvFromModel(req.Cookies),
	}
	for _, fp := range req.FormParts {
		typ := "text"
		if fp.Kind == model.FormPartFile {
			typ = "file"
		}
		v.FormData = append(v.FormData, mcpFormPart{Key: fp.Key, Value: fp.Value, Type: typ, FilePath: fp.FilePath, ContentType: fp.ContentType, Disabled: fp.Disabled, Description: descFromModel(fp.Description)})
	}
	if req.Method == model.MethodGraphQL {
		v.GraphQL = &mcpGraphQL{Query: req.GQLQuery, Variables: req.GQLVariables}
	}
	for _, ex := range req.Examples {
		v.Examples = append(v.Examples, ex.Name)
	}
	return v
}

func parseBodyType(s string) (model.BodyType, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "none", "":
		return model.BodyNone, nil
	case "raw", "json", "text":
		return model.BodyRaw, nil
	case "form-data", "formdata", "multipart":
		return model.BodyFormData, nil
	case "x-www-form-urlencoded", "urlencoded":
		return model.BodyURLEncoded, nil
	case "binary", "file":
		return model.BodyBinary, nil
	}
	return 0, errors.New("unknown body_type: " + s)
}

func validMethod(m string) (string, error) {
	m = strings.ToUpper(strings.TrimSpace(m))
	if m == "" {
		return "", errors.New("method must not be empty")
	}
	for _, r := range m {
		if !(r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return "", errors.New("invalid method: " + m)
		}
	}
	return m, nil
}

func applyRequestPatch(req *model.ParsedRequest, p mcpRequestPatch) error {
	if p.Method != nil {
		m, err := validMethod(*p.Method)
		if err != nil {
			return err
		}
		req.Method = m
	}
	if p.URL != nil {
		req.URL = strings.TrimSpace(*p.URL)
	}
	if p.Params != nil {
		req.URL = withURLParams(req.URL, *p.Params)
	}
	if p.Headers != nil {
		setHeaderRows(req, *p.Headers)
	}
	if p.BodyType != nil {
		bt, err := parseBodyType(*p.BodyType)
		if err != nil {
			return err
		}
		req.BodyType = bt
	}
	if p.Body != nil {
		req.Body = *p.Body
		if p.BodyType == nil && req.BodyType == model.BodyNone && *p.Body != "" {
			req.BodyType = model.BodyRaw
		}
	}
	if p.FormData != nil {
		req.FormParts = req.FormParts[:0]
		for _, fp := range *p.FormData {
			if fp.Key == "" {
				continue
			}
			kind := model.FormPartText
			switch strings.ToLower(fp.Type) {
			case "", "text":
			case "file":
				kind = model.FormPartFile
			default:
				return errors.New("form part type must be text or file")
			}
			req.FormParts = append(req.FormParts, model.ParsedFormPart{Key: fp.Key, Value: fp.Value, Kind: kind, FilePath: fp.FilePath, ContentType: fp.ContentType, Disabled: fp.Disabled, Description: descToModel(fp.Description)})
		}
		if p.BodyType == nil {
			req.BodyType = model.BodyFormData
		}
	}
	if p.URLEncoded != nil {
		req.URLEncoded = kvToModel(*p.URLEncoded)
		if p.BodyType == nil && p.FormData == nil {
			req.BodyType = model.BodyURLEncoded
		}
	}
	if p.BinaryPath != nil {
		req.BinaryPath = strings.TrimSpace(*p.BinaryPath)
		if p.BodyType == nil && req.BinaryPath != "" {
			req.BodyType = model.BodyBinary
		}
	}
	if p.Auth != nil {
		a := *p.Auth
		switch strings.ToLower(strings.TrimSpace(a.Type)) {
		case "", "inherit":
			req.Auth = model.ParsedAuth{}
			delete(req.Extras, "auth")
		case model.AuthNone, "none":
			req.Auth = model.ParsedAuth{Type: model.AuthNone}
		case "bearer":
			req.Auth = model.ParsedAuth{Type: "bearer", Token: a.Token}
		case "basic":
			req.Auth = model.ParsedAuth{Type: "basic", Username: a.Username, Password: a.Password}
		default:
			return errors.New("auth type must be inherit, noauth, bearer or basic")
		}
	}
	if p.Cookies != nil {
		cookies, err := cookiesToModel(*p.Cookies)
		if err != nil {
			return err
		}
		req.Cookies = cookies
	}
	if p.GraphQL != nil {
		req.GQLQuery = p.GraphQL.Query
		req.GQLVariables = p.GraphQL.Variables
		if p.Method == nil {
			req.Method = model.MethodGraphQL
		}
	}
	return nil
}

func (ui *AppUI) cleanLinkedTabs(node *collections.CollectionNode) map[*workspace.RequestTab]bool {
	out := map[*workspace.RequestTab]bool{}
	for _, t := range ui.Tabs {
		if t.LinkedNode == node {
			t.RefreshDirty()
			out[t] = !t.IsDirty
		}
	}
	return out
}

func (ui *AppUI) reloadLinkedTabs(node *collections.CollectionNode, clean map[*workspace.RequestTab]bool) {
	for i, t := range ui.Tabs {
		if t.LinkedNode != node {
			continue
		}
		if !clean[t] {
			t.RefreshDirty()
			continue
		}
		if !t.ViewingExample() || t.Busy() {
			if !t.ViewingExample() {
				ui.loadTabRequest(t, node.Request)
				t.Title = node.Name
				t.Examples = node.Request.Examples
			}
			t.RefreshDirty()
			continue
		}
		rt := ui.newRequestTabFor(node)
		ui.applySharedLayout(rt)
		t.CancelRequest()
		t.MarkClosed()
		if ui.TabBar != nil {
			ui.TabBar.Forget(t)
		}
		ui.Tabs[i] = rt
	}
}

func (ui *AppUI) nodeResult(n *collections.CollectionNode) map[string]any {
	out := map[string]any{
		"collection_id": n.Collection.ID,
		"path":          nodePath(n),
		"name":          n.Name,
		"kind":          nodeKind(n),
	}
	if n.Request != nil && !n.IsFolder {
		out["request"] = requestView(n.Name, n.Request)
	}
	if n.IsFolder || n.Parent == nil {
		t := treeOf(n, nodePath(n), 1)
		out["children"] = t.Children
	}
	open := -1
	for i, t := range ui.Tabs {
		if t.LinkedNode == n {
			open = i
		}
	}
	if open >= 0 {
		out["tab_index"] = open
	}
	return out
}

func (ui *AppUI) afterCollectionChange() {
	ui.updateVisibleCols()
	ui.saveState()
	if ui.Window != nil {
		ui.Window.Invalidate()
	}
}

type mcpListCollectionsArgs struct {
	CollectionID string `json:"collection_id"`
	Depth        *int   `json:"depth"`
}

type mcpCreateNodeArgs struct {
	mcpNodeRef
	mcpRequestPatch
	Name  string `json:"name"`
	Index *int   `json:"index"`
	Open  bool   `json:"open"`
}

type mcpUpdateRequestArgs struct {
	mcpNodeRef
	mcpRequestPatch
	Name *string `json:"name"`
}

type mcpRenameArgs struct {
	mcpNodeRef
	Name string `json:"name"`
}

type mcpMoveArgs struct {
	mcpNodeRef
	TargetCollectionID string   `json:"target_collection_id"`
	TargetPath         []int    `json:"target_path"`
	TargetNamePath     []string `json:"target_name_path"`
	Index              *int     `json:"index"`
}

type mcpExpandArgs struct {
	mcpNodeRef
	Expanded bool `json:"expanded"`
}

func intOr(p *int, def int) int {
	if p == nil {
		return def
	}
	return *p
}

func (ui *AppUI) registerMCPCollectionTools(s *mcp.Server) {
	mcpTool(s, "list_collections", "List collections in sidebar order with their folder/request tree (ids, paths, methods, URLs).",
		mcp.ObjectSchema(map[string]any{
			"collection_id": pStr("Only this collection (id or name)"),
			"depth":         pInt("Tree depth; 0 = collections only, default unlimited"),
		}), true, false,
		func(ctx context.Context, a mcpListCollectionsArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				depth := intOr(a.Depth, 1<<20)
				out := []mcpCollectionInfo{}
				for _, c := range ui.Collections {
					if c == nil || c.Data == nil || c.Data.Root == nil {
						continue
					}
					if a.CollectionID != "" && c.Data.ID != a.CollectionID && c.Data.Name != a.CollectionID {
						continue
					}
					info := mcpCollectionInfo{ID: c.Data.ID, Name: c.Data.Name, Separator: c.Data.IsSeparator()}
					if !info.Separator {
						info.Requests = countRequests(c.Data.Root)
						t := treeOf(c.Data.Root, []int{}, depth)
						info.Tree = &t
					}
					out = append(out, info)
				}
				return out, nil
			})
		})

	mcpTool(s, "get_node", "Get a collection, folder or request. Requests include every setting: method, URL, params, headers, body, auth, cookies, GraphQL.",
		mcp.ObjectSchema(nodeRefProps(nil), "collection_id"), true, false,
		func(ctx context.Context, a mcpNodeRef) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				n, err := ui.resolveNode(a)
				if err != nil {
					return nil, err
				}
				return ui.nodeResult(n), nil
			})
		})

	mcpTool(s, "create_collection", "Create a new empty collection at the end of the sidebar.",
		mcp.ObjectSchema(map[string]any{"name": pStr("Collection name")}, "name"), false, false,
		func(ctx context.Context, a struct {
			Name string `json:"name"`
		}) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				col := sidebar.AddCollection(ui.sidebarHost(), a.Name)
				ui.afterCollectionChange()
				return map[string]any{"collection_id": col.ID, "name": col.Name}, nil
			})
		})

	mcpTool(s, "create_folder", "Create a folder inside a collection or folder (path addresses the parent).",
		mcp.ObjectSchema(nodeRefProps(map[string]any{"name": pStr("Folder name"), "index": pInt("Position among siblings; default last")}), "collection_id", "name"), false, false,
		func(ctx context.Context, a mcpCreateNodeArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				parent, err := ui.resolveNode(a.mcpNodeRef)
				if err != nil {
					return nil, err
				}
				n := sidebar.AddChild(ui.sidebarHost(), parent, a.Name, true, nil, intOr(a.Index, -1))
				if n == nil {
					return nil, errors.New("the parent must be a collection or folder")
				}
				ui.afterCollectionChange()
				return ui.nodeResult(n), nil
			})
		})

	mcpTool(s, "create_request", "Create a request inside a collection or folder (path addresses the parent). All request settings can be given at once.",
		mcp.ObjectSchema(nodeRefProps(requestPatchProps(map[string]any{
			"name":  pStr("Request name"),
			"index": pInt("Position among siblings; default last"),
			"open":  pBool("Also open the request in a tab"),
		})), "collection_id", "name"), false, false,
		func(ctx context.Context, a mcpCreateNodeArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				parent, err := ui.resolveNode(a.mcpNodeRef)
				if err != nil {
					return nil, err
				}
				req := &model.ParsedRequest{Method: "GET", BodyType: model.BodyNone}
				if err := applyRequestPatch(req, a.mcpRequestPatch); err != nil {
					return nil, err
				}
				n := sidebar.AddChild(ui.sidebarHost(), parent, a.Name, false, req, intOr(a.Index, -1))
				if n == nil {
					return nil, errors.New("the parent must be a collection or folder")
				}
				ui.afterCollectionChange()
				if a.Open {
					ui.openRequestInTab(n)
				}
				return ui.nodeResult(n), nil
			})
		})

	mcpTool(s, "update_request", "Change a saved request: only the given fields change; lists (headers, params, cookies, form_data, urlencoded) are replaced as a whole. Open tabs without unsaved edits are refreshed.",
		mcp.ObjectSchema(nodeRefProps(requestPatchProps(map[string]any{"name": pStr("New name")})), "collection_id"), false, false,
		func(ctx context.Context, a mcpUpdateRequestArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				n, err := ui.resolveNode(a.mcpNodeRef)
				if err != nil {
					return nil, err
				}
				if n.IsFolder || n.Request == nil {
					return nil, errNotARequest
				}
				clean := ui.cleanLinkedTabs(n)
				draft := *n.Request
				draft.Headers = maps.Clone(n.Request.Headers)
				draft.FormParts = append([]model.ParsedFormPart(nil), n.Request.FormParts...)
				if err := applyRequestPatch(&draft, a.mcpRequestPatch); err != nil {
					return nil, err
				}
				*n.Request = draft
				if a.Name != nil && strings.TrimSpace(*a.Name) != "" {
					sidebar.RenameNode(ui.sidebarHost(), n, *a.Name)
				}
				n.Request.Name = n.Name
				ui.markCollectionDirty(n.Collection)
				ui.reloadLinkedTabs(n, clean)
				ui.afterCollectionChange()
				return ui.nodeResult(n), nil
			})
		})

	mcpTool(s, "rename_node", "Rename a collection, folder or request.",
		mcp.ObjectSchema(nodeRefProps(map[string]any{"name": pStr("New name")}), "collection_id", "name"), false, false,
		func(ctx context.Context, a mcpRenameArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				n, err := ui.resolveNode(a.mcpNodeRef)
				if err != nil {
					return nil, err
				}
				if !sidebar.RenameNode(ui.sidebarHost(), n, a.Name) {
					return nil, errors.New("cannot rename this node to an empty name")
				}
				ui.afterCollectionChange()
				return ui.nodeResult(n), nil
			})
		})

	mcpTool(s, "duplicate_node", "Duplicate a request, folder or whole collection (placed right after the original).",
		mcp.ObjectSchema(nodeRefProps(nil), "collection_id"), false, false,
		func(ctx context.Context, a mcpNodeRef) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				n, err := ui.resolveNode(a)
				if err != nil {
					return nil, err
				}
				dup := sidebar.DuplicateNode(ui.sidebarHost(), n)
				if dup == nil {
					return nil, errors.New("this node cannot be duplicated")
				}
				ui.afterCollectionChange()
				return ui.nodeResult(dup), nil
			})
		})

	mcpTool(s, "move_node", "Move a request or folder to another folder/collection (target_* addresses the new parent; target_path [] is the collection root) or, without target_*, reorder it inside its current parent with index.",
		mcp.ObjectSchema(nodeRefProps(map[string]any{
			"target_collection_id": pStr("Destination collection id or name; default the same collection"),
			"target_path":          pArr("Destination parent path", map[string]any{"type": "integer"}),
			"target_name_path":     pArr("Destination parent name path", map[string]any{"type": "string"}),
			"index":                pInt("Position in the destination; default last"),
		}), "collection_id"), false, false,
		func(ctx context.Context, a mcpMoveArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				n, err := ui.resolveNode(a.mcpNodeRef)
				if err != nil {
					return nil, err
				}
				target := a.TargetCollectionID
				if target == "" {
					target = n.Collection.ID
				}
				dst := n.Parent
				if dst == nil || a.TargetCollectionID != "" || a.TargetPath != nil || a.TargetNamePath != nil {
					dst, err = ui.resolveNode(mcpNodeRef{CollectionID: target, Path: a.TargetPath, NamePath: a.TargetNamePath})
					if err != nil {
						return nil, err
					}
				}
				if !sidebar.MoveNode(ui.sidebarHost(), n, dst, intOr(a.Index, -1)) {
					return nil, errors.New("cannot move there (collections move with move_collection; a node cannot move into itself or a request)")
				}
				ui.afterCollectionChange()
				return ui.nodeResult(n), nil
			})
		})

	mcpTool(s, "move_collection", "Move a collection or collection separator to a new position in the sidebar.",
		mcp.ObjectSchema(map[string]any{"collection_id": pStr(""), "index": pInt("New position")}, "collection_id", "index"), false, false,
		func(ctx context.Context, a struct {
			CollectionID string `json:"collection_id"`
			Index        int    `json:"index"`
		}) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				col, err := ui.findCollection(a.CollectionID)
				if err != nil {
					return nil, err
				}
				if !sidebar.MoveCollection(ui.sidebarHost(), col.Root, a.Index) {
					return nil, errors.New("cannot move the collection")
				}
				ui.afterCollectionChange()
				return ui.collectionOrder(), nil
			})
		})

	mcpTool(s, "reorder_collections", "Set the sidebar order of collections and separators by id; unlisted ones keep their relative order at the end.",
		mcp.ObjectSchema(map[string]any{"ids": pArr("Collection ids in the new order", map[string]any{"type": "string"})}, "ids"), false, false,
		func(ctx context.Context, a struct {
			IDs []string `json:"ids"`
		}) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				sidebar.ReorderCollections(ui.sidebarHost(), a.IDs)
				ui.afterCollectionChange()
				return ui.collectionOrder(), nil
			})
		})

	mcpTool(s, "delete_node", "Delete a request, folder, collection or collection separator. Deleting a whole collection needs an explicit path: []. Cannot be undone.",
		mcp.ObjectSchema(nodeRefProps(map[string]any{
			"path": pArr("Child indices from the collection root; [] deletes the whole collection and must be given explicitly for that", map[string]any{"type": "integer"}),
		}), "collection_id"), false, true,
		func(ctx context.Context, a mcpNodeRef) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				n, err := ui.resolveNode(a)
				if err != nil {
					return nil, err
				}
				if n.Parent == nil && !n.IsSeparator && a.Path == nil && a.NamePath == nil {
					return nil, errors.New("to delete the whole collection pass path: []")
				}
				out := map[string]any{"deleted": n.Name, "kind": nodeKind(n)}
				if n.Parent == nil && n.Collection != nil {
					out["collection_id"] = n.Collection.ID
					if n.IsSeparator {
						out["deleted"] = n.Collection.ID
					}
				} else {
					out["path"] = nodePath(n)
				}
				if !sidebar.DeleteNode(ui.sidebarHost(), n) {
					return nil, errors.New("the node is no longer in the sidebar")
				}
				ui.afterCollectionChange()
				return out, nil
			})
		})

	mcpTool(s, "add_collection_separator", "Insert a separator line into the collections list.",
		mcp.ObjectSchema(map[string]any{"after_collection_id": pStr("Insert after this collection; default at the end")}), false, false,
		func(ctx context.Context, a struct {
			After string `json:"after_collection_id"`
		}) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				var after *collections.ParsedCollection
				if a.After != "" {
					c, err := ui.findCollection(a.After)
					if err != nil {
						return nil, err
					}
					after = c
				}
				sep := sidebar.AddCollectionSeparator(ui.sidebarHost(), after)
				ui.afterCollectionChange()
				if sep == nil {
					return nil, errors.New("separator not added")
				}
				return map[string]any{"collection_id": sep.ID}, nil
			})
		})

	mcpTool(s, "set_expanded", "Expand or collapse a collection or folder in the sidebar.",
		mcp.ObjectSchema(nodeRefProps(map[string]any{"expanded": pBool("")}), "collection_id", "expanded"), false, false,
		func(ctx context.Context, a mcpExpandArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				n, err := ui.resolveNode(a.mcpNodeRef)
				if err != nil {
					return nil, err
				}
				if !n.IsFolder && n.Parent != nil {
					return nil, errors.New("only collections and folders expand")
				}
				n.Expanded = a.Expanded
				ui.afterCollectionChange()
				return map[string]any{"expanded": n.Expanded}, nil
			})
		})

	mcpTool(s, "set_all_expanded", "Expand or collapse every collection and folder.",
		mcp.ObjectSchema(map[string]any{"expanded": pBool("")}, "expanded"), false, false,
		func(ctx context.Context, a struct {
			Expanded bool `json:"expanded"`
		}) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				sidebar.SetAllExpanded(ui.sidebarHost(), a.Expanded)
				return map[string]any{"expanded": a.Expanded}, nil
			})
		})

	mcpTool(s, "export_collection", "Export a collection as Postman JSON text.",
		mcp.ObjectSchema(map[string]any{
			"collection_id": pStr(""),
			"version":       pEnum("Postman schema version, default the newest", collections.PostmanVersions...),
		}, "collection_id"), true, false,
		func(ctx context.Context, a struct {
			CollectionID string `json:"collection_id"`
			Version      string `json:"version"`
		}) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				col, err := ui.findCollection(a.CollectionID)
				if err != nil {
					return nil, err
				}
				if col.IsSeparator() {
					return nil, errors.New("a separator cannot be exported")
				}
				v := a.Version
				if v == "" {
					v = collections.PostmanVersions[len(collections.PostmanVersions)-1]
				}
				return string(collections.ExportPostman(col, v)), nil
			})
		})

	mcpTool(s, "import_collection", "Import a Postman collection (JSON text) as a new collection.",
		mcp.ObjectSchema(map[string]any{"json": pStr("Postman collection JSON")}, "json"), false, false,
		func(ctx context.Context, a struct {
			JSON string `json:"json"`
		}) (any, error) {
			id := persist.NewRandomID()
			col, err := collections.ParseCollection(bytes.NewReader([]byte(a.JSON)), id)
			if err != nil || col == nil {
				return nil, errors.New("not a valid collection")
			}
			file := filepath.Join(persist.CollectionsDir(), id+".json")
			if err := persist.AtomicWriteFile(file, []byte(a.JSON)); err != nil {
				return nil, err
			}
			out, err := ui.onUI(ctx, func() (any, error) {
				ui.Collections = append(ui.Collections, &collections.CollectionUI{Data: col})
				ui.relinkTabs()
				ui.afterCollectionChange()
				return map[string]any{"collection_id": col.ID, "name": col.Name, "requests": countRequests(col.Root)}, nil
			})
			if err != nil {
				_ = os.Remove(file)
			}
			return out, err
		})

	ui.registerMCPTabTools(s)
}

func (ui *AppUI) collectionOrder() []map[string]any {
	out := []map[string]any{}
	for _, c := range ui.Collections {
		if c == nil || c.Data == nil {
			continue
		}
		out = append(out, map[string]any{"collection_id": c.Data.ID, "name": c.Data.Name, "separator": c.Data.IsSeparator()})
	}
	return out
}
