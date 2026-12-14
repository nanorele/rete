package collections

import (
	"encoding/json"
	"image"
	"io"
	"strconv"
	"strings"
	"time"

	"rete/internal/model"
	"rete/internal/persist"
	"rete/internal/ui/widgets"
	"rete/pkg/textutil"

	"github.com/nanorele/gio/gesture"
	"github.com/nanorele/gio/widget"
)

type CollectionNode struct {
	Name        string
	IsFolder    bool
	IsSeparator bool
	Request     *model.ParsedRequest
	Children    []*CollectionNode
	Expanded    bool
	Depth       int
	Parent      *CollectionNode
	Collection  *ParsedCollection

	Extras map[string]json.RawMessage

	skippedItems []json.RawMessage

	MenuBtn      widget.Clickable
	MenuOpen     bool
	MenuBtnWidth int
	AddReqBtn    widget.Clickable
	AddFldBtn    widget.Clickable
	EditBtn      widget.Clickable
	DupBtn       widget.Clickable
	DelBtn       widget.Clickable
	SepBtn       widget.Clickable
	ExportBtn    widget.Clickable
	ExportFmtBtn widget.Clickable
	ExportVerBtn [2]widget.Clickable
	SubMenu      widgets.MenuTreeState

	IsRenaming      bool
	OpenAfterRename bool
	RenamingFocused bool
	NameEditor      widget.Editor

	LastClickAt time.Time

	NameLeftPx      int
	NameWidthPx     int
	RowHeightPx     int
	ContentHeightPx int

	Drag          gesture.Drag
	StickyClick   widget.Clickable
	StickyMenuBtn widget.Clickable
	CtxMenu       struct {
		AtPointer bool
		Pos       image.Point
	}

	RowHovered    bool
	MenuHovered   bool
	StickyHovered bool

	StickyArmed       bool
	StickyArmedFirst  int
	StickyArmedOffset int
}

type ParsedCollection struct {
	ID   string
	Name string
	Root *CollectionNode

	InfoExtras map[string]json.RawMessage

	TopExtras map[string]json.RawMessage

	Rev uint64
}

type CollectionUI struct {
	Data *ParsedCollection
}

func isExampleItem(raw json.RawMessage) bool {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return false
	}
	if _, ok := fields["originalRequest"]; ok {
		return true
	}
	if _, ok := fields["_postman_previewlanguage"]; ok {
		return true
	}
	if _, ok := fields["responseTime"]; ok {
		return true
	}
	if v, ok := fields["_apidog_type"]; ok {
		var s string
		if json.Unmarshal(v, &s) == nil {
			s = strings.ToLower(s)
			if s == "example" || s == "case" || s == "apicase" {
				return true
			}
		}
	}

	if _, hasCode := fields["code"]; hasCode {
		if _, hasBody := fields["body"]; hasBody {
			return true
		}
	}
	return false
}

func formPartSrcPath(src any) string {
	switch v := src.(type) {
	case string:
		return v
	case []any:
		for _, e := range v {
			if s, ok := e.(string); ok && s != "" {
				return s
			}
		}
	case []string:
		for _, s := range v {
			if s != "" {
				return s
			}
		}
	}
	return ""
}

func NodePathFrom(root *CollectionNode, target *CollectionNode) []int {
	if root == nil || target == nil || root == target {
		return nil
	}
	var depth int
	for cur := target; cur != nil && cur != root; cur = cur.Parent {
		depth++
	}
	path := make([]int, depth)
	cur := target
	for i := depth - 1; i >= 0; i-- {
		parent := cur.Parent
		if parent == nil {
			return nil
		}
		found := -1
		for j, c := range parent.Children {
			if c == cur {
				found = j
				break
			}
		}
		if found < 0 {
			return nil
		}
		path[i] = found
		cur = parent
	}
	return path
}

func NodeAtPath(root *CollectionNode, path []int) *CollectionNode {
	if root == nil {
		return nil
	}
	cur := root
	for _, idx := range path {
		if idx < 0 || idx >= len(cur.Children) {
			return nil
		}
		cur = cur.Children[idx]
	}
	return cur
}

