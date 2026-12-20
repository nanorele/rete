package workspace

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"
)

const tableAPISample = `[
  {"id":1,"name":"alpha","kind":"a","rare":"x","nested":{"deep":[1,2]}},
  {"id":2,"name":"beta","kind":"b"},
  {"id":3,"name":"gamma","kind":"a"},
  {"id":4,"name":"delta"}
]`

func apiTab(t *testing.T, body string) *RequestTab {
	t.Helper()
	tab := NewRequestTab("api")
	tab.PreviewEnabled = true
	tab.RespEditor.SetText(body)
	return tab
}

func colNames(info TableInfo, visible bool) string {
	var out []string
	for _, c := range info.Columns {
		if c.Visible == visible {
			out = append(out, c.Name)
		}
	}
	return strings.Join(out, ",")
}

func TestTableInfoWithoutFrame(t *testing.T) {
	tab := apiTab(t, tableAPISample)
	info, err := tab.TableInfo("")
	if err != nil {
		t.Fatal(err)
	}
	if info.Pane != TablePaneResponse || info.Enabled || info.Rows != 4 || info.ShownRows != 4 || info.Shape != "records" {
		t.Fatalf("info = %+v", info)
	}
	if got := colNames(info, true); got != "id,name,kind,rare,nested.deep" {
		t.Errorf("columns by frequency = %s", got)
	}
	c := info.Columns[3]
	if c.Name != "rare" || c.Count != 1 || c.Fill != 0.25 || c.Position != 3 || c.Types[0] != "string" {
		t.Errorf("rare column = %+v", c)
	}
	if _, err := tab.TableInfo("nope"); err != errTablePane {
		t.Errorf("bad pane: %v", err)
	}
	tab.RespEditor.SetText("plain words")
	if _, err := tab.TableInfo(""); err != errTableNotTable {
		t.Errorf("not a table: %v", err)
	}
	tab.isRequesting = true
	if _, err := tab.TableInfo(""); err != errTableBusy {
		t.Errorf("busy: %v", err)
	}
	tab.isRequesting = false
	tab.respBinary = true
	if _, err := tab.TableInfo(""); err != errTableBinary {
		t.Errorf("binary: %v", err)
	}
}

func TestTableAPIRequestPaneAndMode(t *testing.T) {
	tab := apiTab(t, "")
	tab.ReqEditor.SetText(`[{"k":{{v}}},{"k":2}]`)
	info, err := tab.TableInfo(TablePaneRequest)
	if err != nil || info.Pane != TablePaneRequest || info.Rows != 2 {
		t.Fatalf("request table: %+v %v", info, err)
	}
	if err := tab.SetTableMode(TablePaneRequest, true); err != nil || !tab.ReqTableEnabled {
		t.Fatal("request table mode on")
	}
	if err := tab.SetTableMode(TablePaneResponse, true); err != nil || !tab.TableEnabled {
		t.Fatal("response table mode on")
	}
	if tab.SetTableMode("x", true) == nil {
		t.Error("bad pane")
	}
}

func TestChangeTableColumns(t *testing.T) {
	tab := apiTab(t, tableAPISample)
	info, err := tab.ChangeTableColumns("", TableColumnsChange{HideFillBelow: 0.5})
	if err != nil {
		t.Fatal(err)
	}
	if colNames(info, true) != "id,name,kind" || colNames(info, false) != "rare,nested.deep" || info.Hidden != 2 || !tab.TableEnabled {
		t.Fatalf("hide rare: visible=%s hidden=%s", colNames(info, true), colNames(info, false))
	}
	info, _ = tab.ChangeTableColumns("", TableColumnsChange{Show: []string{"rare"}, Order: []string{"kind", "rare"}})
	if colNames(info, true) != "kind,rare,id,name" || !info.CustomOrder {
		t.Errorf("show+order = %s", colNames(info, true))
	}
	info, _ = tab.ChangeTableColumns("", TableColumnsChange{HideCountBelow: 4})
	if colNames(info, true) != "id,name" {
		t.Errorf("hide count below = %s", colNames(info, true))
	}
	info, _ = tab.ChangeTableColumns("", TableColumnsChange{ShowAll: true, Hide: []string{"id"}})
	if colNames(info, false) != "id" {
		t.Errorf("show all then hide = %s", colNames(info, false))
	}
	info, _ = tab.ChangeTableColumns("", TableColumnsChange{Reset: true})
	if info.Hidden != 0 || info.CustomOrder || colNames(info, true) != "id,name,kind,rare,nested.deep" {
		t.Errorf("reset = %+v", info)
	}
	if _, err := tab.ChangeTableColumns("", TableColumnsChange{Hide: []string{"missing"}}); err == nil || !strings.Contains(err.Error(), "missing") {
		t.Errorf("unknown column: %v", err)
	}
	for _, f := range []TableColumnsChange{{Show: []string{"?"}}, {Order: []string{"?"}}} {
		if _, err := tab.ChangeTableColumns("", f); err == nil {
			t.Error("unknown names are rejected")
		}
	}
	info, _ = tab.ChangeTableColumns("", TableColumnsChange{HideFillBelow: 2})
	if len(strings.Split(colNames(info, true), ",")) != 1 {
		t.Errorf("the last column stays visible: %s", colNames(info, true))
	}
}

