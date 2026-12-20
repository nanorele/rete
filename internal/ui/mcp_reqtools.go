package ui

import (
	"context"
	"errors"
	"mime"
	"net/url"
	"strings"
	"time"

	"rete/internal/model"
	"rete/internal/ui/sidebar"
	"rete/internal/ui/workspace"
	"rete/pkg/curlparse"
	"rete/pkg/faker"
	"rete/pkg/mcp"
)

type mcpImportCurlArgs struct {
	mcpNodeRef
	Curl     string `json:"curl"`
	Title    string `json:"title"`
	Activate *bool  `json:"activate"`
	Pos      *int   `json:"position"`
}

type mcpGetCurlArgs struct {
	mcpNodeRef
	TabIndex      *int              `json:"tab_index"`
	EnvironmentID *string           `json:"environment_id"`
	Variables     map[string]string `json:"variables"`
}

type mcpExampleArgs struct {
	mcpNodeRef
	Index   int `json:"index"`
	Example int `json:"example"`
}

func urlEncodedPairs(body string) ([]model.ParsedKV, bool) {
	if body == "" || strings.ContainsAny(body, " \n\r\t{}[]\"") {
		return nil, false
	}
	var out []model.ParsedKV
	for _, part := range strings.Split(body, "&") {
		if part == "" {
			continue
		}
		k, v, ok := strings.Cut(part, "=")
		if !ok {
			return nil, false
		}
		dk, err1 := url.QueryUnescape(k)
		dv, err2 := url.QueryUnescape(v)
		if err1 != nil || err2 != nil || dk == "" {
			return nil, false
		}
		out = append(out, model.ParsedKV{Key: dk, Value: dv})
	}
	return out, len(out) > 0
}

func curlRequest(c *curlparse.Request) *model.ParsedRequest {
	req := &model.ParsedRequest{Method: c.Method, URL: c.URL, BodyType: model.BodyNone, Headers: map[string]string{}}
	ct, _ := c.Header("Content-Type")
	mt, _, _ := mime.ParseMediaType(ct)
	switch {
	case len(c.Form) > 0:
		req.BodyType = model.BodyFormData
		for _, f := range c.Form {
			p := model.ParsedFormPart{Key: f.Name, Value: f.Value, ContentType: f.ContentType}
			if f.File {
				p.Kind, p.FilePath, p.Value = model.FormPartFile, f.Value, ""
			}
			req.FormParts = append(req.FormParts, p)
		}
	case c.DataFile != "":
		req.BodyType = model.BodyBinary
		req.BinaryPath = c.DataFile
	case c.HasBody:
		if ct == "" {
			ct, mt = "application/x-www-form-urlencoded", "application/x-www-form-urlencoded"
			c.Headers = append(c.Headers, [2]string{"Content-Type", ct})
		}
		if pairs, ok := urlEncodedPairs(c.Body); ok && mt == "application/x-www-form-urlencoded" {
			req.BodyType = model.BodyURLEncoded
			req.URLEncoded = pairs
		} else {
			req.BodyType = model.BodyRaw
			req.Body = c.Body
		}
	}
	generated := req.BodyType == model.BodyFormData || req.BodyType == model.BodyURLEncoded
	for _, h := range c.Headers {
		if generated && strings.EqualFold(h[0], "Content-Type") {
			continue
		}
		if prev, ok := req.Headers[h[0]]; ok && prev != "" {
			req.Headers[h[0]] = prev + ", " + h[1]
			continue
		}
		req.Headers[h[0]] = h[1]
	}
	for _, ck := range c.Cookies {
		req.Cookies = append(req.Cookies, model.ParsedKV{Key: ck[0], Value: ck[1]})
	}
	switch {
	case c.Bearer != "":
		req.Auth = model.ParsedAuth{Type: "bearer", Token: c.Bearer}
	case c.HasUser:
		req.Auth = model.ParsedAuth{Type: "basic", Username: c.User, Password: c.Password}
	}
	return req
}

func curlTitle(req *model.ParsedRequest) string {
	if u, err := url.Parse(req.URL); err == nil && u.Host != "" {
		return strings.TrimSpace(req.Method + " " + u.Host + u.Path)
	}
	return req.Method + " request"
}