func CloneNode(node *CollectionNode, parent *CollectionNode) *CollectionNode {
	return cloneNode(node, parent, true)
}

func cloneNode(node *CollectionNode, parent *CollectionNode, addSuffix bool) *CollectionNode {
	name := node.Name
	if addSuffix {
		name += " Copy"
	}
	dup := &CollectionNode{
		Name:       name,
		IsFolder:   node.IsFolder,
		Expanded:   node.Expanded,
		Depth:      node.Depth,
		Parent:     parent,
		Collection: node.Collection,
	}
	dup.NameEditor.SingleLine = true
	dup.NameEditor.Submit = true

	if len(node.Extras) > 0 {
		dup.Extras = make(map[string]json.RawMessage, len(node.Extras))
		for k, v := range node.Extras {
			cp := append(json.RawMessage(nil), v...)
			dup.Extras[k] = cp
		}
	}
	if len(node.skippedItems) > 0 {
		dup.skippedItems = make([]json.RawMessage, len(node.skippedItems))
		for i, it := range node.skippedItems {
			dup.skippedItems[i] = append(json.RawMessage(nil), it...)
		}
	}

	if node.Request != nil {
		dup.Request = &model.ParsedRequest{
			Name:       dup.Name,
			Method:     node.Request.Method,
			URL:        node.Request.URL,
			Body:       node.Request.Body,
			BodyType:   node.Request.BodyType,
			BinaryPath: node.Request.BinaryPath,
			Auth:       node.Request.Auth,

			GQLQuery:     node.Request.GQLQuery,
			GQLVariables: node.Request.GQLVariables,
		}
		if len(node.Request.Cookies) > 0 {
			dup.Request.Cookies = append([]model.ParsedKV(nil), node.Request.Cookies...)
		}
		dup.Request.Headers = make(map[string]string)
		for k, v := range node.Request.Headers {
			dup.Request.Headers[k] = v
		}
		if len(node.Request.FormParts) > 0 {
			dup.Request.FormParts = append([]model.ParsedFormPart(nil), node.Request.FormParts...)
		}
		if len(node.Request.URLEncoded) > 0 {
			dup.Request.URLEncoded = append([]model.ParsedKV(nil), node.Request.URLEncoded...)
		}
		if len(node.Request.RawURL) > 0 {
			dup.Request.RawURL = append(json.RawMessage(nil), node.Request.RawURL...)
		}
		if len(node.Request.RawHeaders) > 0 {
			dup.Request.RawHeaders = append(json.RawMessage(nil), node.Request.RawHeaders...)
		}
		if len(node.Request.Extras) > 0 {
			dup.Request.Extras = make(map[string]json.RawMessage, len(node.Request.Extras))
			for k, v := range node.Request.Extras {
				dup.Request.Extras[k] = append(json.RawMessage(nil), v...)
			}
		}
		if len(node.Request.BodyExtras) > 0 {
			dup.Request.BodyExtras = make(map[string]json.RawMessage, len(node.Request.BodyExtras))
			for k, v := range node.Request.BodyExtras {
				dup.Request.BodyExtras[k] = append(json.RawMessage(nil), v...)
			}
		}
		if len(node.Request.Examples) > 0 {
			dup.Request.Examples = append([]model.ParsedExample(nil), node.Request.Examples...)
		}
	}

	for _, child := range node.Children {
		dup.Children = append(dup.Children, cloneNode(child, dup, false))
	}
	return dup
}

