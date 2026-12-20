package ui

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"

	harui "rete/internal/ui/har"
	"rete/pkg/har"
	"rete/pkg/mcp"
)

const (
	mcpHARListLimit = 100
	mcpHARMaxFile   = 512 << 20
)

type mcpHARLoadArgs struct {
	Path    string `json:"path"`
	Content string `json:"content"`
	Name    string `json:"name"`
	Show    *bool  `json:"show"`
}

type mcpHARListArgs struct {
	PageID string `json:"page_id"`
	Filter string `json:"filter"`
	Offset int    `json:"offset"`
	Limit  int    `json:"limit"`
}

type mcpHAREntryArgs struct {
	Index        int `json:"index"`
	MaxBodyBytes int `json:"max_body_bytes"`
}

type mcpHARSelectArgs struct {
	Entry   *int    `json:"entry"`
	File    *int    `json:"file"`
	PageID  *string `json:"page_id"`
	View    string  `json:"view"`
	Inspect string  `json:"inspect"`
	Show    *bool   `json:"show"`
}

type mcpHARExportArgs struct {
	Dir     string `json:"dir"`
	ZipPath string `json:"zip_path"`
	HARPath string `json:"har_path"`
	Entries []int  `json:"entries"`
}

type mcpPair struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

func harPairs(hs []har.Header) []mcpPair {
	out := make([]mcpPair, len(hs))
	for i, h := range hs {
		out[i] = mcpPair{h.Name, h.Value}
	}
	return out
}

func pageWindow(n, offset, limit, def int) (int, int) {
	if limit <= 0 {
		limit = def
	}
	offset = min(max(offset, 0), n)
	return offset, offset + min(limit, n-offset)
}

func (ui *AppUI) harDoc() (*har.HAR, error) {
	if ui.HARView.Doc == nil {
		return nil, harui.ErrNoDocument
	}
	return ui.HARView.Doc, nil
}

func (ui *AppUI) showHAR(show *bool) {
	if !boolOr(show, true) {
		return
	}
	if ui.SettingsOpen {
		ui.toggleSettings()
	}
	ui.SetSidebarSection("har")
	ui.saveState()
}

func (ui *AppUI) harInfo() map[string]any {
	st := &ui.HARView
	out := map[string]any{"loaded": st.Doc != nil}
	if st.Banner != "" {
		out["banner"] = st.Banner
		out["banner_error"] = st.BannerErr
	}
	if st.Doc == nil {
		return out
	}
	s := st.Doc.Summary()
	pages := make([]map[string]any, len(st.Doc.Pages))
	for i, p := range st.Doc.Pages {
		pages[i] = map[string]any{"id": p.ID, "title": p.Title, "started": p.StartedDateTime, "requests": st.PageRequests(p.ID)}
	}
	counts := func(cs []har.Count) map[string]int {
		m := make(map[string]int, len(cs))
		for _, c := range cs {
			m[c.Label] = c.Count
		}
		return m
	}
	out["source"] = st.Source
	out["view"] = st.ViewName()
	out["selected_entry"] = st.SelReq
	out["selected_file"] = st.SelFile
	out["selected_page"] = st.SelPageID
	out["summary"] = map[string]any{
		"version": s.Version, "creator": strings.TrimSpace(s.CreatorName + " " + s.CreatorVersion),
		"browser": strings.TrimSpace(s.BrowserName + " " + s.BrowserVersion),
		"pages":   s.PageCount, "entries": s.EntryCount, "files": len(st.Resources), "body_bytes": s.TotalBodyBytes,
		"first_started": s.FirstStarted, "last_started": s.LastStarted,
		"methods": counts(s.Methods), "statuses": counts(s.Statuses), "mime_types": counts(s.MimeTypes),
	}
	out["pages"] = pages
	return out
}

func harEntryRow(i int, e *har.Entry) map[string]any {
	row := map[string]any{
		"index": i, "method": e.Request.Method, "url": e.Request.URL, "status": e.Response.Status,
		"mime": e.ContentType(), "size": e.Response.Content.Size, "time_ms": e.Time, "started": e.StartedDateTime,
	}
	if e.PageRef != "" {
		row["page_id"] = e.PageRef
	}
	if e.IsWebSocket() {
		row["websocket"] = true
	}
	return row
}

func harEntryRows(doc *har.HAR, idx []int, a mcpHARListArgs) map[string]any {
	var match []int
	for _, i := range idx {
		e := &doc.Entries[i]
		if a.PageID != "" && e.PageRef != a.PageID {
			continue
		}
		if !harui.EntryMatches(e, a.Filter) {
			continue
		}
		match = append(match, i)
	}
	from, to := pageWindow(len(match), a.Offset, a.Limit, mcpHARListLimit)
	rows := make([]map[string]any, 0, to-from)
	for _, i := range match[from:to] {
		rows = append(rows, harEntryRow(i, &doc.Entries[i]))
	}
	return map[string]any{"total": len(match), "offset": from, "entries": rows}
}

