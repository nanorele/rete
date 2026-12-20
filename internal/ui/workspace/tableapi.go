package workspace

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"

	"rete/pkg/jsontable"
)

const (
	TablePaneResponse = "response"
	TablePaneRequest  = "request"
	TableIndexColumn  = "#"
	tableRowsDefault  = 50
	tableRowsMax      = 1000
)

var (
	errTablePane     = errors.New(`pane must be "response" or "request"`)
	errTableBinary   = errors.New("the response is binary and cannot be shown as a table")
	errTableBusy     = errors.New("the request is still running; retry when it has finished")
	errTableNotTable = errors.New("the body is not JSON that can be shown as a table")
)

type TableColumnInfo struct {
	Name     string   `json:"name"`
	Count    int      `json:"count"`
	Filled   int      `json:"filled"`
	Fill     float64  `json:"fill"`
	Visible  bool     `json:"visible"`
	Position int      `json:"position"`
	Types    []string `json:"types"`
	Selected bool     `json:"selected,omitempty"`
}

type TableInfo struct {
	Pane           string            `json:"pane"`
	Enabled        bool              `json:"enabled"`
	Shape          string            `json:"shape"`
	Rows           int               `json:"rows"`
	ShownRows      int               `json:"shown_rows"`
	Documents      int               `json:"documents,omitempty"`
	Truncated      bool              `json:"truncated,omitempty"`
	SourceRows     int               `json:"source_rows,omitempty"`
	Depth          int               `json:"depth"`
	Columns        []TableColumnInfo `json:"columns"`
	Hidden         int               `json:"hidden"`
	CustomOrder    bool              `json:"custom_order"`
	SortColumn     string            `json:"sort_column,omitempty"`
	SortDescending bool              `json:"sort_descending,omitempty"`
	Filter         string            `json:"filter,omitempty"`
	SelectedRows   []int             `json:"selected_rows,omitempty"`
	SelectedColumn string            `json:"selected_column,omitempty"`
}

type TableColumnsChange struct {
	Hide           []string `json:"hide"`
	Show           []string `json:"show"`
	Order          []string `json:"order"`
	HideFillBelow  float64  `json:"hide_fill_below"`
	HideCountBelow int      `json:"hide_count_below"`
	ShowAll        bool     `json:"show_all"`
	Reset          bool     `json:"reset"`
}

func (t *RequestTab) tablePane(pane string) (*tableView, *SearchBox, *bool, error) {
	switch pane {
	case "", TablePaneResponse:
		return &t.RespTable, &t.RespSearch, &t.TableEnabled, nil
	case TablePaneRequest:
		return &t.ReqTable, &t.ReqSearch, &t.ReqTableEnabled, nil
	}
	return nil, nil, nil, errTablePane
}

func (t *RequestTab) tableSource(pane string) ([]byte, uint64, error) {
	if pane == TablePaneRequest {
		return t.ReqEditor.Bytes(), t.ReqEditor.TextGen(), nil
	}
	if t.respBinary {
		return nil, 0, errTableBinary
	}
	if t.isRequesting {
		return nil, 0, errTableBusy
	}
	return t.RespEditor.Bytes(), t.RespEditor.TextGen(), nil
}

func (t *RequestTab) tableLevelFor(pane string) (*tableView, *tableLevel, error) {
	v, box, _, err := t.tablePane(pane)
	if err != nil {
		return nil, nil, err
	}
	src, gen, err := t.tableSource(pane)
	if err != nil {
		return nil, nil, err
	}
	v.sync(src, gen, t.window)
	if v.building {
		v.seq++
		tbl, msg := buildTable(bytes.Clone(src))
		v.apply(tbl, msg)
	}
	l := v.level()
	if l == nil {
		return nil, nil, errTableNotTable
	}
	v.filter = searchFilter(box)
	v.applyFilter(l)
	return v, l, nil
}

func (t *RequestTab) invalidateTable() {
	if t.window != nil {
		t.window.Invalidate()
	}
}

func (l *tableLevel) colByName(name string) (int, bool) {
	for i, c := range l.tbl.Columns {
		if c.Name == name {
			return i, true
		}
	}
	return -1, false
}

func (l *tableLevel) colsByName(names []string) ([]int, error) {
	out := make([]int, 0, len(names))
	for _, n := range names {
		tc, ok := l.colByName(n)
		if !ok {
			return nil, errors.New("unknown column: " + n)
		}
		out = append(out, tc)
	}
	return out, nil
}

func columnTypes(c jsontable.Column) []string {
	var out []string
	for k := jsontable.Null; k <= jsontable.Template; k++ {
		if c.Has(k) {
			out = append(out, k.String())
		}
	}
	return out
}