func CollectSubtree(node *CollectionNode) map[*CollectionNode]struct{} {
	seen := make(map[*CollectionNode]struct{})
	var walk func(*CollectionNode)
	walk = func(n *CollectionNode) {
		if n == nil {
			return
		}
		if _, ok := seen[n]; ok {
			return
		}
		seen[n] = struct{}{}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(node)
	return seen
}

func AssignParents(node *CollectionNode, parent *CollectionNode, col *ParsedCollection) {
	node.Parent = parent
	node.Collection = col
	node.NameEditor.SingleLine = true
	node.NameEditor.Submit = true
	for _, child := range node.Children {
		AssignParents(child, node, col)
	}
}

func ParseCollection(r io.Reader, id string) (*ParsedCollection, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}

	var top map[string]json.RawMessage
	if err := json.Unmarshal(data, &top); err != nil {
		return nil, err
	}
	if len(top) == 0 {
		return nil, io.ErrUnexpectedEOF
	}

	col := &ParsedCollection{
		ID:         id,
		InfoExtras: map[string]json.RawMessage{},
		TopExtras:  map[string]json.RawMessage{},
	}

	var rawItems []json.RawMessage
	for k, v := range top {
		switch k {
		case "info":
			var info map[string]json.RawMessage
			if err := json.Unmarshal(v, &info); err == nil {
				for ik, iv := range info {
					if ik == "name" {
						var s string
						_ = json.Unmarshal(iv, &s)
						col.Name = textutil.SanitizeText(s)
					} else {
						col.InfoExtras[ik] = iv
					}
				}
			} else {
				col.TopExtras[k] = v
			}
		case "item":
			_ = json.Unmarshal(v, &rawItems)
		default:
			col.TopExtras[k] = v
		}
	}

	if col.Name == "" && len(rawItems) == 0 {
		return nil, io.ErrUnexpectedEOF
	}
	if col.Name == "" {
		col.Name = "Imported Collection"
	}

	root := &CollectionNode{
		Name:     col.Name,
		IsFolder: true,
		Depth:    0,
		Expanded: true,
	}
	root.NameEditor.SingleLine = true
	root.NameEditor.Submit = true
	for _, raw := range rawItems {
		if isExampleItem(raw) {
			root.skippedItems = append(root.skippedItems, raw)
			continue
		}
		if child := parseItemRaw(raw, 1); child != nil {
			root.Children = append(root.Children, child)
		}
	}
	col.Root = root
	AssignParents(root, nil, col)
	return col, nil
}

func parseItemRaw(raw json.RawMessage, depth int) *CollectionNode {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil
	}
	node := &CollectionNode{Depth: depth, Extras: map[string]json.RawMessage{}}
	node.NameEditor.SingleLine = true
	node.NameEditor.Submit = true

	requestPresent := false
	if v, ok := fields["request"]; ok && len(v) > 0 && string(v) != "null" {
		requestPresent = true
	}
	_, hasRequestKey := fields["request"]
	_, hasItemKey := fields["item"]
	if v, ok := fields["name"]; ok {
		var s string
		_ = json.Unmarshal(v, &s)
		node.Name = textutil.SanitizeText(s)
	}
	for k, v := range fields {
		switch k {
		case "name":
		case "item":
			if requestPresent {

				node.Extras[k] = v
				continue
			}
			var children []json.RawMessage
			if err := json.Unmarshal(v, &children); err == nil {
				node.IsFolder = true
				for _, c := range children {
					if isExampleItem(c) {
						node.skippedItems = append(node.skippedItems, c)
						continue
					}
					if child := parseItemRaw(c, depth+1); child != nil {
						node.Children = append(node.Children, child)
					}
				}
			}
		case "request":
			if len(v) > 0 && string(v) != "null" {
				node.Request = parseRequestRaw(v, node.Name)
			}
		default:
			node.Extras[k] = v
		}
	}
	if node.Request == nil && !node.IsFolder && len(node.Children) == 0 {
		switch {
		case hasRequestKey:
			node.Request = &model.ParsedRequest{
				Name:    node.Name,
				Method:  "GET",
				Headers: map[string]string{},
				Extras:  map[string]json.RawMessage{},
			}
		case hasItemKey:
			node.IsFolder = true
		default:
			node.IsFolder = true
		}
	}
	if node.Request != nil {
		node.Request.Examples = parseExamples(fields)
	}
	return node
}