func harEntryDetail(i int, e *har.Entry, limit int) map[string]any {
	limit = clampBody(limit)
	req := map[string]any{
		"method": e.Request.Method, "url": e.Request.URL, "http_version": e.Request.HTTPVersion,
		"headers": harPairs(e.Request.Headers), "query": harPairs(e.Request.QueryString),
	}
	if e.Request.PostData.Text != "" {
		body, cut := truncRunes(e.Request.PostData.Text, limit)
		req["body"] = body
		req["body_mime"] = e.Request.PostData.MimeType
		if cut {
			req["body_truncated"] = true
		}
	}
	resp := map[string]any{
		"status": e.Response.Status, "status_text": e.Response.StatusText, "http_version": e.Response.HTTPVersion,
		"headers": harPairs(e.Response.Headers), "mime": e.Response.Content.MimeType, "size": e.Response.Content.Size,
	}
	if e.Response.RedirectURL != "" {
		resp["redirect_url"] = e.Response.RedirectURL
	}
	if data, present, err := e.DecodeBody(); present {
		if err != nil {
			data = []byte(e.Response.Content.Text)
		}
		putBody(resp, data, e.Response.Content.MimeType, limit)
	}
	out := map[string]any{
		"index": i, "started": e.StartedDateTime, "time_ms": e.Time, "request": req, "response": resp,
	}
	if e.PageRef != "" {
		out["page_id"] = e.PageRef
	}
	if e.ServerIPAddress != "" {
		out["server_ip"] = e.ServerIPAddress
	}
	if len(e.WebSocketMessages) > 0 {
		msgs := make([]map[string]any, len(e.WebSocketMessages))
		for j, m := range e.WebSocketMessages {
			data, cut := truncRunes(m.Data, limit)
			msg := map[string]any{"sent": m.Sent(), "time": m.Time, "opcode": m.Opcode, "data": data}
			if m.Binary() {
				msg["data_encoding"] = "base64"
			}
			if cut {
				msg["truncated"] = true
			}
			msgs[j] = msg
		}
		out["websocket_messages"] = msgs
	}
	return out
}

func putBody(out map[string]any, data []byte, mime string, limit int) {
	out["body_bytes"] = len(data)
	data, cut := cutBytes(data, limit)
	if cut {
		out["body_truncated"] = true
	}
	body, enc := encodeBody(data, mime)
	out["body"] = body
	if enc != "" {
		out["body_encoding"] = enc
	}
}

func harFileRow(i int, r har.Resource) map[string]any {
	return map[string]any{
		"index": i, "entry": r.EntryIndex, "url": r.URL, "host": r.Host, "path": r.ZipPath,
		"mime": r.MimeType, "method": r.Method, "status": r.Status, "size": r.Size,
	}
}

func readHARInput(a mcpHARLoadArgs) ([]byte, string, error) {
	switch {
	case a.Content != "" && a.Path != "":
		return nil, "", errors.New("give path or content, not both")
	case a.Content != "":
		name := strings.TrimSpace(a.Name)
		if name == "" {
			name = "archive.har"
		}
		return []byte(a.Content), name, nil
	case strings.TrimSpace(a.Path) != "":
		p := strings.TrimSpace(strings.Trim(a.Path, `"`))
		fi, err := os.Stat(p)
		if err != nil {
			return nil, "", err
		}
		if fi.IsDir() {
			return nil, "", errors.New("path is a folder")
		}
		if fi.Size() > mcpHARMaxFile {
			return nil, "", errors.New("the file is larger than 512 MiB")
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return nil, "", err
		}
		name := strings.TrimSpace(a.Name)
		if name == "" {
			name = harui.BaseName(p)
		}
		return data, name, nil
	}
	return nil, "", errors.New("give path or content")
}

func subsetHAR(doc *har.HAR, entries []int) (*har.HAR, error) {
	if len(entries) == 0 {
		return doc, nil
	}
	out := *doc
	out.Entries = make([]har.Entry, 0, len(entries))
	for _, i := range entries {
		if i < 0 || i >= len(doc.Entries) {
			return nil, harui.ErrEntryRange
		}
		out.Entries = append(out.Entries, doc.Entries[i])
	}
	return &out, nil
}

