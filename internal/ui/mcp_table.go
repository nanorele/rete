package ui

import (
	"context"
	"errors"

	"rete/internal/ui/workspace"
	"rete/pkg/mcp"
)

type mcpTableRef struct {
	TabIndex *int   `json:"tab_index"`
	Pane     string `json:"pane"`
}

type mcpTableModeArgs struct {
	mcpTableRef
	Enabled bool `json:"enabled"`
}

type mcpTableColumnsArgs struct {
	mcpTableRef
	workspace.TableColumnsChange
}

type mcpTableSortArgs struct {
	mcpTableRef
	Column     string `json:"column"`
	Descending bool   `json:"descending"`
}

type mcpTableRowsArgs struct {
	mcpTableRef
	Offset  int      `json:"offset"`
	Limit   int      `json:"limit"`
	Columns []string `json:"columns"`
}

type mcpTableFilterArgs struct {
	mcpTableRef
	Text string `json:"text"`
}

type mcpTableSelectArgs struct {
	mcpTableRef
	FromRow *int   `json:"from_row"`
	ToRow   *int   `json:"to_row"`
	Column  string `json:"column"`
}

type mcpTableOpenArgs struct {
	mcpTableRef
	Row    int    `json:"row"`
	Column string `json:"column"`
}

type mcpTableUpArgs struct {
	mcpTableRef
	Levels int `json:"levels"`
}

func (ui *AppUI) tableTab(ref mcpTableRef) (*workspace.RequestTab, error) {
	i := ui.ActiveIdx
	if ref.TabIndex != nil {
		i = *ref.TabIndex
	}
	if i < 0 || i >= len(ui.Tabs) {
		if len(ui.Tabs) == 0 {
			return nil, errors.New("no request tab is open")
		}
		return nil, errors.New("tab index out of range")
	}
	return ui.Tabs[i], nil
}

func (ui *AppUI) onTable(ctx context.Context, ref mcpTableRef, fn func(t *workspace.RequestTab, pane string) (any, error)) (any, error) {
	return ui.onUI(ctx, func() (any, error) {
		t, err := ui.tableTab(ref)
		if err != nil {
			return nil, err
		}
		return fn(t, ref.Pane)
	})
}

func tableRefProps(extra map[string]any) map[string]any {
	props := map[string]any{
		"tab_index": pInt("Open tab index; default the active tab (list_tabs shows indices)"),
		"pane":      pEnum("Which body: the response (default) or the request body", workspace.TablePaneResponse, workspace.TablePaneRequest),
	}
	for k, v := range extra {
		props[k] = v
	}
	return props
}