func parseExamples(fields map[string]json.RawMessage) []model.ParsedExample {
	var raws []json.RawMessage
	if v, ok := fields["response"]; ok {
		var arr []json.RawMessage
		if json.Unmarshal(v, &arr) == nil {
			raws = append(raws, arr...)
		}
	}
	if v, ok := fields["item"]; ok {
		var arr []json.RawMessage
		if json.Unmarshal(v, &arr) == nil {
			for _, c := range arr {
				if isExampleItem(c) {
					raws = append(raws, c)
				}
			}
		}
	}
	if len(raws) == 0 {
		return nil
	}
	out := make([]model.ParsedExample, 0, len(raws))
	for _, raw := range raws {
		if ex := parseExampleRaw(raw); ex != nil {
			out = append(out, *ex)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func parseExampleRaw(raw json.RawMessage) *model.ParsedExample {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return nil
	}
	ex := &model.ParsedExample{Headers: map[string]string{}}
	if v, ok := fields["name"]; ok {
		var s string
		_ = json.Unmarshal(v, &s)
		ex.Name = textutil.SanitizeText(s)
	}
	if v, ok := fields["originalRequest"]; ok && len(v) > 0 && string(v) != "null" {
		if req := parseRequestRaw(v, ex.Name); req != nil {
			ex.Method = req.Method
			ex.URL = req.URL
			ex.Body = req.Body
			ex.Headers = req.Headers
			ex.BodyType = req.BodyType
			ex.FormParts = req.FormParts
			ex.URLEncoded = req.URLEncoded
			ex.BinaryPath = req.BinaryPath
		}
	}
	if v, ok := fields["status"]; ok {
		var s string
		_ = json.Unmarshal(v, &s)
		ex.Status = textutil.SanitizeText(s)
	}
	if v, ok := fields["code"]; ok {
		_ = json.Unmarshal(v, &ex.Code)
	}
	if v, ok := fields["body"]; ok {
		var s string
		_ = json.Unmarshal(v, &s)
		ex.RespBody = textutil.SanitizeText(s)
	}
	if ex.Name == "" {
		if ex.Code != 0 {
			ex.Name = "Example " + strconv.Itoa(ex.Code)
		} else {
			ex.Name = "Example"
		}
	}
	return ex
}

func parseRequestRaw(raw json.RawMessage, name string) *model.ParsedRequest {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {

		var s string
		if jerr := json.Unmarshal(raw, &s); jerr == nil && s != "" {
			return &model.ParsedRequest{
				Name:    name,
				Method:  "GET",
				URL:     textutil.SanitizeText(s),
				Headers: map[string]string{},
				Extras:  map[string]json.RawMessage{},
			}
		}
		return nil
	}
	req := &model.ParsedRequest{
		Name:    name,
		Method:  "GET",
		Headers: map[string]string{},
		Extras:  map[string]json.RawMessage{},
	}
	for k, v := range fields {
		switch k {
		case "method":
			var s string
			_ = json.Unmarshal(v, &s)
			if s != "" && req.Method != model.MethodGraphQL {
				req.Method = textutil.SanitizeText(s)
			}
		case "url":
			req.URL, req.RawURL = parseURL(v)
		case "header":
			req.Headers, req.RawHeaders = parseHeaderArray(v)
		case "body":
			parseBodyInto(v, req)
		case "auth":
			if a, ok := parseAuth(v); ok {
				req.Auth = a
			} else {
				req.Extras[k] = v
			}
		case "_rete_cookies":
			req.Cookies = parseCookies(v)
		default:
			req.Extras[k] = v
		}
	}
	return req
}

func parseURL(raw json.RawMessage) (string, json.RawMessage) {
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return textutil.SanitizeText(s), nil
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err == nil && obj != nil {
		rs, _ := obj["raw"].(string)
		if rs == "" {
			rs = persist.URLFromObject(obj)
		}
		return textutil.SanitizeText(rs), raw
	}
	return "", nil
}

type headerRow struct {
	key, value string
	disabled   bool
}

func parseHeaderArray(raw json.RawMessage) (map[string]string, json.RawMessage) {
	headers := map[string]string{}
	rows, textForm, ok := headerRows(raw)
	if !ok {
		return headers, nil
	}
	for _, row := range rows {
		if row.disabled {
			continue
		}
		if k := strings.TrimSpace(textutil.SanitizeText(row.key)); k != "" {
			headers[k] = strings.TrimSpace(textutil.SanitizeText(row.value))
		}
	}
	if !textForm {
		return headers, raw
	}
	arr := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		item := map[string]any{"key": row.key, "value": row.value}
		if row.disabled {
			item["disabled"] = true
		}
		arr = append(arr, item)
	}
	data, err := json.Marshal(arr)
	if err != nil {
		return headers, nil
	}
	return headers, data
}

func headerRows(raw json.RawMessage) (rows []headerRow, textForm, ok bool) {
	var arr []json.RawMessage
	if err := json.Unmarshal(raw, &arr); err != nil {
		var text string
		if json.Unmarshal(raw, &text) != nil {
			return nil, false, false
		}
		return headerLines(nil, text), true, true
	}
	for _, elem := range arr {
		var h map[string]json.RawMessage
		if err := json.Unmarshal(elem, &h); err != nil {
			var text string
			if json.Unmarshal(elem, &text) != nil {
				return nil, false, false
			}
			textForm = true
			rows = headerLines(rows, text)
			continue
		}
		var row headerRow
		_ = json.Unmarshal(h["key"], &row.key)
		_ = json.Unmarshal(h["value"], &row.value)
		if d, found := h["disabled"]; found {
			_ = json.Unmarshal(d, &row.disabled)
		}
		rows = append(rows, row)
	}
	return rows, textForm, true
}

func headerLines(rows []headerRow, text string) []headerRow {
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		disabled := strings.HasPrefix(line, "//")
		if disabled {
			line = strings.TrimSpace(strings.TrimPrefix(line, "//"))
		}
		k, v, _ := strings.Cut(line, ":")
		k = strings.TrimSpace(textutil.SanitizeText(k))
		if k == "" {
			continue
		}
		rows = append(rows, headerRow{key: k, value: strings.TrimSpace(textutil.SanitizeText(v)), disabled: disabled})
	}
	return rows
}