func writeHARExport(a mcpHARExportArgs, doc *har.HAR, resources []har.Resource) (map[string]any, error) {
	given := 0
	for _, s := range []string{a.Dir, a.ZipPath, a.HARPath} {
		if strings.TrimSpace(s) != "" {
			given++
		}
	}
	if given != 1 {
		return nil, errors.New("give exactly one of dir, zip_path or har_path")
	}
	a.Dir, a.ZipPath, a.HARPath = strings.TrimSpace(a.Dir), strings.TrimSpace(a.ZipPath), strings.TrimSpace(a.HARPath)
	switch {
	case a.HARPath != "":
		sub, err := subsetHAR(doc, a.Entries)
		if err != nil {
			return nil, err
		}
		data, err := har.Marshal(sub)
		if err != nil {
			return nil, err
		}
		if err := os.WriteFile(strings.TrimSpace(a.HARPath), data, 0o644); err != nil {
			return nil, err
		}
		return map[string]any{"written": a.HARPath, "entries": len(sub.Entries), "bytes": len(data)}, nil
	case a.ZipPath != "":
		var buf bytes.Buffer
		n, err := har.WriteZip(&buf, resources)
		if err != nil {
			return nil, err
		}
		if err := os.WriteFile(strings.TrimSpace(a.ZipPath), buf.Bytes(), 0o644); err != nil {
			return nil, err
		}
		return map[string]any{"written": a.ZipPath, "files": n, "total": len(resources)}, nil
	}
	n, err := har.WriteDirOS(strings.TrimSpace(a.Dir), resources)
	out := map[string]any{"written": a.Dir, "files": n, "total": len(resources)}
	if err != nil {
		if n == 0 {
			return nil, err
		}
		out["first_error"] = err.Error()
	}
	return out, nil
}