func TestSortSelectFilterAndRows(t *testing.T) {
	tab := apiTab(t, tableAPISample)
	info, err := tab.SortTable("", "name", true)
	if err != nil || info.SortColumn != "name" || !info.SortDescending {
		t.Fatalf("sort: %+v %v", info, err)
	}
	rows, total, err := tab.TableRows("", 0, 2, nil)
	if err != nil || total != 4 || len(rows) != 2 || rows[0]["name"] != "gamma" || rows[0][TableIndexColumn] != "2" {
		t.Fatalf("rows = %v total=%d err=%v", rows, total, err)
	}
	if _, ok := rows[1]["rare"]; ok {
		t.Error("missing cells are omitted")
	}
	raw, _ := json.Marshal(rows)
	if !strings.Contains(string(raw), `"id":3`) {
		t.Errorf("numbers stay JSON: %s", raw)
	}
	info, _ = tab.SortTable("", TableIndexColumn, true)
	if info.SortColumn != TableIndexColumn {
		t.Error("index sort")
	}
	info, _ = tab.SortTable("", "", false)
	if info.SortColumn != "" {
		t.Error("clear sort")
	}
	if _, err := tab.SortTable("", "nope", false); err == nil {
		t.Error("unknown sort column")
	}
	rows, _, _ = tab.TableRows("", 0, 0, []string{"name"})
	if len(rows) != 4 || len(rows[0]) != 2 {
		t.Errorf("column subset = %v", rows)
	}
	if _, _, err := tab.TableRows("", 0, 1, []string{"nope"}); err == nil {
		t.Error("unknown row column")
	}

	info, _ = tab.SetTableFilter("", "GAMMA")
	if info.ShownRows != 1 || info.Filter != "GAMMA" || !tab.RespSearch.Open {
		t.Errorf("filter = %+v", info)
	}
	info, _ = tab.SetTableFilter("", "")
	if info.ShownRows != 4 || tab.RespSearch.Open {
		t.Error("clearing the filter")
	}

	info, _ = tab.SelectTable("", 1, 2, "")
	if len(info.SelectedRows) != 2 || info.SelectedRows[0] != 1 || info.SelectedRows[1] != 2 {
		t.Errorf("row selection = %v", info.SelectedRows)
	}
	info, _ = tab.SelectTable("", 3, -1, "")
	if info.SelectedRows[0] != 3 || info.SelectedRows[1] != 3 {
		t.Errorf("single row = %v", info.SelectedRows)
	}
	info, _ = tab.SelectTable("", 0, 0, "kind")
	if info.SelectedColumn != "kind" || info.SelectedRows != nil {
		t.Errorf("column selection = %+v", info)
	}
	info, _ = tab.SelectTable("", -1, -1, "")
	if info.SelectedColumn != "" || info.SelectedRows != nil {
		t.Error("clear selection")
	}
	if _, err := tab.SelectTable("", 9, 9, ""); err == nil {
		t.Error("row out of range")
	}
	if _, err := tab.SelectTable("", 0, 0, "nope"); err == nil {
		t.Error("unknown select column")
	}
}

func TestOpenTableCellAndUp(t *testing.T) {
	tab := apiTab(t, `{"total":2,"data":[{"id":1,"items":[{"sku":"a"},{"sku":"b"}]},{"id":2}]}`)
	info, err := tab.OpenTableCell("", 1, "value")
	if err != nil || info.Depth != 1 || info.Rows != 2 {
		t.Fatalf("open data: %+v %v", info, err)
	}
	info, err = tab.OpenTableCell("", 0, "items")
	if err != nil || info.Depth != 2 || info.Columns[0].Name != "sku" {
		t.Fatalf("open items: %+v %v", info, err)
	}
	if _, err := tab.OpenTableCell("", 0, "sku"); err == nil {
		t.Error("a scalar cell cannot be opened")
	}
	if _, err := tab.OpenTableCell("", 0, "nope"); err == nil {
		t.Error("unknown open column")
	}
	info, _ = tab.TableUp("", 1)
	if info.Depth != 1 {
		t.Errorf("up one = %d", info.Depth)
	}
	info, _ = tab.OpenTableCell("", 0, TableIndexColumn)
	if info.Depth != 2 || info.Shape != "key/value" {
		t.Errorf("open row object: %+v", info)
	}
	info, _ = tab.TableUp("", 0)
	if info.Depth != 0 {
		t.Errorf("up to root = %d", info.Depth)
	}
	tab.ChangeTableColumns("", TableColumnsChange{Hide: []string{"value"}})
}

