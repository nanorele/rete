package ui

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"rete/internal/persist"
	"rete/internal/ui/flow"
	"rete/pkg/mcp"
)

const mcpRunTimeout = 5 * time.Minute

type mcpScenarioArgs struct {
	ID           string           `json:"id"`
	ScenarioID   string           `json:"scenario_id"`
	Name         *string          `json:"name"`
	Nodes        []map[string]any `json:"nodes"`
	Edges        []map[string]any `json:"edges"`
	Node         map[string]any   `json:"node"`
	Edge         map[string]any   `json:"edge"`
	NodeID       string           `json:"node_id"`
	EdgeID       string           `json:"edge_id"`
	Fields       map[string]any   `json:"fields"`
	ConnectFrom  string           `json:"connect_from"`
	Open         bool             `json:"open"`
	After        string           `json:"after_id"`
	IDs          []string         `json:"ids"`
	JSON         string           `json:"json"`
	Wait         *bool            `json:"wait"`
	TimeoutMs    int              `json:"timeout_ms"`
	MaxBodyChars int              `json:"max_body_chars"`
	mcpNodeRef
}

func (a mcpScenarioArgs) sid() string {
	if a.ScenarioID != "" {
		return a.ScenarioID
	}
	return a.ID
}

func flowNodeSchema() map[string]any {
	return pObj("Scenario node. Fields depend on kind: http (method,url,headers,body,body_type,auth_*,cookies,bin_path,insecure_tls), graphql (url,headers,body=query,vars), websocket (url,headers,subprotos,body=first message,ws_opcode,wait_ms,ws_keep_open,insecure_tls), ws_send (body,ws_opcode,ws_close,wait_ms), condition, loop (count, loop_src = JSON path of an array), delay (delay_ms), set_var (var_name,var_value), note (body). Text fields may use {{variables}}.", map[string]any{
		"id":           pStr("Optional custom id, referenced by edges"),
		"kind":         pEnum("", flow.KindNames()...),
		"name":         pStr(""),
		"x":            map[string]any{"type": "number"},
		"y":            map[string]any{"type": "number"},
		"w":            map[string]any{"type": "number"},
		"h":            map[string]any{"type": "number"},
		"env_id":       pStr("Environment for this node; \"\" = active"),
		"method":       pStr(""),
		"url":          pStr(""),
		"headers":      pStr("One 'Key: Value' per line"),
		"body":         pStr(""),
		"body_type":    pEnum("", "raw", "urlencoded", "form", "binary"),
		"auth_type":    pEnum("", "", "bearer", "basic"),
		"auth_token":   pStr(""),
		"auth_user":    pStr(""),
		"auth_pass":    pStr(""),
		"cookies":      pStr("One 'name=value' per line"),
		"vars":         pStr("GraphQL variables JSON"),
		"subprotos":    pStr("Comma separated"),
		"ws_opcode":    pEnum("", "TEXT", "BIN"),
		"wait_ms":      pStr(""),
		"bin_path":     pStr(""),
		"insecure_tls": pBool(""),
		"ws_keep_open": pBool(""),
		"ws_close":     pBool(""),
		"count":        pStr("Loop iterations"),
		"delay_ms":     pStr(""),
		"var_name":     pStr(""),
		"var_value":    pStr(""),
		"loop_src":     pStr(""),
	})
}

func flowEdgeSchema() map[string]any {
	return pObj("Edge between nodes; from/to take a node id, a node name or \"start\"", map[string]any{
		"id":        pStr(""),
		"from":      pStr(""),
		"to":        pStr(""),
		"from_side": pStr("Port on the source node: l, t, r, b (or left, top, right, bottom); default r"),
		"to_side":   pStr("Port on the target node: l, t, r, b (or left, top, right, bottom); default l"),
		"cond":      pEnum("Condition to follow the edge", flow.CondNames()...),
		"value":     pStr("Status code / field path / value depending on cond"),
		"op":        pEnum("Comparison for array_count and body_value", ">", ">=", "<", "<=", "==", "!=", "contains"),
		"count":     pStr("Number for array_count"),
		"value2":    pStr("Expected value for body_value"),
	})
}

func toMap(v any) map[string]any {
	data, _ := json.Marshal(v)
	m := map[string]any{}
	_ = json.Unmarshal(data, &m)
	return m
}

func nodeView(n flow.NodeData) map[string]any {
	m := toMap(n)
	m["kind"] = flow.NodeKind(n.Kind).Key()
	return m
}