func (ui *AppUI) requestForRef(a mcpNodeRef, tabIndex *int) (*workspace.RequestTab, error) {
	if tabIndex != nil {
		return ui.tabAt(*tabIndex)
	}
	if a.CollectionID == "" {
		return nil, errors.New("give tab_index or collection_id+path")
	}
	n, err := ui.resolveNode(a)
	if err != nil {
		return nil, err
	}
	if n.IsFolder || n.Request == nil {
		return nil, errNotARequest
	}
	rt := workspace.NewRequestTab(n.Name)
	rt.LoadRequest(n.Request)
	return rt, nil
}

func exampleView(i int, ex model.ParsedExample) map[string]any {
	req := &model.ParsedRequest{
		Method: ex.Method, URL: ex.URL, Body: ex.Body, Headers: ex.Headers, BodyType: ex.BodyType,
		FormParts: ex.FormParts, URLEncoded: ex.URLEncoded, BinaryPath: ex.BinaryPath,
	}
	return map[string]any{
		"index": i, "name": ex.Name, "request": requestView(ex.Name, req),
		"response": map[string]any{"status": ex.Status, "code": ex.Code, "body": ex.RespBody},
	}
}

func responseView(t *workspace.RequestTab) map[string]any {
	r := t.Response()
	if r.Size == 0 && r.ContentType == "" && r.Timings == (workspace.Timings{}) {
		return nil
	}
	ms := func(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }
	out := map[string]any{"content_type": r.ContentType, "size": r.Size, "binary": r.Binary, "json": r.JSON}
	if r.Timings != (workspace.Timings{}) {
		out["timings_ms"] = map[string]float64{
			"dns": ms(r.Timings.DNS), "connect": ms(r.Timings.Connect), "tls": ms(r.Timings.TLS),
			"ttfb": ms(r.Timings.TTFB), "transfer": ms(r.Timings.Transfer),
		}
	}
	return out
}

