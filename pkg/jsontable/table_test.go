package jsontable

import (
	"strconv"
	"strings"
	"testing"
)

func mustBuild(t *testing.T, src string) *Table {
	t.Helper()
	tb, err := Build([]byte(src))
	if err != nil {
		t.Fatalf("Build(%.60q): %v", src, err)
	}
	return tb
}

func colNames(tb *Table) []string {
	out := make([]string, len(tb.Columns))
	for i, c := range tb.Columns {
		out[i] = c.Name
	}
	return out
}

func cellText(tb *Table, row, col int) string {
	return tb.CopyText(tb.Cell(row, col))
}

func TestUniformRecords(t *testing.T) {
	tb := mustBuild(t, `[{"id":1,"name":"alpha","ok":true},{"id":2,"name":"beta","ok":false}]`)
	if tb.Shape != ShapeRecords || tb.Rows() != 2 || strings.Join(colNames(tb), ",") != "id,name,ok" {
		t.Fatalf("shape=%v rows=%d cols=%v", tb.Shape, tb.Rows(), colNames(tb))
	}
	if cellText(tb, 1, 1) != "beta" || tb.Cell(0, 0).Kind != Number || tb.Cell(1, 2).Kind != Bool {
		t.Fatal("cell values/kinds wrong")
	}
	if !tb.Columns[0].Numeric() || tb.Columns[1].Numeric() {
		t.Error("numeric column detection")
	}
	if tb.RowLabel(1) != "1" || tb.Keyed() || tb.RowLabel(9) != "" {
		t.Error("array rows are labelled by index")
	}
	if string(tb.Raw(tb.RowCell(0))) != `{"id":1,"name":"alpha","ok":true}` {
		t.Errorf("row raw = %s", tb.Raw(tb.RowCell(0)))
	}
	if tb.Cell(-1, 0).Kind != Missing || tb.Cell(0, 99).Kind != Missing || tb.RowCell(5).Kind != Missing {
		t.Error("out of range cells must be Missing")
	}
}

func TestSparseNestedRecords(t *testing.T) {
	src := `[
	  {"type":"incoming","id":"m1","sender":{"name":"placeholder","kind":"channel"},"tags":["a","b"]},
	  {"type":"outgoing","id":"m2","quoted":{"id":"m1","meta":{"deep":{"deeper":{"deepest":1}}}}},
	  {"type":"incoming","id":"m3","sender":"plain string","extra":null,"empty":{}}
	]`
	tb := mustBuild(t, src)
	want := []string{"type", "id", "sender.name", "sender.kind", "tags", "quoted.id", "quoted.meta.deep.deeper", "sender", "extra", "empty"}
	if got := colNames(tb); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("columns = %v\nwant      %v", got, want)
	}
	idx := map[string]int{}
	for i, n := range colNames(tb) {
		idx[n] = i
	}
	if tb.Cell(1, idx["sender.name"]).Kind != Missing || tb.Cell(2, idx["tags"]).Kind != Missing {
		t.Error("absent fields must stay Missing")
	}
	if c := tb.Cell(0, idx["tags"]); c.Kind != Array || c.N != 2 {
		t.Errorf("arrays are kept as drillable cells, got %+v", c)
	}
	if c := tb.Cell(1, idx["quoted.meta.deep.deeper"]); c.Kind != Object || c.N != 1 {
		t.Errorf("flattening stops at FlattenDepth, got %+v", c)
	}
	if tb.Cell(2, idx["extra"]).Kind != Null || tb.Cell(2, idx["empty"]).Kind != Object {
		t.Error("null and empty objects must be kept as values")
	}
	if !tb.Columns[idx["sender"]].Has(String) || tb.Columns[idx["sender"]].Has(Number) {
		t.Error("column kinds")
	}
	if tb.Columns[idx["sender"]].Path[0] != "sender" || len(tb.Columns[idx["sender.name"]].Path) != 2 {
		t.Error("columns must keep their key path")
	}
}

func TestMixedArray(t *testing.T) {
	tb := mustBuild(t, `[{"a":1},2,"three",[4],{},null]`)
	names := colNames(tb)
	if tb.Shape != ShapeRecords || strings.Join(names, ",") != "a,"+ValueColumn {
		t.Fatalf("mixed columns = %v", names)
	}
	if cellText(tb, 1, 1) != "2" || cellText(tb, 2, 1) != "three" || tb.Cell(3, 1).Kind != Array || tb.Cell(4, 1).Kind != Object || tb.Cell(5, 1).Kind != Null {
		t.Error("non-object elements land in the value column")
	}
	tb = mustBuild(t, `[{},{}]`)
	if len(tb.Columns) != 1 || tb.Columns[0].Name != ValueColumn {
		t.Errorf("rows of empty objects still need a column: %v", colNames(tb))
	}
}