func edgeView(e flow.EdgeData) map[string]any {
	m := toMap(e)
	m["cond"] = flow.CondKind(e.Cond).Key()
	return m
}

func scenarioView(dto flow.ScenarioData) map[string]any {
	nodes := make([]map[string]any, 0, len(dto.Nodes))
	for _, n := range dto.Nodes {
		nodes = append(nodes, nodeView(n))
	}
	edges := make([]map[string]any, 0, len(dto.Edges))
	for _, e := range dto.Edges {
		edges = append(edges, edgeView(e))
	}
	return map[string]any{"id": dto.ID, "name": dto.Name, "nodes": nodes, "edges": edges, "open": flow.OpenScenarioID() == dto.ID}
}

func mergeNode(base flow.NodeData, patch map[string]any) (flow.NodeData, error) {
	m := toMap(base)
	for k, v := range patch {
		switch k {
		case "kind":
			switch kv := v.(type) {
			case string:
				kind, ok := flow.KindByKey(kv)
				if !ok {
					return base, errors.New("unknown node kind: " + kv)
				}
				m[k] = int(kind)
			case float64:
				m[k] = int(kv)
			default:
				return base, errors.New("kind must be a string")
			}
		default:
			m[k] = v
		}
	}
	data, _ := json.Marshal(m)
	var out flow.NodeData
	if err := json.Unmarshal(data, &out); err != nil {
		return base, errors.New("invalid node fields: " + err.Error())
	}
	if out.Kind < int(flow.KindStart) || out.Kind > int(flow.KindWSSend) {
		return base, errors.New("unknown node kind")
	}
	return out, nil
}

func resolveNodeID(dto flow.ScenarioData, ref string) (string, error) {
	ref = strings.TrimSpace(ref)
	for _, n := range dto.Nodes {
		if n.ID == ref {
			return n.ID, nil
		}
	}
	if strings.EqualFold(ref, "start") {
		for _, n := range dto.Nodes {
			if n.Kind == int(flow.KindStart) {
				return n.ID, nil
			}
		}
	}
	for _, n := range dto.Nodes {
		if n.Name != "" && n.Name == ref {
			return n.ID, nil
		}
	}
	return "", errors.New("no node " + strconv.Quote(ref) + " in the scenario")
}

func mergeEdge(dto flow.ScenarioData, base flow.EdgeData, patch map[string]any) (flow.EdgeData, error) {
	m := toMap(base)
	for k, v := range patch {
		switch k {
		case "cond":
			switch cv := v.(type) {
			case string:
				c, ok := flow.CondByKey(cv)
				if !ok {
					return base, errors.New("unknown cond: " + cv)
				}
				m[k] = int(c)
			case float64:
				m[k] = int(cv)
			}
		case "from_side", "to_side":
			sv, _ := v.(string)
			m[k] = sideKey(sv)
		case "from", "to":
			s, _ := v.(string)
			id, err := resolveNodeID(dto, s)
			if err != nil {
				return base, err
			}
			m[k] = id
		default:
			m[k] = v
		}
	}
	data, _ := json.Marshal(m)
	var out flow.EdgeData
	if err := json.Unmarshal(data, &out); err != nil {
		return base, errors.New("invalid edge fields: " + err.Error())
	}
	if out.From == "" || out.To == "" {
		return base, errors.New("an edge needs from and to")
	}
	if out.From == out.To {
		return base, errors.New("an edge cannot connect a node to itself")
	}
	return out, nil
}

func nextNodePos(dto flow.ScenarioData) (float32, float32) {
	if len(dto.Nodes) == 0 {
		return 80, 200
	}
	maxX, y := dto.Nodes[0].X, dto.Nodes[0].Y
	for _, n := range dto.Nodes {
		if n.X >= maxX {
			maxX, y = n.X, n.Y
		}
	}
	return maxX + 260, y
}

func patchKind(v any) (flow.NodeKind, bool) {
	switch k := v.(type) {
	case string:
		return flow.KindByKey(k)
	case float64:
		if k == float64(int(k)) && int(k) >= int(flow.KindStart) && int(k) <= int(flow.KindWSSend) {
			return flow.NodeKind(int(k)), true
		}
	}
	return 0, false
}