func (ui *AppUI) registerMCPHARTools(s *mcp.Server) {
	mcpTool(s, "har_load", "Open a HAR file in the HAR viewer section (replaces the one shown). Give a file path or the HAR JSON as content.",
		mcp.ObjectSchema(map[string]any{
			"path":    pStr("HAR file path"),
			"content": pStr("HAR JSON text"),
			"name":    pStr("Name shown for content; default the file name"),
			"show":    pBool("Switch to the HAR section (default true)"),
		}), false, false,
		func(ctx context.Context, a mcpHARLoadArgs) (any, error) {
			data, name, err := readHARInput(a)
			if err != nil {
				return nil, err
			}
			prep, err := harui.Prepare(data)
			if err != nil {
				return nil, err
			}
			return ui.onUI(ctx, func() (any, error) {
				ui.HARView.LoadPrepared(prep, name)
				ui.showHAR(a.Show)
				ui.Window.Invalidate()
				return ui.harInfo(), nil
			})
		})

	mcpTool(s, "har_info", "What the HAR viewer shows: file name, summary (counts by method, status and MIME type, time range), pages with request counts and the current selection.",
		mcp.ObjectSchema(nil), true, false,
		func(ctx context.Context, _ struct{}) (any, error) {
			return ui.onUI(ctx, func() (any, error) { return ui.harInfo(), nil })
		})

	mcpTool(s, "har_list_entries", "List requests of the loaded HAR file (index, method, URL, status, MIME type, size, time). filter matches URL, method, status or MIME type like the viewer's filter.",
		mcp.ObjectSchema(map[string]any{
			"page_id": pStr("Only entries of this page"),
			"filter":  pStr("Text filter"),
			"offset":  pInt(""),
			"limit":   pInt("Default 100"),
		}), true, false,
		func(ctx context.Context, a mcpHARListArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				doc, err := ui.harDoc()
				if err != nil {
					return nil, err
				}
				idx := make([]int, len(doc.Entries))
				for i := range idx {
					idx[i] = i
				}
				return harEntryRows(doc, idx, a), nil
			})
		})

	mcpTool(s, "har_get_entry", "Get one HAR entry: request and response headers, bodies (binary as base64), timing and WebSocket messages.",
		mcp.ObjectSchema(map[string]any{"index": pInt("Entry index"), "max_body_bytes": pInt("Default 1 MiB, max 32 MiB")}, "index"), true, false,
		func(ctx context.Context, a mcpHAREntryArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				doc, err := ui.harDoc()
				if err != nil {
					return nil, err
				}
				if a.Index < 0 || a.Index >= len(doc.Entries) {
					return nil, harui.ErrEntryRange
				}
				return harEntryDetail(a.Index, &doc.Entries[a.Index], a.MaxBodyBytes), nil
			})
		})

	mcpTool(s, "har_list_files", "List the response bodies of the loaded HAR as files (the viewer's Files tab): path, URL, MIME type, size and the entry they come from.",
		mcp.ObjectSchema(map[string]any{"offset": pInt(""), "limit": pInt("Default 100")}), true, false,
		func(ctx context.Context, a mcpHARListArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				if _, err := ui.harDoc(); err != nil {
					return nil, err
				}
				res := ui.HARView.Resources
				from, to := pageWindow(len(res), a.Offset, a.Limit, mcpHARListLimit)
				rows := make([]map[string]any, 0, to-from)
				for i := from; i < to; i++ {
					rows = append(rows, harFileRow(i, res[i]))
				}
				return map[string]any{"total": len(res), "offset": from, "files": rows}, nil
			})
		})

	mcpTool(s, "har_get_file", "Get the content of one file from har_list_files (binary as base64).",
		mcp.ObjectSchema(map[string]any{"index": pInt("File index"), "max_body_bytes": pInt("Default 1 MiB, max 32 MiB")}, "index"), true, false,
		func(ctx context.Context, a mcpHAREntryArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				if _, err := ui.harDoc(); err != nil {
					return nil, err
				}
				res := ui.HARView.Resources
				if a.Index < 0 || a.Index >= len(res) {
					return nil, harui.ErrFileRange
				}
				r := res[a.Index]
				out := harFileRow(a.Index, r)
				putBody(out, r.Bytes(), r.MimeType, clampBody(a.MaxBodyBytes))
				return out, nil
			})
		})

	mcpTool(s, "har_select", "Change what the HAR viewer shows: view (requests, files, pages, info), the page filter, the selected entry or file and whether the inspector shows the request or the response.",
		mcp.ObjectSchema(map[string]any{
			"view":    pEnum("", harui.TopTabNames...),
			"page_id": pStr(`Show only this page's requests; "" for all`),
			"entry":   pInt("Entry index to select"),
			"file":    pInt("File index to select"),
			"inspect": pEnum("Inspector tab", "request", "response"),
			"show":    pBool("Switch to the HAR section (default true)"),
		}), false, false,
		func(ctx context.Context, a mcpHARSelectArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				st := &ui.HARView
				if _, err := ui.harDoc(); err != nil {
					return nil, err
				}
				if a.PageID != nil {
					if err := st.SelectPage(*a.PageID); err != nil {
						return nil, err
					}
				}
				if a.Entry != nil {
					if err := st.SelectEntry(*a.Entry); err != nil {
						return nil, err
					}
				}
				if a.File != nil {
					if err := st.SelectFile(*a.File); err != nil {
						return nil, err
					}
				}
				if a.View != "" {
					if err := st.SetView(a.View); err != nil {
						return nil, errors.New("view must be one of " + strings.Join(harui.TopTabNames, ", "))
					}
				}
				switch a.Inspect {
				case "":
				case "request", "response":
					st.SetInspectResponse(a.Inspect == "response")
				default:
					return nil, errors.New("inspect must be request or response")
				}
				ui.showHAR(a.Show)
				ui.Window.Invalidate()
				return ui.harInfo(), nil
			})
		})

	mcpTool(s, "har_open_entry", "Open a HAR entry as a new request tab (method, URL, headers and body; WebSocket entries open as WebSocket tabs) so it can be edited, sent or saved.",
		mcp.ObjectSchema(map[string]any{"index": pInt("Entry index")}, "index"), false, false,
		func(ctx context.Context, a mcpHAREntryArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				doc, err := ui.harDoc()
				if err != nil {
					return nil, err
				}
				if a.Index < 0 || a.Index >= len(doc.Entries) {
					return nil, harui.ErrEntryRange
				}
				ui.harOpenEntry(&doc.Entries[a.Index])
				return ui.tabInfo(ui.ActiveIdx, mcpTabBodyChars), nil
			})
		})

	mcpTool(s, "har_export", "Write the loaded HAR to disk: har_path saves the HAR JSON (optionally only the given entries), zip_path packs every file of har_list_files into a zip, dir writes them into a folder.",
		mcp.ObjectSchema(map[string]any{
			"har_path": pStr("Save the HAR JSON here"),
			"entries":  pArr("Entry indices for har_path; default all", map[string]any{"type": "integer"}),
			"zip_path": pStr("Save the files as a zip here"),
			"dir":      pStr("Write the files into this folder"),
		}), false, true,
		func(ctx context.Context, a mcpHARExportArgs) (any, error) {
			type snap struct {
				doc *har.HAR
				res []har.Resource
			}
			v, err := ui.onUI(ctx, func() (any, error) {
				doc, err := ui.harDoc()
				if err != nil {
					return nil, err
				}
				return snap{doc, ui.HARView.Resources}, nil
			})
			if err != nil {
				return nil, err
			}
			sn := v.(snap)
			return writeHARExport(a, sn.doc, sn.res)
		})

	mcpTool(s, "har_clear", "Close the HAR file shown in the HAR viewer.",
		mcp.ObjectSchema(nil), false, true,
		func(ctx context.Context, _ struct{}) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				ui.HARView.Clear()
				ui.Window.Invalidate()
				return ui.harInfo(), nil
			})
		})
}