func TestValuesAndMatrix(t *testing.T) {
	tb := mustBuild(t, `[1,"two",true,null]`)
	if tb.Shape != ShapeValues || len(tb.Columns) != 1 || tb.Rows() != 4 || cellText(tb, 1, 0) != "two" {
		t.Fatalf("values: %v %d", tb.Shape, tb.Rows())
	}
	tb = mustBuild(t, `[[1,2,3],[4],[]]`)
	if tb.Shape != ShapeMatrix || strings.Join(colNames(tb), ",") != "0,1,2" {
		t.Fatalf("matrix: %v %v", tb.Shape, colNames(tb))
	}
	if cellText(tb, 0, 2) != "3" || tb.Cell(1, 1).Kind != Missing || tb.Cell(2, 0).Kind != Missing {
		t.Error("ragged matrix cells")
	}
	tb = mustBuild(t, `[]`)
	if tb.Rows() != 0 || tb.Shape != ShapeRecords {
		t.Error("empty array is an empty record table")
	}
}

func TestObjectShapes(t *testing.T) {
	tb := mustBuild(t, `{"u1":{"name":"a","age":3},"u2":{"name":"b","city":"x"}}`)
	if tb.Shape != ShapeObjectMap || !tb.Keyed() || tb.RowLabel(1) != "u2" || strings.Join(colNames(tb), ",") != "name,age,city" {
		t.Fatalf("object map: %v %v", tb.Shape, colNames(tb))
	}
	if tb.Cell(0, 2).Kind != Missing || cellText(tb, 1, 2) != "x" {
		t.Error("object map sparse cells")
	}

	tb = mustBuild(t, `{"total":2,"meta":{"page":1,"links":{"next":"n"}},"data":[{"id":1},{"id":2}],"flag":false}`)
	if tb.Shape != ShapeKeyValue || len(tb.Columns) != 1 {
		t.Fatalf("key/value: %v %v", tb.Shape, colNames(tb))
	}
	var labels []string
	for i := range tb.Rows() {
		labels = append(labels, tb.RowLabel(i))
	}
	if strings.Join(labels, ",") != "total,meta.page,meta.links.next,data,flag" {
		t.Fatalf("key/value rows = %v", labels)
	}
	data := tb.Cell(3, 0)
	if data.Kind != Array || data.N != 2 {
		t.Fatalf("data cell = %+v", data)
	}
	sub, err := BuildCell(tb.Src, data)
	if err != nil || sub.Shape != ShapeRecords || sub.Rows() != 2 || cellText(sub, 1, 0) != "2" {
		t.Fatalf("drill into data: %v", err)
	}
	tb = mustBuild(t, `{"only":{"a":1}}`)
	if tb.Shape != ShapeKeyValue || tb.RowLabel(0) != "only.a" {
		t.Errorf("single nested object is key/value: %v %q", tb.Shape, tb.RowLabel(0))
	}
	tb = mustBuild(t, `{}`)
	if tb.Shape != ShapeKeyValue || tb.Rows() != 0 || !tb.Keyed() {
		t.Error("empty object")
	}
}

func TestScalarAndDocuments(t *testing.T) {
	tb := mustBuild(t, `"just text"`)
	if tb.Shape != ShapeScalar || tb.Rows() != 1 || tb.RowLabel(0) != "$" || cellText(tb, 0, 0) != "just text" {
		t.Fatalf("scalar: %+v", tb)
	}
	tb = mustBuild(t, "{\"a\":1}\n{\"a\":2,\"b\":3}\n")
	if tb.Documents != 2 || tb.Shape != ShapeRecords || tb.Rows() != 2 || strings.Join(colNames(tb), ",") != "a,b" {
		t.Fatalf("ndjson: docs=%d cols=%v", tb.Documents, colNames(tb))
	}
	tb = mustBuild(t, `{"id": {{placeholder_id}}, "name": "{{placeholder_name}}"}`)
	if tb.Cell(0, 0).Kind != Template || cellText(tb, 0, 0) != "{{placeholder_id}}" {
		t.Errorf("template values: %+v", tb.Cell(0, 0))
	}
	if _, err := Build([]byte(`{"a":`)); err == nil {
		t.Error("invalid JSON must fail")
	}
}

func TestDuplicateKeysLastWins(t *testing.T) {
	tb := mustBuild(t, `[{"a":1,"a":2}]`)
	if len(tb.Columns) != 1 || cellText(tb, 0, 0) != "2" {
		t.Errorf("duplicate key: %v %q", colNames(tb), cellText(tb, 0, 0))
	}
}