func (ui *AppUI) registerMCPRequestTools(s *mcp.Server) {
	mcpTool(s, "import_curl", "Turn a curl command (bash, Windows cmd or PowerShell style, e.g. a browser's \"Copy as cURL\") into a request: opened as a new tab, or saved into a collection/folder when collection_id is given (path addresses the parent).",
		mcp.ObjectSchema(nodeRefProps(map[string]any{
			"curl":     pStr("The curl command"),
			"title":    pStr("Tab or request name; default method and URL"),
			"activate": pBool("Make the new tab active (default true)"),
			"position": pInt("Position among siblings when saving; default last"),
		}), "curl"), false, false,
		func(ctx context.Context, a mcpImportCurlArgs) (any, error) {
			c, err := curlparse.Parse(a.Curl)
			if err != nil {
				return nil, err
			}
			req := curlRequest(c)
			return ui.onUI(ctx, func() (any, error) {
				title := strings.TrimSpace(a.Title)
				if title == "" {
					title = curlTitle(req)
				}
				var out map[string]any
				if a.CollectionID != "" {
					parent, err := ui.resolveNode(a.mcpNodeRef)
					if err != nil {
						return nil, err
					}
					req.Name = title
					n := sidebar.AddChild(ui.sidebarHost(), parent, title, false, req, intOr(a.Pos, -1))
					if n == nil {
						return nil, errors.New("the parent must be a collection or folder")
					}
					ui.afterCollectionChange()
					out = map[string]any{"saved": ui.nodeResult(n)}
				} else {
					rt := workspace.NewRequestTab(title)
					ui.loadTabRequest(rt, req)
					i := ui.addTab(rt, len(ui.Tabs), boolOr(a.Activate, true))
					out = ui.tabInfo(i, mcpTabBodyChars)
				}
				if c.Insecure || c.FollowRedirects || c.Compressed {
					var notes []string
					if c.Insecure {
						notes = append(notes, "-k/--insecure: TLS checks are app settings (update_settings)")
					}
					if c.FollowRedirects {
						notes = append(notes, "-L: redirects follow the follow_redirects setting")
					}
					if c.Compressed {
						notes = append(notes, "--compressed: decompression is automatic")
					}
					c.Warnings = append(c.Warnings, notes...)
				}
				if len(c.Warnings) > 0 {
					out["warnings"] = c.Warnings
				}
				return out, nil
			})
		})

	mcpTool(s, "get_curl", "Build the curl command for an open tab (tab_index, including unsaved edits) or a saved request (collection_id + path), like \"Copy as cURL\". Variables are resolved from the active environment unless environment_id is given (\"\" keeps {{variables}}).",
		mcp.ObjectSchema(nodeRefProps(map[string]any{
			"tab_index":      pInt("Open tab"),
			"environment_id": pStr(`Environment id or name; "" for none`),
			"variables":      map[string]any{"type": "object", "description": "Extra {{variable}} values", "additionalProperties": map[string]any{"type": "string"}},
		})), true, false,
		func(ctx context.Context, a mcpGetCurlArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				t, err := ui.requestForRef(a.mcpNodeRef, a.TabIndex)
				if err != nil {
					return nil, err
				}
				env, err := ui.execEnv(a.EnvironmentID, a.Variables)
				if err != nil {
					return nil, err
				}
				cmd := workspace.BuildCurlCommand(t, env)
				if cmd == "" {
					return nil, errors.New("the request has no URL")
				}
				return map[string]any{"curl": cmd}, nil
			})
		})

	mcpTool(s, "resolve_variables", "Preview how {{variables}} in a text resolve: values come from the active environment (or environment_id) and variables; dynamic variables like {{$guid}} generate values. Lists names left unresolved.",
		mcp.ObjectSchema(map[string]any{
			"text":           pStr("Text with {{variables}}"),
			"environment_id": pStr(`Environment id or name; "" for none`),
			"variables":      map[string]any{"type": "object", "description": "Extra values", "additionalProperties": map[string]any{"type": "string"}},
		}, "text"), true, false,
		func(ctx context.Context, a struct {
			Text          string            `json:"text"`
			EnvironmentID *string           `json:"environment_id"`
			Variables     map[string]string `json:"variables"`
		}) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				env, err := ui.execEnv(a.EnvironmentID, a.Variables)
				if err != nil {
					return nil, err
				}
				out, missing := workspace.ResolveTemplate(a.Text, env)
				return map[string]any{"resolved": out, "unresolved": orEmpty(missing)}, nil
			})
		})

	mcpTool(s, "list_dynamic_variables", "List the built-in dynamic variables (e.g. {{$guid}}, {{$randomEmail}}) that generate a fresh value each time a request is sent.",
		mcp.ObjectSchema(nil), true, false,
		func(ctx context.Context, _ struct{}) (any, error) {
			out := []map[string]string{}
			for _, n := range faker.Names() {
				out = append(out, map[string]string{"name": "{{" + n + "}}", "description": faker.Describe(n)})
			}
			return out, nil
		})

	mcpTool(s, "get_example", "Get a saved example of a request (from imported Postman collections): its request and the stored response. example is the index in get_node's examples list.",
		mcp.ObjectSchema(nodeRefProps(map[string]any{"example": pInt("Example index")}), "collection_id", "example"), true, false,
		func(ctx context.Context, a mcpExampleArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				n, err := ui.resolveNode(a.mcpNodeRef)
				if err != nil {
					return nil, err
				}
				if n.IsFolder || n.Request == nil {
					return nil, errNotARequest
				}
				if a.Example < 0 || a.Example >= len(n.Request.Examples) {
					return nil, workspace.ErrExampleRange
				}
				return exampleView(a.Example, n.Request.Examples[a.Example]), nil
			})
		})

	mcpTool(s, "show_example", "Show a saved example in an open tab (its request and stored response), or example=-1 to go back to the request itself.",
		mcp.ObjectSchema(map[string]any{"index": pInt("Tab index"), "example": pInt("Example index, -1 for the request")}, "index", "example"), false, false,
		func(ctx context.Context, a mcpExampleArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				t, err := ui.tabAt(a.Index)
				if err != nil {
					return nil, err
				}
				if err := t.ShowExample(ui.Theme, a.Example); err != nil {
					return nil, err
				}
				ui.tabsChanged()
				out := ui.tabInfo(a.Index, mcpTabBodyChars)
				out["example"] = t.ExampleSel
				return out, nil
			})
		})
}