func TestTableAPIBuildsLargeBodySynchronously(t *testing.T) {
	var b strings.Builder
	b.WriteString("[")
	for i := range 20000 {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(`{"n":1,"s":"` + strings.Repeat("p", 10) + `"}`)
	}
	b.WriteString("]")
	tab := apiTab(t, b.String())
	info, err := tab.TableInfo("")
	if err != nil || info.Rows != 20000 {
		t.Fatalf("large body: rows=%d err=%v", info.Rows, err)
	}
}

func TestTableColumnsOrderedByFilledValues(t *testing.T) {
	tab := apiTab(t, `[
  {"id":1,"note":"","tag":"t"},
  {"id":2,"note":null,"tag":"t"},
  {"id":3,"note":[]},
  {"id":4,"note":"n"}
]`)
	info, err := tab.TableInfo("")
	if err != nil {
		t.Fatal(err)
	}
	if got := colNames(info, true); got != "id,tag,note" {
		t.Fatalf("columns = %s, want the mostly empty note last", got)
	}
	note := info.Columns[2]
	if note.Count != 4 || note.Filled != 1 || note.Fill != 0.25 {
		t.Errorf("note = %+v", note)
	}
	info, err = tab.ChangeTableColumns("", TableColumnsChange{HideFillBelow: 0.5})
	if err != nil {
		t.Fatal(err)
	}
	if got := colNames(info, true); got != "id,tag" {
		t.Errorf("hide_fill_below goes by filled values: %s", got)
	}
	info, err = tab.ChangeTableColumns("", TableColumnsChange{Reset: true, HideCountBelow: 2})
	if err != nil {
		t.Fatal(err)
	}
	if got := colNames(info, true); got != "id,tag" {
		t.Errorf("hide_count_below goes by filled values: %s", got)
	}
}

func TestLargeTableDoesNotAliasTheEditorText(t *testing.T) {
	var b strings.Builder
	b.WriteString("[")
	for i := range 20000 {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(`{"n":1,"s":"` + strings.Repeat("p", 10) + `"}`)
	}
	b.WriteString("]")
	tab := apiTab(t, b.String())
	rows, _, err := tab.TableRows("", 0, 1, nil)
	if err != nil || len(rows) != 1 {
		t.Fatalf("rows: %v %v", rows, err)
	}
	live := tab.RespEditor.Bytes()
	for i := range live {
		live[i] = 'X'
	}
	data, err := json.Marshal(rows)
	if err != nil || !strings.Contains(string(data), `"pppppppppp"`) {
		t.Errorf("rows returned to another goroutine must not point into the editor's buffer: %s %v", data, err)
	}
}

func TestHidingTheSortedColumnKeepsRows(t *testing.T) {
	tab := apiTab(t, tableAPISample)
	if _, err := tab.SortTable("", "name", true); err != nil {
		t.Fatal(err)
	}
	info, err := tab.ChangeTableColumns("", TableColumnsChange{Hide: []string{"name"}})
	if err != nil || info.ShownRows != 4 || info.SortColumn != "" {
		t.Errorf("hiding the sorted column: shown=%d sort=%q err=%v", info.ShownRows, info.SortColumn, err)
	}
}

func TestTableFilterValidatesBeforeTouchingTheSearchBox(t *testing.T) {
	tab := apiTab(t, "not json at all")
	if _, err := tab.SetTableFilter("", "foo"); err == nil || tab.RespSearch.Open || tab.RespSearch.Editor.Text() != "" {
		t.Errorf("a body that is no table must leave the search box alone: open=%v err=%v", tab.RespSearch.Open, err)
	}
	tab = apiTab(t, tableAPISample)
	if info, err := tab.SetTableFilter("", "alpha"); err != nil || info.ShownRows != 1 || !tab.RespSearch.Open {
		t.Fatalf("filter: %+v %v", info, err)
	}
	if info, err := tab.SetTableFilter("", ""); err != nil || info.ShownRows != 4 || tab.RespSearch.Open {
		t.Errorf("clearing the filter closes the box: %+v open=%v %v", info, tab.RespSearch.Open, err)
	}
}

func TestEnteringTableModeClosesTextPreview(t *testing.T) {
	tab := apiTab(t, tableAPISample)
	tab.RespCtx.Open = true
	tab.RespCtx.Preview.Open = true
	if _, err := tab.SortTable("", "id", false); err != nil {
		t.Fatal(err)
	}
	if tab.RespCtx.Open || tab.RespCtx.Preview.Open || !tab.TableEnabled {
		t.Errorf("menu=%v preview=%v table=%v", tab.RespCtx.Open, tab.RespCtx.Preview.Open, tab.TableEnabled)
	}
}