func newNodeFrom(dto flow.ScenarioData, patch map[string]any) (flow.NodeData, error) {
	kindName, _ := patch["kind"].(string)
	kind, ok := flow.KindByKey(kindName)
	if !ok {
		return flow.NodeData{}, errors.New("node kind must be one of " + strings.Join(flow.KindNames(), ", "))
	}
	x, y := nextNodePos(dto)
	n, err := mergeNode(flow.NewNodeData(kind, x, y), patch)
	if err != nil {
		return n, err
	}
	if n.ID == "" {
		n.ID = persist.NewRandomID()
	}
	for _, o := range dto.Nodes {
		if o.ID == n.ID {
			return n, errors.New("node id already used: " + n.ID)
		}
	}
	return n, nil
}

func findScenarioID(ref string) (string, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "", errors.New("scenario id is required")
	}
	var byName []string
	for _, inf := range flow.ListScenarios() {
		if inf.ID == ref {
			return inf.ID, nil
		}
		if !inf.Separator && inf.Name == ref {
			byName = append(byName, inf.ID)
		}
	}
	if flow.OpenScenarioID() == ref {
		return ref, nil
	}
	switch len(byName) {
	case 1:
		return byName[0], nil
	case 0:
		return "", errors.New("scenario not found: " + ref)
	}
	return "", errors.New("several scenarios are named " + strconv.Quote(ref) + "; use the id")
}

func (ui *AppUI) loadScenario(ref string) (flow.ScenarioData, error) {
	id, err := findScenarioID(ref)
	if err != nil {
		return flow.ScenarioData{}, err
	}
	return flow.ReadScenarioData(id)
}

func (ui *AppUI) saveScenario(dto flow.ScenarioData) (map[string]any, error) {
	out, err := flow.WriteScenarioData(dto)
	if err != nil {
		return nil, err
	}
	if ui.Window != nil {
		ui.Window.Invalidate()
	}
	return scenarioView(out), nil
}

func (ui *AppUI) editScenario(ctx context.Context, ref string, fn func(dto *flow.ScenarioData) (any, error)) (any, error) {
	return ui.onUI(ctx, func() (any, error) {
		dto, err := ui.loadScenario(ref)
		if err != nil {
			return nil, err
		}
		extra, err := fn(&dto)
		if err != nil {
			return nil, err
		}
		view, err := ui.saveScenario(dto)
		if err != nil {
			return nil, err
		}
		if extra != nil {
			view["changed"] = extra
		}
		return view, nil
	})
}

func (ui *AppUI) ensureFlow() *flow.Editor {
	if ui.Flow == nil {
		ui.Flow = ui.newFlowEditor()
	}
	return ui.Flow
}

func (ui *AppUI) openScenario(id string) error {
	ed := ui.ensureFlow()
	if ed.Scenario != nil && ed.Scenario.ID == id {
		ui.SetSidebarSection("flows")
		return nil
	}
	if ed.Runner.Running() {
		return errors.New("another scenario is running; stop it first")
	}
	if !ed.OpenScenario(id) {
		return errors.New("cannot open scenario " + id)
	}
	ui.SetSidebarSection("flows")
	ui.saveState()
	return nil
}

func runEntries(r *flow.Runner, rec *flow.RunRecord, bodyChars int) []map[string]any {
	out := []map[string]any{}
	for _, e := range r.Entries(rec) {
		body, cut := truncRunes(e.Body, bodyChars)
		ent := map[string]any{
			"node":        e.Node,
			"detail":      e.Detail,
			"ok":          e.OK,
			"duration_ms": e.Dur.Milliseconds(),
		}
		if e.Code != 0 {
			ent["code"] = e.Code
		}
		if e.Status != "" {
			ent["status"] = e.Status
		}
		if body != "" {
			ent["body"] = body
			ent["body_len"] = e.BodyLen
		}
		if cut {
			ent["body_truncated"] = true
		}
		out = append(out, ent)
	}
	return out
}

func runSummary(r *flow.Runner, rec *flow.RunRecord, bodyChars int) map[string]any {
	done, failed, stopped, dur := r.RecordState(rec)
	return map[string]any{
		"run":         rec.Label,
		"done":        done,
		"failed":      failed,
		"stopped":     stopped,
		"duration_ms": dur.Milliseconds(),
		"steps":       runEntries(r, rec, bodyChars),
	}
}