func parseAuth(raw json.RawMessage) (model.ParsedAuth, bool) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		return model.ParsedAuth{}, false
	}
	var typ string
	_ = json.Unmarshal(obj["type"], &typ)
	switch typ {
	case model.AuthNone:
		return model.ParsedAuth{Type: model.AuthNone}, true
	case "bearer":
		return model.ParsedAuth{Type: "bearer", Token: authParamValue(obj["bearer"], "token")}, true
	case "basic":
		return model.ParsedAuth{
			Type:     "basic",
			Username: authParamValue(obj["basic"], "username"),
			Password: authParamValue(obj["basic"], "password"),
		}, true
	}
	return model.ParsedAuth{}, false
}

func authParamValue(raw json.RawMessage, key string) string {
	var arr []map[string]json.RawMessage
	if err := json.Unmarshal(raw, &arr); err != nil {
		var obj map[string]json.RawMessage
		if json.Unmarshal(raw, &obj) != nil {
			return ""
		}
		var v string
		_ = json.Unmarshal(obj[key], &v)
		return textutil.SanitizeText(v)
	}
	for _, m := range arr {
		var k string
		_ = json.Unmarshal(m["key"], &k)
		if k == key {
			var v string
			_ = json.Unmarshal(m["value"], &v)
			return textutil.SanitizeText(v)
		}
	}
	return ""
}

func parseCookies(raw json.RawMessage) []model.ParsedKV {
	var arr []model.ExtKVPart
	if err := json.Unmarshal(raw, &arr); err != nil {
		return nil
	}
	out := make([]model.ParsedKV, 0, len(arr))
	for _, kv := range arr {
		k := strings.TrimSpace(textutil.SanitizeText(kv.Key))
		if k == "" {
			continue
		}
		out = append(out, model.ParsedKV{Key: k, Value: textutil.SanitizeText(kv.Value)})
	}
	return out
}