func (t *RequestTab) tableInfo(pane string, v *tableView, l *tableLevel) TableInfo {
	_, _, enabled, _ := t.tablePane(pane)
	if pane == "" {
		pane = TablePaneResponse
	}
	tbl := l.tbl
	info := TableInfo{
		Pane:        pane,
		Enabled:     *enabled,
		Shape:       tbl.Shape.String(),
		Rows:        tbl.Rows(),
		ShownRows:   len(l.order),
		Documents:   tbl.Documents,
		Truncated:   tbl.Truncated,
		Depth:       len(v.levels) - 1,
		Hidden:      len(l.hidden),
		CustomOrder: l.custom,
		Filter:      l.filter,
	}
	if tbl.Truncated {
		info.SourceRows = tbl.SourceRows
	}
	add := func(tc, pos int) {
		c := tbl.Columns[tc]
		fill := 0.0
		if tbl.Rows() > 0 {
			fill = float64(c.Filled) / float64(tbl.Rows())
		}
		info.Columns = append(info.Columns, TableColumnInfo{
			Name: c.Name, Count: c.Count, Filled: c.Filled, Fill: fill, Visible: pos >= 0, Position: pos,
			Types: columnTypes(c), Selected: tc == l.selColT,
		})
	}
	for d, tc := range l.cols {
		add(tc, d)
	}
	for _, tc := range l.hidden {
		add(tc, -1)
	}
	switch {
	case l.sortCol == sortByIndex:
		info.SortColumn, info.SortDescending = TableIndexColumn, l.sortDesc
	case l.sortCol >= 0 && l.sortCol < len(tbl.Columns):
		info.SortColumn, info.SortDescending = tbl.Columns[l.sortCol].Name, l.sortDesc
	}
	if lo, hi := l.selRange(); lo >= 0 {
		info.SelectedRows = []int{lo, hi}
	}
	if l.selColT >= 0 {
		info.SelectedColumn = tbl.Columns[l.selColT].Name
	}
	return info
}

func (t *RequestTab) TableInfo(pane string) (TableInfo, error) {
	v, l, err := t.tableLevelFor(pane)
	if err != nil {
		return TableInfo{}, err
	}
	return t.tableInfo(pane, v, l), nil
}

func (t *RequestTab) SetTableMode(pane string, on bool) error {
	v, _, enabled, err := t.tablePane(pane)
	if err != nil {
		return err
	}
	*enabled = on
	if pane == TablePaneRequest {
		t.reqTableLive = on
	}
	if !on {
		v.release()
	}
	t.closeTextMenus(pane)
	t.CloseContextMenus()
	t.invalidateTable()
	return nil
}

func (t *RequestTab) closeTextMenus(pane string) {
	ctx := &t.RespCtx
	if pane == TablePaneRequest {
		ctx = &t.ReqCtx
	}
	ctx.Open = false
	if ctx.Preview.Open {
		ctx.Preview.Close()
	}
}

func (t *RequestTab) enableTable(pane string) {
	_, _, enabled, _ := t.tablePane(pane)
	if !*enabled {
		t.closeTextMenus(pane)
	}
	if pane == TablePaneRequest {
		t.reqTableLive = true
	}
	*enabled = true
	t.invalidateTable()
}

func (t *RequestTab) ChangeTableColumns(pane string, ch TableColumnsChange) (TableInfo, error) {
	v, l, err := t.tableLevelFor(pane)
	if err != nil {
		return TableInfo{}, err
	}
	hide, err := l.colsByName(ch.Hide)
	if err != nil {
		return TableInfo{}, err
	}
	show, err := l.colsByName(ch.Show)
	if err != nil {
		return TableInfo{}, err
	}
	order, err := l.colsByName(ch.Order)
	if err != nil {
		return TableInfo{}, err
	}
	if ch.Reset {
		l.resetCols()
	}
	if ch.ShowAll {
		l.showAll()
	}
	for _, tc := range show {
		l.showCol(tc)
	}
	rows := l.tbl.Rows()
	var rare []int
	for _, tc := range l.cols {
		c := l.tbl.Columns[tc]
		if (ch.HideCountBelow > 0 && c.Filled < ch.HideCountBelow) ||
			(ch.HideFillBelow > 0 && rows > 0 && float64(c.Filled)/float64(rows) < ch.HideFillBelow) {
			rare = append(rare, tc)
		}
	}
	for _, tc := range append(hide, rare...) {
		if d := slices.Index(l.cols, tc); d >= 0 {
			l.hideCol(d)
		}
	}
	if len(order) > 0 {
		front := make([]int, 0, len(l.cols))
		for _, tc := range order {
			if slices.Contains(l.cols, tc) && !slices.Contains(front, tc) {
				front = append(front, tc)
			}
		}
		for _, tc := range l.cols {
			if !slices.Contains(front, tc) {
				front = append(front, tc)
			}
		}
		l.cols = front
		l.custom = true
	}
	v.applyFilter(l)
	t.enableTable(pane)
	return t.tableInfo(pane, v, l), nil
}