func (ui *AppUI) registerMCPFlowTools(s *mcp.Server) {
	idProp := map[string]any{"id": pStr("Scenario id or name")}
	sidProp := func(extra map[string]any) map[string]any {
		p := map[string]any{"scenario_id": pStr("Scenario id or name")}
		for k, v := range extra {
			p[k] = v
		}
		return p
	}

	mcpTool(s, "list_scenarios", "List scenarios (Flows sidebar) in order, including separators; marks the one open in the editor.",
		mcp.ObjectSchema(nil), true, false,
		func(ctx context.Context, _ struct{}) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				open := flow.OpenScenarioID()
				out := []map[string]any{}
				for _, inf := range flow.ListScenarios() {
					if inf.Separator {
						out = append(out, map[string]any{"id": inf.ID, "separator": true})
						continue
					}
					name := inf.Name
					if name == "" {
						name = "Untitled"
					}
					out = append(out, map[string]any{"id": inf.ID, "name": name, "open": inf.ID == open})
				}
				return out, nil
			})
		})

	mcpTool(s, "get_scenario", "Get a scenario with all nodes and edges.",
		mcp.ObjectSchema(idProp, "id"), true, false,
		func(ctx context.Context, a mcpScenarioArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				dto, err := ui.loadScenario(a.ID)
				if err != nil {
					return nil, err
				}
				return scenarioView(dto), nil
			})
		})

	mcpTool(s, "create_scenario", "Create a scenario. It always gets a start node (reference it as \"start\" in edges); nodes and edges may be given at once, node ids you choose can be used in edges.",
		mcp.ObjectSchema(map[string]any{
			"name":  pStr(""),
			"nodes": pArr("", flowNodeSchema()),
			"edges": pArr("", flowEdgeSchema()),
			"open":  pBool("Open it in the Flows editor"),
		}, "name"), false, false,
		func(ctx context.Context, a mcpScenarioArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				name := ""
				if a.Name != nil {
					name = *a.Name
				}
				if a.Open && ui.Flow != nil && ui.Flow.Runner.Running() {
					return nil, errors.New("another scenario is running; stop it first or create this one with open=false")
				}
				dto := flow.NewScenarioData(name)
				if err := addNodesEdges(&dto, a.Nodes, a.Edges); err != nil {
					return nil, err
				}
				view, err := ui.saveScenario(dto)
				if err != nil {
					return nil, err
				}
				if a.Open {
					if err := ui.openScenario(dto.ID); err != nil {
						return nil, err
					}
					view["open"] = true
				}
				return view, nil
			})
		})

	mcpTool(s, "update_scenario", "Rename a scenario and/or replace all its nodes and edges (a missing start node is re-added). Replacing only nodes keeps the edges whose two nodes still exist.",
		mcp.ObjectSchema(map[string]any{
			"id":    pStr("Scenario id or name"),
			"name":  pStr(""),
			"nodes": pArr("Replace all nodes", flowNodeSchema()),
			"edges": pArr("Replace all edges", flowEdgeSchema()),
		}, "id"), false, false,
		func(ctx context.Context, a mcpScenarioArgs) (any, error) {
			return ui.editScenario(ctx, a.ID, func(dto *flow.ScenarioData) (any, error) {
				if a.Name != nil {
					dto.Name = strings.TrimSpace(*a.Name)
				}
				if a.Nodes != nil {
					var start []flow.NodeData
					for _, n := range dto.Nodes {
						if n.Kind == int(flow.KindStart) {
							start = append(start, n)
						}
					}
					kept := dto.Edges
					dto.Nodes = start
					dto.Edges = nil
					if err := addNodesEdges(dto, a.Nodes, nil); err != nil {
						return nil, err
					}
					if a.Edges == nil {
						ids := map[string]bool{}
						for _, n := range dto.Nodes {
							ids[n.ID] = true
						}
						for _, e := range kept {
							if ids[e.From] && ids[e.To] {
								dto.Edges = append(dto.Edges, e)
							}
						}
					}
				}
				if a.Edges != nil {
					dto.Edges = nil
					if err := addNodesEdges(dto, nil, a.Edges); err != nil {
						return nil, err
					}
				}
				return nil, nil
			})
		})

	mcpTool(s, "add_scenario_node", "Add a node to a scenario; connect_from adds an \"always\" edge from that node.",
		mcp.ObjectSchema(sidProp(map[string]any{
			"node":         flowNodeSchema(),
			"connect_from": pStr("Node id, name or \"start\""),
		}), "scenario_id", "node"), false, false,
		func(ctx context.Context, a mcpScenarioArgs) (any, error) {
			return ui.editScenario(ctx, a.sid(), func(dto *flow.ScenarioData) (any, error) {
				if k, ok := patchKind(a.Node["kind"]); ok && k == flow.KindStart {
					return nil, errors.New("a scenario has exactly one start node and it already exists")
				}
				n, err := newNodeFrom(*dto, a.Node)
				if err != nil {
					return nil, err
				}
				dto.Nodes = append(dto.Nodes, n)
				if a.ConnectFrom != "" {
					e, err := mergeEdge(*dto, flow.NewEdgeData("", ""), map[string]any{"from": a.ConnectFrom, "to": n.ID})
					if err != nil {
						return nil, err
					}
					dto.Edges = append(dto.Edges, e)
				}
				return map[string]any{"node_id": n.ID}, nil
			})
		})

	mcpTool(s, "update_scenario_node", "Change fields of one scenario node.",
		mcp.ObjectSchema(sidProp(map[string]any{
			"node_id": pStr("Node id, name or \"start\""),
			"fields":  flowNodeSchema(),
		}), "scenario_id", "node_id", "fields"), false, false,
		func(ctx context.Context, a mcpScenarioArgs) (any, error) {
			return ui.editScenario(ctx, a.sid(), func(dto *flow.ScenarioData) (any, error) {
				id, err := resolveNodeID(*dto, a.NodeID)
				if err != nil {
					return nil, err
				}
				delete(a.Fields, "id")
				for i, n := range dto.Nodes {
					if n.ID != id {
						continue
					}
					if v, given := a.Fields["kind"]; given {
						if k, ok := patchKind(v); ok && (n.Kind == int(flow.KindStart)) != (k == flow.KindStart) {
							return nil, errors.New("the start node keeps its kind and no other node can become one")
						}
					}
					m, err := mergeNode(n, a.Fields)
					if err != nil {
						return nil, err
					}
					dto.Nodes[i] = m
				}
				return map[string]any{"node_id": id}, nil
			})
		})

	mcpTool(s, "delete_scenario_node", "Remove a node and its edges (the start node cannot be removed).",
		mcp.ObjectSchema(sidProp(map[string]any{"node_id": pStr("")}), "scenario_id", "node_id"), false, true,
		func(ctx context.Context, a mcpScenarioArgs) (any, error) {
			return ui.editScenario(ctx, a.sid(), func(dto *flow.ScenarioData) (any, error) {
				id, err := resolveNodeID(*dto, a.NodeID)
				if err != nil {
					return nil, err
				}
				nodes := dto.Nodes[:0]
				for _, n := range dto.Nodes {
					if n.ID == id {
						if n.Kind == int(flow.KindStart) {
							return nil, errors.New("the start node cannot be removed")
						}
						continue
					}
					nodes = append(nodes, n)
				}
				dto.Nodes = nodes
				edges := dto.Edges[:0]
				for _, e := range dto.Edges {
					if e.From != id && e.To != id {
						edges = append(edges, e)
					}
				}
				dto.Edges = edges
				return map[string]any{"node_id": id}, nil
			})
		})

	mcpTool(s, "add_scenario_edge", "Connect two scenario nodes, optionally with a condition.",
		mcp.ObjectSchema(sidProp(map[string]any{"edge": flowEdgeSchema()}), "scenario_id", "edge"), false, false,
		func(ctx context.Context, a mcpScenarioArgs) (any, error) {
			return ui.editScenario(ctx, a.sid(), func(dto *flow.ScenarioData) (any, error) {
				e, err := mergeEdge(*dto, flow.NewEdgeData("", ""), a.Edge)
				if err != nil {
					return nil, err
				}
				for _, o := range dto.Edges {
					if o.ID == e.ID {
						return nil, errors.New("edge id already used: " + e.ID)
					}
				}
				dto.Edges = append(dto.Edges, e)
				return map[string]any{"edge_id": e.ID}, nil
			})
		})

	mcpTool(s, "update_scenario_edge", "Change an edge (endpoints, sides, condition).",
		mcp.ObjectSchema(sidProp(map[string]any{"edge_id": pStr(""), "fields": flowEdgeSchema()}), "scenario_id", "edge_id", "fields"), false, false,
		func(ctx context.Context, a mcpScenarioArgs) (any, error) {
			return ui.editScenario(ctx, a.sid(), func(dto *flow.ScenarioData) (any, error) {
				delete(a.Fields, "id")
				for i, e := range dto.Edges {
					if e.ID != a.EdgeID {
						continue
					}
					m, err := mergeEdge(*dto, e, a.Fields)
					if err != nil {
						return nil, err
					}
					dto.Edges[i] = m
					return map[string]any{"edge_id": e.ID}, nil
				}
				return nil, errors.New("edge not found: " + a.EdgeID)
			})
		})

	mcpTool(s, "delete_scenario_edge", "Remove an edge.",
		mcp.ObjectSchema(sidProp(map[string]any{"edge_id": pStr("")}), "scenario_id", "edge_id"), false, true,
		func(ctx context.Context, a mcpScenarioArgs) (any, error) {
			return ui.editScenario(ctx, a.sid(), func(dto *flow.ScenarioData) (any, error) {
				for i, e := range dto.Edges {
					if e.ID == a.EdgeID {
						dto.Edges = append(dto.Edges[:i], dto.Edges[i+1:]...)
						return map[string]any{"edge_id": e.ID}, nil
					}
				}
				return nil, errors.New("edge not found: " + a.EdgeID)
			})
		})

	mcpTool(s, "add_request_to_scenario", "Copy a saved request (all its settings) into a scenario as a new node; opens the scenario in the editor.",
		mcp.ObjectSchema(sidProp(nodeRefProps(map[string]any{"connect_from": pStr("Optionally connect from this node")})), "scenario_id", "collection_id"), false, false,
		func(ctx context.Context, a mcpScenarioArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				n, err := ui.resolveNode(a.mcpNodeRef)
				if err != nil {
					return nil, err
				}
				if n.IsFolder || n.Request == nil {
					return nil, errNotARequest
				}
				id, err := findScenarioID(a.sid())
				if err != nil {
					return nil, err
				}
				if err := ui.openScenario(id); err != nil {
					return nil, err
				}
				ed := ui.Flow
				if ed.Runner.Running() {
					return nil, flow.ErrScenarioRunning
				}
				if a.ConnectFrom != "" {
					cur, err := flow.ReadScenarioData(id)
					if err != nil {
						return nil, err
					}
					if _, err := resolveNodeID(cur, a.ConnectFrom); err != nil {
						return nil, err
					}
				}
				before := len(ed.Scenario.Nodes)
				ui.copyTabToScenario(ui.newRequestTabFor(n))
				if len(ed.Scenario.Nodes) == before {
					return nil, errors.New("the request was not added")
				}
				added := ed.Scenario.Nodes[len(ed.Scenario.Nodes)-1].ID
				dto, err := flow.ReadScenarioData(id)
				if err != nil {
					return nil, err
				}
				if a.ConnectFrom != "" {
					e, err := mergeEdge(dto, flow.NewEdgeData("", ""), map[string]any{"from": a.ConnectFrom, "to": added})
					if err != nil {
						return nil, err
					}
					dto.Edges = append(dto.Edges, e)
				}
				view, err := ui.saveScenario(dto)
				if err != nil {
					return nil, err
				}
				view["changed"] = map[string]any{"node_id": added}
				return view, nil
			})
		})

	mcpTool(s, "rename_scenario", "Rename a scenario.",
		mcp.ObjectSchema(map[string]any{"id": pStr(""), "name": pStr("")}, "id", "name"), false, false,
		func(ctx context.Context, a mcpScenarioArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				id, err := findScenarioID(a.ID)
				if err != nil {
					return nil, err
				}
				if a.Name == nil || strings.TrimSpace(*a.Name) == "" {
					return nil, errors.New("name must not be empty")
				}
				name := strings.TrimSpace(*a.Name)
				if flow.OpenScenarioID() == id {
					dto, err := flow.ReadScenarioData(id)
					if err != nil {
						return nil, err
					}
					dto.Name = name
					return ui.saveScenario(dto)
				}
				if err := flow.RenameScenario(id, name); err != nil {
					return nil, err
				}
				ui.Window.Invalidate()
				return map[string]any{"id": id, "name": name}, nil
			})
		})

	mcpTool(s, "duplicate_scenario", "Duplicate a scenario (placed after it).",
		mcp.ObjectSchema(idProp, "id"), false, false,
		func(ctx context.Context, a mcpScenarioArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				id, err := findScenarioID(a.ID)
				if err != nil {
					return nil, err
				}
				nid, err := flow.DuplicateScenario(id)
				if err != nil {
					return nil, err
				}
				ui.Window.Invalidate()
				dto, err := flow.ReadScenarioData(nid)
				if err != nil {
					return nil, err
				}
				return scenarioView(dto), nil
			})
		})

	mcpTool(s, "delete_scenario", "Delete a scenario or a scenario separator. Cannot be undone.",
		mcp.ObjectSchema(idProp, "id"), false, true,
		func(ctx context.Context, a mcpScenarioArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				id, err := findScenarioID(a.ID)
				if err != nil {
					return nil, err
				}
				if ui.Flow != nil && ui.Flow.Scenario != nil && ui.Flow.Scenario.ID == id && ui.Flow.Runner.Running() {
					return nil, flow.ErrScenarioRunning
				}
				if err := flow.DeleteScenario(id); err != nil {
					return nil, err
				}
				if ui.Flow != nil {
					ui.Flow.SyncDisk()
				}
				ui.Window.Invalidate()
				return map[string]any{"deleted": id}, nil
			})
		})

	mcpTool(s, "add_scenario_separator", "Insert a separator line into the scenarios list.",
		mcp.ObjectSchema(map[string]any{"after_id": pStr("Insert after this scenario; default at the end")}), false, false,
		func(ctx context.Context, a mcpScenarioArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				after := ""
				if a.After != "" {
					id, err := findScenarioID(a.After)
					if err != nil {
						return nil, err
					}
					after = id
				}
				id, err := flow.AddScenarioSeparator(after)
				if err != nil {
					return nil, err
				}
				ui.ScriptsExpanded = true
				ui.saveState()
				ui.Window.Invalidate()
				return map[string]any{"id": id}, nil
			})
		})

	mcpTool(s, "reorder_scenarios", "Set the order of scenarios and separators by id.",
		mcp.ObjectSchema(map[string]any{"ids": pArr("", map[string]any{"type": "string"})}, "ids"), false, false,
		func(ctx context.Context, a mcpScenarioArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				ids := append([]string(nil), a.IDs...)
				seen := map[string]bool{}
				for _, id := range ids {
					seen[id] = true
				}
				for _, inf := range flow.ListScenarios() {
					if !seen[inf.ID] {
						ids = append(ids, inf.ID)
					}
				}
				if err := flow.SetScenarioOrder(ids); err != nil {
					return nil, err
				}
				ui.Window.Invalidate()
				return ids, nil
			})
		})

	mcpTool(s, "import_scenario", "Import a scenario from JSON (the format get_scenario/export produce, numeric or named kinds).",
		mcp.ObjectSchema(map[string]any{"json": pStr("")}, "json"), false, false,
		func(ctx context.Context, a mcpScenarioArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				var raw struct {
					Name  string           `json:"name"`
					Nodes []map[string]any `json:"nodes"`
					Edges []map[string]any `json:"edges"`
				}
				if err := json.Unmarshal([]byte(a.JSON), &raw); err != nil {
					return nil, errors.New("invalid scenario JSON: " + err.Error())
				}
				if len(raw.Nodes) == 0 {
					return nil, errors.New("the scenario has no nodes")
				}
				for _, n := range raw.Nodes {
					if _, numeric := n["kind"].(float64); numeric {
						if k, ok := patchKind(n["kind"]); ok {
							n["kind"] = k.Key()
						}
					}
				}
				dto := flow.ScenarioData{ID: persist.NewRandomID(), Name: raw.Name}
				if err := addNodesEdges(&dto, raw.Nodes, raw.Edges); err != nil {
					return nil, err
				}
				return ui.saveScenario(dto)
			})
		})

	mcpTool(s, "export_scenario", "Export a scenario as JSON text that import_scenario accepts.",
		mcp.ObjectSchema(idProp, "id"), true, false,
		func(ctx context.Context, a mcpScenarioArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				dto, err := ui.loadScenario(a.ID)
				if err != nil {
					return nil, err
				}
				v := scenarioView(dto)
				delete(v, "open")
				data, _ := json.MarshalIndent(v, "", "  ")
				return string(data), nil
			})
		})

	mcpTool(s, "open_scenario", "Open a scenario in the Flows editor and show the Flows section.",
		mcp.ObjectSchema(idProp, "id"), false, false,
		func(ctx context.Context, a mcpScenarioArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				id, err := findScenarioID(a.ID)
				if err != nil {
					return nil, err
				}
				if err := ui.openScenario(id); err != nil {
					return nil, err
				}
				ui.Window.Invalidate()
				return map[string]any{"open": id}, nil
			})
		})

	mcpTool(s, "run_scenario", "Run a scenario in the Flows editor (it is opened and shown) and, unless wait=false, wait for it to finish and return every step with status and body.",
		mcp.ObjectSchema(map[string]any{
			"id":             pStr("Scenario id or name"),
			"wait":           pBool("Wait for the run to finish (default true)"),
			"timeout_ms":     pInt("Wait limit, default 300000"),
			"max_body_chars": pInt("Body characters per step, default 4096"),
		}, "id"), false, false,
		func(ctx context.Context, a mcpScenarioArgs) (any, error) {
			v, err := ui.onUI(ctx, func() (any, error) {
				id, err := findScenarioID(a.ID)
				if err != nil {
					return nil, err
				}
				if err := ui.openScenario(id); err != nil {
					return nil, err
				}
				ed := ui.Flow
				if !ed.StartRunUnattended(ui.flowHost()) {
					msg := ed.Runner.Status()
					if msg == "" {
						msg = ed.Note()
					}
					if msg == "" {
						msg = "the scenario did not start"
					}
					return nil, errors.New(msg)
				}
				ui.Window.Invalidate()
				return ed.Runner, nil
			})
			if err != nil {
				return nil, err
			}
			r := v.(*flow.Runner)
			rec := r.LatestRun()
			chars := a.MaxBodyChars
			if chars <= 0 {
				chars = 4096
			}
			if a.Wait != nil && !*a.Wait {
				return map[string]any{"started": rec.Label}, nil
			}
			timeout := mcpRunTimeout
			if a.TimeoutMs > 0 {
				timeout = time.Duration(a.TimeoutMs) * time.Millisecond
			}
			deadline := time.Now().Add(timeout)
			for r.Running() {
				if time.Now().After(deadline) {
					out := runSummary(r, rec, chars)
					out["timed_out"] = true
					return out, nil
				}
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				case <-time.After(mcpPollEvery):
				}
			}
			out := runSummary(r, rec, chars)
			out["status"] = r.Status()
			return out, nil
		})

	mcpTool(s, "stop_scenario", "Stop the running scenario.",
		mcp.ObjectSchema(nil), false, false,
		func(ctx context.Context, _ struct{}) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				if ui.Flow == nil || !ui.Flow.Runner.Running() {
					return map[string]any{"running": false}, nil
				}
				ui.Flow.Runner.Stop()
				return map[string]any{"stopping": ui.Flow.Scenario.ID}, nil
			})
		})

	mcpTool(s, "get_scenario_runs", "Run history (latest last) of the scenario open in the editor.",
		mcp.ObjectSchema(map[string]any{"max_body_chars": pInt("Default 1024")}), true, false,
		func(ctx context.Context, a mcpScenarioArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				if ui.Flow == nil || ui.Flow.Scenario == nil {
					return map[string]any{"runs": []any{}}, nil
				}
				chars := a.MaxBodyChars
				if chars <= 0 {
					chars = 1024
				}
				r := ui.Flow.Runner
				runs := []map[string]any{}
				for _, rec := range r.Runs() {
					runs = append(runs, runSummary(r, rec, chars))
				}
				return map[string]any{"scenario_id": ui.Flow.Scenario.ID, "running": r.Running(), "status": r.Status(), "runs": runs}, nil
			})
		})
}