func parseBodyInto(raw json.RawMessage, req *model.ParsedRequest) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return
	}
	req.BodyExtras = map[string]json.RawMessage{}
	var modeStr string
	hasMode := false
	var graphql json.RawMessage
	for k, v := range fields {
		switch k {
		case "graphql":
			graphql = v
		case "mode":
			_ = json.Unmarshal(v, &modeStr)
			hasMode = true
		case "raw":
			var s string
			_ = json.Unmarshal(v, &s)
			req.Body = textutil.SanitizeText(s)
		case "urlencoded":
			var arr []model.ExtKVPart
			if err := json.Unmarshal(v, &arr); err == nil {
				for _, kv := range arr {
					req.URLEncoded = append(req.URLEncoded, model.ParsedKV{
						Key:         strings.TrimSpace(textutil.SanitizeText(kv.Key)),
						Value:       textutil.SanitizeText(kv.Value),
						Disabled:    kv.Disabled,
						Description: rawPartField(kv.Description),
					})
				}
			}
		case "formdata":
			var arr []model.ExtFormPart
			if err := json.Unmarshal(v, &arr); err == nil {
				for _, fp := range arr {
					part := model.ParsedFormPart{
						Key:         strings.TrimSpace(textutil.SanitizeText(fp.Key)),
						Value:       textutil.SanitizeText(fp.Value),
						Disabled:    fp.Disabled,
						ContentType: partContentType(fp.ContentType),
						Description: rawPartField(fp.Description),
					}
					if strings.EqualFold(fp.Type, "file") {
						part.Kind = model.FormPartFile
						part.FilePath = formPartSrcPath(fp.Src)
					}
					req.FormParts = append(req.FormParts, part)
				}
			}
		case "file":
			var f model.ExtBodyFile
			if err := json.Unmarshal(v, &f); err == nil {
				req.BinaryPath = textutil.SanitizeText(f.Src)
			}
		default:
			req.BodyExtras[k] = v
		}
	}
	if !hasMode {
		switch {
		case req.Body != "":
			modeStr = "raw"
		case len(req.URLEncoded) > 0:
			modeStr = "urlencoded"
		case len(req.FormParts) > 0:
			modeStr = "formdata"
		case req.BinaryPath != "":
			modeStr = "file"
		}
	}
	if modeStr == "graphql" {
		req.Method = model.MethodGraphQL
		req.GQLQuery, req.GQLVariables = parseGraphQLBody(graphql)
		req.BodyType = model.BodyRaw
		return
	}
	if graphql != nil {
		req.BodyExtras["graphql"] = graphql
	}
	req.BodyType = model.BodyTypeFromMode(modeStr)
}

func rawPartField(raw json.RawMessage) string {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return ""
	}
	return s
}

func partContentType(raw json.RawMessage) string {
	var s string
	if len(raw) == 0 || json.Unmarshal(raw, &s) != nil {
		return ""
	}
	return strings.TrimSpace(textutil.SanitizeText(s))
}

func parseGraphQLBody(raw json.RawMessage) (query, variables string) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return "", ""
	}
	_ = json.Unmarshal(fields["query"], &query)
	if v := fields["variables"]; len(v) > 0 {
		if err := json.Unmarshal(v, &variables); err != nil {
			variables = string(v)
		}
	}
	return textutil.SanitizeText(query), textutil.SanitizeText(variables)
}

func (c *ParsedCollection) IsSeparator() bool {
	return c != nil && c.Root != nil && c.Root.IsSeparator
}

func NewSeparator(id string) *CollectionUI {
	if id == "" {
		id = persist.NewSeparatorID()
	}
	root := &CollectionNode{IsSeparator: true, Depth: 0}
	root.NameEditor.SingleLine = true
	root.NameEditor.Submit = true
	col := &ParsedCollection{ID: id, Root: root}
	root.Collection = col
	return &CollectionUI{Data: col}
}