func TestCellLabelShowsEllipsisWhenCut(t *testing.T) {
	tab := apiTab(t, `[{"s":"abcdefghijklmnop","n":1234567890123}]`)
	if _, err := tab.TableInfo(""); err != nil {
		t.Fatal(err)
	}
	tbl := tab.RespTable.level().tbl
	for c := range tbl.Columns {
		full := cellLabel(tbl, tbl.Cell(0, c), 40)
		short := cellLabel(tbl, tbl.Cell(0, c), 5)
		if runeLen(short) != 5 || !strings.HasSuffix(short, "…") || strings.HasSuffix(full, "…") {
			t.Errorf("column %s: short=%q full=%q", tbl.Columns[c].Name, short, full)
		}
	}
}

func TestParentFilterIsNotAppliedToAnOpenedCell(t *testing.T) {
	tab := apiTab(t, `[{"name":"alice","orders":[{"sku":"a1"},{"sku":"b2"},{"sku":"c3"}]},{"name":"bob","orders":[{"sku":"z"}]}]`)
	if info, err := tab.SetTableFilter("", "alice"); err != nil || info.ShownRows != 1 {
		t.Fatalf("filter: %+v %v", info, err)
	}
	info, err := tab.OpenTableCell("", 0, "orders")
	if err != nil || info.Depth != 1 || info.Rows != 3 || info.ShownRows != 3 || info.Filter != "" {
		t.Fatalf("the nested table starts unfiltered: %+v %v", info, err)
	}
	if rows, total, _ := tab.TableRows("", 0, 10, nil); total != 3 || len(rows) != 3 {
		t.Errorf("rows of the nested table: %d of %d", len(rows), total)
	}
	if info, _ = tab.SetTableFilter("", "b2"); info.ShownRows != 1 || info.Filter != "b2" {
		t.Errorf("a filter typed inside the nested table applies to it: %+v", info)
	}
	if info, _ = tab.SetTableFilter("", "alice"); info.ShownRows != 0 {
		t.Errorf("typing the parent's text again filters the nested table: %+v", info)
	}
	if info, _ = tab.TableUp("", 0); info.Depth != 0 || info.ShownRows != 1 || info.Filter != "alice" {
		t.Errorf("back at the parent its filter is in force: %+v", info)
	}
}

func sparseRecords(rows, keys int) string {
	var b strings.Builder
	b.WriteString("[")
	for i := range rows {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(`{"id":` + strconv.Itoa(i) + `,"k` + strconv.Itoa(i%keys) + `":1}`)
	}
	b.WriteString("]")
	return b.String()
}

func TestTruncatedTableSaysSo(t *testing.T) {
	tab := apiTab(t, sparseRecords(20000, 1000))
	info, err := tab.TableInfo("")
	if err != nil || !info.Truncated || info.Rows >= 20000 || info.SourceRows != 20000 {
		t.Fatalf("info: rows=%d source=%d truncated=%v err=%v", info.Rows, info.SourceRows, info.Truncated, err)
	}
	note := tableTruncationNote(tab.RespTable.level().tbl)
	if !strings.Contains(note, strconv.Itoa(info.Rows)) || !strings.Contains(note, "20000") {
		t.Errorf("note = %q", note)
	}
	small := apiTab(t, tableAPISample)
	if _, err := small.TableInfo(""); err != nil || tableTruncationNote(small.RespTable.level().tbl) != "" {
		t.Error("a complete table has no note")
	}
}

func TestTurningTableModeOffFreesTheTableButKeepsColumnChoices(t *testing.T) {
	tab := apiTab(t, tableAPISample)
	if _, err := tab.ChangeTableColumns("", TableColumnsChange{Hide: []string{"kind"}, Order: []string{"name"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := tab.SortTable("", "id", true); err != nil {
		t.Fatal(err)
	}
	if err := tab.SetTableMode("", false); err != nil {
		t.Fatal(err)
	}
	if tab.RespTable.level() != nil || tab.RespTable.built {
		t.Fatal("turning the table view off must release the built table")
	}
	if err := tab.SetTableMode("", true); err != nil {
		t.Fatal(err)
	}
	info, err := tab.TableInfo("")
	if err != nil || colNames(info, false) != "kind" || !strings.HasPrefix(colNames(info, true), "name,") || info.SortColumn != "id" || !info.SortDescending {
		t.Errorf("column choices survive: hidden=%q visible=%q sort=%q %v", colNames(info, false), colNames(info, true), info.SortColumn, err)
	}
}