func (ui *AppUI) registerMCPTableTools(s *mcp.Server) {
	strs := func(desc string) map[string]any { return pArr(desc, map[string]any{"type": "string"}) }

	mcpTool(s, "get_table", "Describe the table view of a tab's JSON body: shape, row counts, every column with how many rows have it (count) and how many have a non-empty value (filled, fill 0..1; null, \"\", [] and {} are empty), types, visibility and position, the sort, filter and selection. Columns are listed in display order, hidden ones last.",
		mcp.ObjectSchema(tableRefProps(nil)), true, false,
		func(ctx context.Context, a mcpTableRef) (any, error) {
			return ui.onTable(ctx, a, func(t *workspace.RequestTab, pane string) (any, error) {
				return t.TableInfo(pane)
			})
		})

	mcpTool(s, "set_table_mode", "Switch a tab's response or request body between the table view and the text view.",
		mcp.ObjectSchema(tableRefProps(map[string]any{"enabled": pBool("true = table view")}), "enabled"), false, false,
		func(ctx context.Context, a mcpTableModeArgs) (any, error) {
			return ui.onTable(ctx, a.mcpTableRef, func(t *workspace.RequestTab, pane string) (any, error) {
				if err := t.SetTableMode(pane, a.Enabled); err != nil {
					return nil, err
				}
				if pane == "" {
					pane = workspace.TablePaneResponse
				}
				return map[string]any{"pane": pane, "enabled": a.Enabled}, nil
			})
		})

	mcpTool(s, "update_table_columns", "Hide, show and reorder table columns; turns the table view on. Steps run in this order: reset, show_all, show, hide rare columns (hide_fill_below / hide_count_below), hide, order. Example: hide rarely used columns with hide_fill_below=0.5. The last visible column is never hidden.",
		mcp.ObjectSchema(tableRefProps(map[string]any{
			"hide":             strs("Column names to hide"),
			"show":             strs("Hidden column names to show again"),
			"order":            strs("Column names to move to the front, in this order"),
			"hide_fill_below":  map[string]any{"type": "number", "description": "Hide visible columns that have a non-empty value in less than this fraction of rows (0..1); null, \"\", [] and {} count as empty"},
			"hide_count_below": pInt("Hide visible columns that have a non-empty value in fewer rows than this"),
			"show_all":         pBool("Show every hidden column"),
			"reset":            pBool("Back to the default: all columns, the ones with the most non-empty values first"),
		})), false, false,
		func(ctx context.Context, a mcpTableColumnsArgs) (any, error) {
			return ui.onTable(ctx, a.mcpTableRef, func(t *workspace.RequestTab, pane string) (any, error) {
				return t.ChangeTableColumns(pane, a.TableColumnsChange)
			})
		})

	mcpTool(s, "sort_table", `Sort the table by a column ("#" = row index); an empty column restores the original order.`,
		mcp.ObjectSchema(tableRefProps(map[string]any{
			"column":     pStr(`Column name, "#" or "" to clear`),
			"descending": pBool("Descending order"),
		})), false, false,
		func(ctx context.Context, a mcpTableSortArgs) (any, error) {
			return ui.onTable(ctx, a.mcpTableRef, func(t *workspace.RequestTab, pane string) (any, error) {
				return t.SortTable(pane, a.Column, a.Descending)
			})
		})

	mcpTool(s, "get_table_rows", `Read table rows as shown (after sort and filter). Each row has "#" (its index or key) plus the visible columns, or only the requested ones.`,
		mcp.ObjectSchema(tableRefProps(map[string]any{
			"offset":  pInt("First shown row, default 0"),
			"limit":   pInt("Rows to return, default 50, max 1000"),
			"columns": strs("Only these columns (hidden ones allowed)"),
		})), true, false,
		func(ctx context.Context, a mcpTableRowsArgs) (any, error) {
			return ui.onTable(ctx, a.mcpTableRef, func(t *workspace.RequestTab, pane string) (any, error) {
				rows, total, err := t.TableRows(pane, a.Offset, a.Limit, a.Columns)
				if err != nil {
					return nil, err
				}
				return map[string]any{"total": total, "offset": max(a.Offset, 0), "rows": rows}, nil
			})
		})

	mcpTool(s, "filter_table", "Show only table rows containing the text (the pane's search box); empty text clears the filter.",
		mcp.ObjectSchema(tableRefProps(map[string]any{"text": pStr("Text to match, case-insensitive")})), false, false,
		func(ctx context.Context, a mcpTableFilterArgs) (any, error) {
			return ui.onTable(ctx, a.mcpTableRef, func(t *workspace.RequestTab, pane string) (any, error) {
				return t.SetTableFilter(pane, a.Text)
			})
		})

	mcpTool(s, "select_table", "Select shown rows from_row..to_row, or a whole column; from_row -1 (or nothing) clears the selection.",
		mcp.ObjectSchema(tableRefProps(map[string]any{
			"from_row": pInt("First shown row"),
			"to_row":   pInt("Last shown row, default from_row"),
			"column":   pStr("Select this column instead of rows"),
		})), false, false,
		func(ctx context.Context, a mcpTableSelectArgs) (any, error) {
			return ui.onTable(ctx, a.mcpTableRef, func(t *workspace.RequestTab, pane string) (any, error) {
				from, to := -1, -1
				if a.FromRow != nil {
					from = *a.FromRow
				}
				if a.ToRow != nil {
					to = *a.ToRow
				}
				return t.SelectTable(pane, from, to, a.Column)
			})
		})

	mcpTool(s, "open_table_cell", `Open a nested object or array in the table, like a double-click: row is the shown row, column the cell ("#" or "" opens the whole row).`,
		mcp.ObjectSchema(tableRefProps(map[string]any{
			"row":    pInt("Shown row index"),
			"column": pStr(`Column name, "#" or ""`),
		}), "row"), false, false,
		func(ctx context.Context, a mcpTableOpenArgs) (any, error) {
			return ui.onTable(ctx, a.mcpTableRef, func(t *workspace.RequestTab, pane string) (any, error) {
				return t.OpenTableCell(pane, a.Row, a.Column)
			})
		})

	mcpTool(s, "table_up", "Go back up from an opened nested value; levels=0 (default) returns to the top.",
		mcp.ObjectSchema(tableRefProps(map[string]any{"levels": pInt("How many levels up; 0 = to the top")})), false, false,
		func(ctx context.Context, a mcpTableUpArgs) (any, error) {
			return ui.onTable(ctx, a.mcpTableRef, func(t *workspace.RequestTab, pane string) (any, error) {
				return t.TableUp(pane, a.Levels)
			})
		})
}