func TestColumnAndCellLimits(t *testing.T) {
	var b strings.Builder
	b.WriteString("[{")
	for i := range MaxColumns + 5 {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(`"k` + strconv.Itoa(i) + `":1`)
	}
	b.WriteString("}]")
	tb := mustBuild(t, b.String())
	if len(tb.Columns) != MaxColumns || !tb.Truncated {
		t.Errorf("columns capped at %d, got %d truncated=%v", MaxColumns, len(tb.Columns), tb.Truncated)
	}

	b.Reset()
	b.WriteString("[[")
	for i := range MaxColumns + 3 {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.Itoa(i))
	}
	b.WriteString("]]")
	tb = mustBuild(t, b.String())
	if len(tb.Columns) != MaxColumns || !tb.Truncated {
		t.Errorf("matrix columns capped, got %d", len(tb.Columns))
	}
}

func TestDisplay(t *testing.T) {
	tb := mustBuild(t, `[{"s":"line1\nline2\ttab \u00e9 \ud83d\ude00 \"q\" \/","n":12.50,"o":{"k":{"x":{"y":{"z":1}}}},"a":[1],"e":[],"b":null,"long":"abcdefghij"}]`)
	get := func(name string, n int) (string, bool) {
		for i, c := range tb.Columns {
			if c.Name == name {
				return tb.Display(tb.Cell(0, i), n)
			}
		}
		t.Fatalf("no column %q in %v", name, colNames(tb))
		return "", false
	}
	if s, cut := get("s", 100); cut || s != "line1↵line2 tab é 😀 \"q\" /" {
		t.Errorf("string display = %q cut=%v", s, cut)
	}
	if s, _ := get("n", 100); s != "12.50" {
		t.Errorf("numbers keep their source text, got %q", s)
	}
	if s, _ := get("o.k.x.y", 100); s != "{ 1 key }" {
		t.Errorf("object summary = %q", s)
	}
	if s, _ := get("a", 100); s != "[ 1 item ]" {
		t.Errorf("array summary = %q", s)
	}
	if s, _ := get("e", 100); s != "[]" {
		t.Errorf("empty array summary = %q", s)
	}
	if s, _ := get("b", 100); s != "null" {
		t.Errorf("null = %q", s)
	}
	if s, cut := get("long", 4); s != "abcd" || !cut {
		t.Errorf("truncation = %q %v", s, cut)
	}
	if s, cut := get("long", 0); s != "a" || !cut {
		t.Errorf("non-positive width shows one rune, got %q", s)
	}
	if s, _ := tb.Display(Cell{}, 5); s != "" {
		t.Error("missing cells display empty")
	}
	for c, want := range map[Cell]string{
		{Kind: Object, N: 0}: "{}", {Kind: Object, N: 4}: "{ 4 keys }",
		{Kind: Array, N: 7}: "[ 7 items ]", {Kind: String}: "",
	} {
		if got := Summary(c); got != want {
			t.Errorf("Summary(%+v) = %q", c, got)
		}
	}
	if s, cut := capRunes("éééé", 2); s != "éé" || !cut {
		t.Errorf("capRunes = %q", s)
	}
	if s, cut := capRunes("ab", 2); s != "ab" || cut {
		t.Errorf("capRunes exact = %q", s)
	}
	if s, _ := displayString([]byte(`"\u12"`), 10); s != `\u12` {
		t.Errorf("broken escape display = %q", s)
	}
	if s, _ := displayString([]byte(`"\b\f\u0001x"`), 10); s != "\uFFFDx" {
		t.Errorf("control escapes display = %q", s)
	}
	if tb.CopyText(Cell{}) != "" || tb.Raw(Cell{Kind: String, Start: 5, End: 1}) != nil {
		t.Error("invalid spans copy nothing")
	}
}

func TestOrder(t *testing.T) {
	tb := mustBuild(t, `[{"v":10},{"v":"b"},{"v":2},{},{"v":null},{"v":"A"},{"v":true},{"v":[1,2]},{"v":1e1}]`)
	asc := tb.Order(0, false)
	var got []string
	for _, r := range asc {
		got = append(got, cellText(tb, r, 0))
	}
	if strings.Join(got, ",") != "2,10,1e1,A,b,true,[1,2],null," {
		t.Errorf("ascending = %v", got)
	}
	desc := tb.Order(0, true)
	if cellText(tb, desc[0], 0) != "null" || tb.Cell(desc[len(desc)-1], 0).Kind != Missing {
		t.Errorf("descending keeps missing last: first=%q", cellText(tb, desc[0], 0))
	}
	keyed := mustBuild(t, `{"b":{"x":1},"a":{"x":2}}`)
	if o := keyed.Order(-1, false); keyed.RowLabel(o[0]) != "a" {
		t.Error("sorting by the key column")
	}
	if o := tb.Order(-1, true); o[0] != tb.Rows()-1 {
		t.Error("sorting by index descending")
	}
	tpl := mustBuild(t, `[{"v":{{b}}},{"v":{{a}}}]`)
	if o := tpl.Order(0, false); cellText(tpl, o[0], 0) != "{{a}}" {
		t.Error("templates sort by text")
	}
	if tb.sortKey(Cell{Kind: Number, Start: 0, End: 1}).rank != 1 {
		t.Error("unparsable numbers sort as text")
	}
}

