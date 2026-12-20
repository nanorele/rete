package ui

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"rete/internal/model"
	"rete/internal/persist"
	"rete/internal/ui/environments"
	"rete/internal/ui/sidebar"
	"rete/internal/ui/theme"
	"rete/pkg/mcp"
)

type mcpEnvVar struct {
	Key      string `json:"key"`
	Value    string `json:"value"`
	Type     string `json:"type,omitempty"`
	Disabled bool   `json:"disabled,omitempty"`
}

type mcpEnvArgs struct {
	ID        string       `json:"id"`
	Name      *string      `json:"name"`
	Color     *string      `json:"color"`
	Variables *[]mcpEnvVar `json:"variables"`
	Set       []mcpEnvVar  `json:"set"`
	Unset     []string     `json:"unset"`
	Activate  bool         `json:"activate"`
	After     string       `json:"after_id"`
	IDs       []string     `json:"ids"`
	JSON      string       `json:"json"`
}

func envVarItem() map[string]any {
	return pObj("variable", map[string]any{
		"key": pStr(""), "value": pStr(""), "type": pEnum("", "default", "secret"), "disabled": pBool(""),
	})
}

func toModelVars(in []mcpEnvVar) []model.EnvVar {
	out := make([]model.EnvVar, 0, len(in))
	for _, v := range in {
		if strings.TrimSpace(v.Key) == "" {
			continue
		}
		out = append(out, model.EnvVar{Key: strings.TrimSpace(v.Key), Value: v.Value, Type: v.Type, Disabled: v.Disabled})
	}
	return out
}

func fromModelVars(in []model.EnvVar) []mcpEnvVar {
	out := make([]mcpEnvVar, 0, len(in))
	for _, v := range in {
		out = append(out, mcpEnvVar{Key: v.Key, Value: v.Value, Type: v.Type, Disabled: v.Disabled})
	}
	return out
}

func validColor(c string) (string, error) {
	c = strings.TrimSpace(c)
	if c == "" {
		return "", nil
	}
	if _, ok := theme.ParseHex(c); !ok {
		return "", errors.New("color must be a hex value like #3b82f6")
	}
	return c, nil
}

func (ui *AppUI) findEnv(id string) (*environments.EnvironmentUI, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, errors.New("id is required")
	}
	var byName []*environments.EnvironmentUI
	for _, e := range ui.Environments {
		if e == nil || e.Data == nil {
			continue
		}
		if e.Data.ID == id {
			return e, nil
		}
		if !e.IsSeparator && e.Data.Name == id {
			byName = append(byName, e)
		}
	}
	switch len(byName) {
	case 1:
		return byName[0], nil
	case 0:
		return nil, errors.New("environment not found: " + id)
	}
	return nil, errors.New("several environments are named " + strconv.Quote(id) + "; use the id")
}

func (ui *AppUI) envSummary(e *environments.EnvironmentUI) map[string]any {
	out := map[string]any{"id": e.Data.ID}
	if e.IsSeparator {
		out["separator"] = true
		return out
	}
	out["name"] = e.Data.Name
	out["active"] = e.Data.ID == ui.ActiveEnvID
	out["variables"] = len(e.Data.Vars)
	if e.Data.HighlightColor != "" {
		out["color"] = e.Data.HighlightColor
	}
	return out
}

func (ui *AppUI) envDetail(e *environments.EnvironmentUI) map[string]any {
	out := ui.envSummary(e)
	if !e.IsSeparator {
		out["variables"] = fromModelVars(e.Data.Vars)
	}
	return out
}

func (ui *AppUI) afterEnvChange(e *environments.EnvironmentUI) error {
	var err error
	if e != nil && !e.IsSeparator {
		err = e.Save()
		if ui.EditingEnv == e {
			e.InitEditor()
		}
	}
	ui.activeEnvDirty = true
	ui.refreshActiveEnv()
	ui.saveState()
	if ui.Window != nil {
		ui.Window.Invalidate()
	}
	return err
}

func upsertVars(vars []model.EnvVar, set []mcpEnvVar, unset []string) []model.EnvVar {
	out := append([]model.EnvVar(nil), vars...)
	for _, s := range toModelVars(set) {
		found := false
		for i := range out {
			if out[i].Key == s.Key {
				if s.Type == "" {
					s.Type = out[i].Type
				}
				out[i] = s
				found = true
				break
			}
		}
		if !found {
			out = append(out, s)
		}
	}
	if len(unset) > 0 {
		drop := map[string]bool{}
		for _, k := range unset {
			drop[strings.TrimSpace(k)] = true
		}
		kept := out[:0]
		for _, v := range out {
			if !drop[v.Key] {
				kept = append(kept, v)
			}
		}
		out = kept
	}
	return out
}