func (t *RequestTab) SortTable(pane, column string, desc bool) (TableInfo, error) {
	v, l, err := t.tableLevelFor(pane)
	if err != nil {
		return TableInfo{}, err
	}
	switch column {
	case "":
		l.sortCol, l.sortDesc = noSort, false
	case TableIndexColumn:
		l.sortCol, l.sortDesc = sortByIndex, desc
	default:
		tc, ok := l.colByName(column)
		if !ok {
			return TableInfo{}, errors.New("unknown column: " + column)
		}
		l.sortCol, l.sortDesc = tc, desc
	}
	l.order = nil
	l.clearSel()
	v.applyFilter(l)
	t.enableTable(pane)
	return t.tableInfo(pane, v, l), nil
}

func (t *RequestTab) SetTableFilter(pane, text string) (TableInfo, error) {
	_, box, _, err := t.tablePane(pane)
	if err != nil {
		return TableInfo{}, err
	}
	if _, _, err := t.tableLevelFor(pane); err != nil {
		return TableInfo{}, err
	}
	box.Editor.SetText(text)
	switch {
	case text != "":
		box.Open = true
	case box.Open && pane == TablePaneRequest:
		box.Close(&t.ReqEditor)
	case box.Open:
		box.Close(t.RespEditor)
	}
	v, l, err := t.tableLevelFor(pane)
	if err != nil {
		return TableInfo{}, err
	}
	if l.selRow >= len(l.order) || l.selAnch >= len(l.order) {
		l.selRow, l.selAnch = -1, -1
	}
	t.enableTable(pane)
	return t.tableInfo(pane, v, l), nil
}

func (t *RequestTab) SelectTable(pane string, from, to int, column string) (TableInfo, error) {
	v, l, err := t.tableLevelFor(pane)
	if err != nil {
		return TableInfo{}, err
	}
	switch {
	case column != "":
		tc, ok := l.colByName(column)
		if !ok || !slices.Contains(l.cols, tc) {
			return TableInfo{}, errors.New("unknown or hidden column: " + column)
		}
		l.selectCol(tc)
	case from < 0:
		l.clearSel()
	default:
		if from >= len(l.order) || to >= len(l.order) {
			return TableInfo{}, errors.New("row out of range")
		}
		if to < 0 {
			to = from
		}
		l.selectRow(from, false)
		l.selectRow(to, true)
		v.reveal(l, to, -1)
	}
	t.enableTable(pane)
	return t.tableInfo(pane, v, l), nil
}

func (t *RequestTab) OpenTableCell(pane string, row int, column string) (TableInfo, error) {
	v, l, err := t.tableLevelFor(pane)
	if err != nil {
		return TableInfo{}, err
	}
	col := -1
	if column != "" && column != TableIndexColumn {
		tc, ok := l.colByName(column)
		if !ok {
			return TableInfo{}, errors.New("unknown column: " + column)
		}
		col = slices.Index(l.cols, tc)
		if col < 0 {
			return TableInfo{}, errors.New("the column is hidden: " + column)
		}
	}
	if !v.drill(row, col) {
		return TableInfo{}, errors.New("that cell holds no nested object or array")
	}
	t.enableTable(pane)
	nl := v.level()
	v.applyFilter(nl)
	return t.tableInfo(pane, v, nl), nil
}

func (t *RequestTab) TableUp(pane string, levels int) (TableInfo, error) {
	v, _, err := t.tableLevelFor(pane)
	if err != nil {
		return TableInfo{}, err
	}
	to := 0
	if levels > 0 {
		to = max(len(v.levels)-1-levels, 0)
	}
	v.up(to)
	l := v.level()
	v.applyFilter(l)
	t.enableTable(pane)
	return t.tableInfo(pane, v, l), nil
}

func tableCellValue(l *tableLevel, cell jsontable.Cell) any {
	switch cell.Kind {
	case jsontable.String:
		return l.tbl.CopyText(cell)
	case jsontable.Template:
		return string(l.tbl.Raw(cell))
	}
	raw := l.tbl.Raw(cell)
	if json.Valid(raw) {
		return json.RawMessage(raw)
	}
	return string(raw)
}

func (t *RequestTab) TableRows(pane string, offset, limit int, columns []string) ([]map[string]any, int, error) {
	_, l, err := t.tableLevelFor(pane)
	if err != nil {
		return nil, 0, err
	}
	cols := l.cols
	if len(columns) > 0 {
		if cols, err = l.colsByName(columns); err != nil {
			return nil, 0, err
		}
	}
	if limit <= 0 {
		limit = tableRowsDefault
	}
	limit = min(limit, tableRowsMax)
	offset = max(offset, 0)
	out := []map[string]any{}
	for r := offset; r < len(l.order) && r < offset+limit; r++ {
		dataRow := l.order[r]
		m := map[string]any{TableIndexColumn: l.tbl.RowLabel(dataRow)}
		for _, tc := range cols {
			cell := l.tbl.Cell(dataRow, tc)
			if cell.Kind != jsontable.Missing {
				m[l.tbl.Columns[tc].Name] = tableCellValue(l, cell)
			}
		}
		out = append(out, m)
	}
	return out, len(l.order), nil
}