func addNodesEdges(dto *flow.ScenarioData, nodes, edges []map[string]any) error {
	starts := 0
	for _, raw := range nodes {
		if k, ok := patchKind(raw["kind"]); ok && k == flow.KindStart {
			starts++
		}
	}
	if starts > 1 {
		return errors.New("a scenario has exactly one start node")
	}
	if starts == 1 {
		dropStartNodes(dto)
	}
	for _, raw := range nodes {
		n, err := newNodeFrom(*dto, raw)
		if err != nil {
			return err
		}
		dto.Nodes = append(dto.Nodes, n)
	}
	if !hasStartNode(*dto) {
		start := flow.NewNodeData(flow.KindStart, 80, 200)
		dto.Nodes = append([]flow.NodeData{start}, dto.Nodes...)
	}
	for _, raw := range edges {
		e, err := mergeEdge(*dto, flow.NewEdgeData("", ""), raw)
		if err != nil {
			return err
		}
		dto.Edges = append(dto.Edges, e)
	}
	return nil
}

func hasStartNode(dto flow.ScenarioData) bool {
	for _, n := range dto.Nodes {
		if n.Kind == int(flow.KindStart) {
			return true
		}
	}
	return false
}

func dropStartNodes(dto *flow.ScenarioData) {
	gone := map[string]bool{}
	nodes := dto.Nodes[:0]
	for _, n := range dto.Nodes {
		if n.Kind == int(flow.KindStart) {
			gone[n.ID] = true
			continue
		}
		nodes = append(nodes, n)
	}
	dto.Nodes = nodes
	edges := dto.Edges[:0]
	for _, e := range dto.Edges {
		if !gone[e.From] && !gone[e.To] {
			edges = append(edges, e)
		}
	}
	dto.Edges = edges
}

func sideKey(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	switch s {
	case "left", "top", "right", "bottom":
		return s[:1]
	}
	return s
}