func (ui *AppUI) registerMCPEnvTools(s *mcp.Server) {
	mcpTool(s, "list_environments", "List environments and separators in sidebar order; shows which one is active.",
		mcp.ObjectSchema(nil), true, false,
		func(ctx context.Context, _ struct{}) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				out := []map[string]any{}
				for _, e := range ui.Environments {
					if e != nil && e.Data != nil {
						out = append(out, ui.envSummary(e))
					}
				}
				return map[string]any{"active_id": ui.ActiveEnvID, "environments": out}, nil
			})
		})

	mcpTool(s, "get_environment", "Get an environment with all its variables.",
		mcp.ObjectSchema(map[string]any{"id": pStr("Environment id or name")}, "id"), true, false,
		func(ctx context.Context, a mcpEnvArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				e, err := ui.findEnv(a.ID)
				if err != nil {
					return nil, err
				}
				return ui.envDetail(e), nil
			})
		})

	mcpTool(s, "create_environment", "Create an environment.",
		mcp.ObjectSchema(map[string]any{
			"name":      pStr(""),
			"variables": pArr("", envVarItem()),
			"color":     pStr("Highlight colour, hex"),
			"activate":  pBool("Make it the active environment"),
		}, "name"), false, false,
		func(ctx context.Context, a mcpEnvArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				name := ""
				if a.Name != nil {
					name = *a.Name
				}
				color := ""
				if a.Color != nil {
					c, err := validColor(*a.Color)
					if err != nil {
						return nil, err
					}
					color = c
				}
				var vars []model.EnvVar
				if a.Variables != nil {
					vars = toModelVars(*a.Variables)
				}
				e := sidebar.AddEnvironment(ui.sidebarHost(), name, vars, color)
				if a.Activate {
					ui.ActiveEnvID = e.Data.ID
				}
				if err := ui.afterEnvChange(e); err != nil {
					return nil, err
				}
				return ui.envDetail(e), nil
			})
		})

	mcpTool(s, "update_environment", "Change an environment: rename, recolour, replace all variables, or upsert (set) / remove (unset) single variables.",
		mcp.ObjectSchema(map[string]any{
			"id":        pStr("Environment id or name"),
			"name":      pStr("New name"),
			"color":     pStr("Hex colour; \"\" removes it"),
			"variables": pArr("Replace all variables", envVarItem()),
			"set":       pArr("Add or overwrite these variables", envVarItem()),
			"unset":     pArr("Remove these variable keys", map[string]any{"type": "string"}),
		}, "id"), false, false,
		func(ctx context.Context, a mcpEnvArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				e, err := ui.findEnv(a.ID)
				if err != nil {
					return nil, err
				}
				if e.IsSeparator {
					return nil, errors.New("a separator has no content")
				}
				name, color := e.Data.Name, e.Data.HighlightColor
				if a.Name != nil {
					if name = strings.TrimSpace(*a.Name); name == "" {
						return nil, errors.New("name must not be empty")
					}
				}
				if a.Color != nil {
					if color, err = validColor(*a.Color); err != nil {
						return nil, err
					}
				}
				e.Data.Name, e.Data.HighlightColor = name, color
				if a.Variables != nil {
					e.Data.Vars = toModelVars(*a.Variables)
				}
				e.Data.Vars = upsertVars(e.Data.Vars, a.Set, a.Unset)
				if err := ui.afterEnvChange(e); err != nil {
					return nil, err
				}
				return ui.envDetail(e), nil
			})
		})

	mcpTool(s, "duplicate_environment", "Duplicate an environment (placed right after it).",
		mcp.ObjectSchema(map[string]any{"id": pStr("")}, "id"), false, false,
		func(ctx context.Context, a mcpEnvArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				e, err := ui.findEnv(a.ID)
				if err != nil {
					return nil, err
				}
				if e.IsSeparator {
					return nil, errors.New("a separator cannot be duplicated")
				}
				dup := sidebar.DuplicateEnvironment(ui.sidebarHost(), e)
				if dup == nil {
					return nil, errors.New("cannot duplicate this environment")
				}
				_ = ui.afterEnvChange(nil)
				return ui.envDetail(dup), nil
			})
		})

	mcpTool(s, "delete_environment", "Delete an environment or environment separator. Cannot be undone.",
		mcp.ObjectSchema(map[string]any{"id": pStr("")}, "id"), false, true,
		func(ctx context.Context, a mcpEnvArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				e, err := ui.findEnv(a.ID)
				if err != nil {
					return nil, err
				}
				if !sidebar.DeleteEnvironment(ui.sidebarHost(), e) {
					return nil, errors.New("environment not deleted")
				}
				_ = ui.afterEnvChange(nil)
				return map[string]any{"deleted": e.Data.ID, "active_id": ui.ActiveEnvID}, nil
			})
		})

	mcpTool(s, "set_active_environment", "Choose the active environment used to resolve {{variables}}; \"\" for none.",
		mcp.ObjectSchema(map[string]any{"id": pStr("Environment id or name, or \"\"")}, "id"), false, false,
		func(ctx context.Context, a mcpEnvArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				if strings.TrimSpace(a.ID) == "" {
					ui.ActiveEnvID = ""
				} else {
					e, err := ui.findEnv(a.ID)
					if err != nil {
						return nil, err
					}
					if e.IsSeparator {
						return nil, errors.New("a separator cannot be active")
					}
					ui.ActiveEnvID = e.Data.ID
				}
				_ = ui.afterEnvChange(nil)
				return map[string]any{"active_id": ui.ActiveEnvID}, nil
			})
		})

	mcpTool(s, "add_environment_separator", "Insert a separator line into the environments list.",
		mcp.ObjectSchema(map[string]any{"after_id": pStr("Insert after this environment; default at the end")}), false, false,
		func(ctx context.Context, a mcpEnvArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				var after *environments.EnvironmentUI
				if a.After != "" {
					e, err := ui.findEnv(a.After)
					if err != nil {
						return nil, err
					}
					after = e
				}
				sep := sidebar.AddEnvironmentSeparator(ui.sidebarHost(), after)
				if sep == nil {
					return nil, errors.New("separator not added")
				}
				return map[string]any{"id": sep.Data.ID}, nil
			})
		})

	mcpTool(s, "reorder_environments", "Set the order of environments and separators by id; unlisted ones follow in their current order.",
		mcp.ObjectSchema(map[string]any{"ids": pArr("", map[string]any{"type": "string"})}, "ids"), false, false,
		func(ctx context.Context, a mcpEnvArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				sidebar.ReorderEnvironments(ui.sidebarHost(), a.IDs)
				out := []map[string]any{}
				for _, e := range ui.Environments {
					out = append(out, ui.envSummary(e))
				}
				return out, nil
			})
		})

	mcpTool(s, "export_environment", "Export an environment as Postman JSON text.",
		mcp.ObjectSchema(map[string]any{"id": pStr("")}, "id"), true, false,
		func(ctx context.Context, a mcpEnvArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				e, err := ui.findEnv(a.ID)
				if err != nil {
					return nil, err
				}
				if e.IsSeparator {
					return nil, errors.New("a separator cannot be exported")
				}
				return string(environments.ExportPostman(e.Data)), nil
			})
		})

	mcpTool(s, "import_environment", "Import a Postman environment (JSON text).",
		mcp.ObjectSchema(map[string]any{"json": pStr("")}, "json"), false, false,
		func(ctx context.Context, a mcpEnvArgs) (any, error) {
			id := persist.NewRandomID()
			env, err := environments.ParseEnvironment(bytes.NewReader([]byte(a.JSON)), id)
			if err != nil || env == nil {
				return nil, errors.New("not a valid environment")
			}
			file := filepath.Join(persist.EnvironmentsDir(), id+".json")
			if err := persist.AtomicWriteFile(file, []byte(a.JSON)); err != nil {
				return nil, err
			}
			out, err := ui.onUI(ctx, func() (any, error) {
				e := &environments.EnvironmentUI{Data: env}
				ui.Environments = append(ui.Environments, e)
				if ui.ActiveEnvID == "" {
					ui.ActiveEnvID = env.ID
				}
				_ = ui.afterEnvChange(nil)
				return ui.envDetail(e), nil
			})
			if err != nil {
				_ = os.Remove(file)
			}
			return out, err
		})
}