func TestRowMatches(t *testing.T) {
	tb := mustBuild(t, `{"first":{"name":"Placeholder","n":5},"second":{"name":"other","tags":["needle"]}}`)
	if !tb.RowMatches(0, "") || !tb.RowMatches(0, "placeholder") || tb.RowMatches(0, "needle") {
		t.Error("row filter on values")
	}
	if !tb.RowMatches(1, "NEEDLE") || !tb.RowMatches(1, "secon") {
		t.Error("row filter must search nested raw JSON and row keys")
	}
}

func TestShapeString(t *testing.T) {
	for s, want := range map[Shape]string{ShapeScalar: "scalar", ShapeRecords: "records", ShapeValues: "values", ShapeMatrix: "matrix", ShapeObjectMap: "object map", ShapeKeyValue: "key/value"} {
		if s.String() != want {
			t.Errorf("%d = %q", s, s.String())
		}
	}
}

func TestColumnsByFrequency(t *testing.T) {
	src := []byte(`[{"a":1},{"b":2,"c":3},{"b":4,"c":5,"a":null},{"c":6},{"c":7,"a":{"x":1},"a2":0}]`)
	tbl, err := Build(src)
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, c := range tbl.Columns {
		counts[c.Name] = c.Count
	}
	if counts["a"] != 2 || counts["b"] != 2 || counts["c"] != 4 || counts["a.x"] != 1 || counts["a2"] != 1 {
		t.Fatalf("counts = %v", counts)
	}
	var names []string
	for _, i := range tbl.ColumnsByFrequency() {
		names = append(names, tbl.Columns[i].Name)
	}
	if got := strings.Join(names, ","); got != "c,b,a,a.x,a2" {
		t.Errorf("order = %s", got)
	}
	empty, _ := Build([]byte(`[]`))
	if len(empty.ColumnsByFrequency()) != 0 {
		t.Error("an empty table has no columns")
	}
}

func TestColumnsByFrequencyCountsFilledValues(t *testing.T) {
	src := []byte(`[
		{"sparse":"","dense":"v","num":0},
		{"sparse":null,"dense":"v","num":1,"flag":false},
		{"sparse":[],"dense":"v","num":2},
		{"sparse":{},"dense":" ","num":3},
		{"sparse":"  ","dense":"v","list":[1]},
		{"sparse":"x","obj":{"k":1}}
	]`)
	tbl, err := Build(src)
	if err != nil {
		t.Fatal(err)
	}
	type cf struct{ count, filled int }
	got := map[string]cf{}
	for _, c := range tbl.Columns {
		got[c.Name] = cf{c.Count, c.Filled}
	}
	want := map[string]cf{
		"sparse": {6, 1}, "dense": {5, 4}, "num": {4, 4}, "flag": {1, 1}, "list": {1, 1}, "obj.k": {1, 1},
	}
	for name, w := range want {
		if got[name] != w {
			t.Errorf("%s: count/filled = %v, want %v", name, got[name], w)
		}
	}
	var names []string
	for _, i := range tbl.ColumnsByFrequency() {
		names = append(names, tbl.Columns[i].Name)
	}
	if got := strings.Join(names, ","); got != "dense,num,sparse,flag,list,obj.k" {
		t.Errorf("order = %s", got)
	}
	dup, _ := Build([]byte(`[{"a":"x","a":""},{"a":""}]`))
	if c := dup.Columns[0]; c.Count != 2 || c.Filled != 0 {
		t.Errorf("a repeated key keeps the last value: count=%d filled=%d", c.Count, c.Filled)
	}
	for _, tc := range []struct {
		src  string
		want bool
	}{{`""`, false}, {`" "`, false}, {`"a"`, true}, {`null`, false}, {`0`, true}, {`false`, true}, {`[]`, false}, {`[0]`, true}, {`{}`, false}, {`{"a":0}`, true}} {
		one, err := Build([]byte(tc.src))
		if err != nil {
			t.Fatal(err)
		}
		if got := one.Filled(one.Cell(0, 0)); got != tc.want {
			t.Errorf("Filled(%s) = %v, want %v", tc.src, got, tc.want)
		}
	}
	if (&Table{}).Filled(Cell{}) {
		t.Error("a missing cell is not filled")
	}
}
