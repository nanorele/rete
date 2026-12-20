package workspace

import (
	"context"
	"image"
	"image/color"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"rete/internal/model"
	"rete/internal/ui/theme"
	"rete/internal/ui/widgets"
	"rete/pkg/jsontable"

	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/unit"
)

const tableSample = `[
  {"id":1,"name":"alpha","status":"ok","owner":{"name":"placeholder-a","team":"core"},"tags":["x","y"],"link":"https://example.invalid/one.png"},
  {"id":2,"name":"beta","owner":{"name":"placeholder-b"},"extra":null},
  {"id":3,"name":"gamma","status":"failed","tags":[]}
]`

func tableRig(t *testing.T, body string) *respBodyRig {
	t.Helper()
	rig := newRespBodyRig(t, body)
	rig.tab.TableEnabled = true
	rig.frame()
	rig.frame()
	return rig
}

func (rig *respBodyRig) tableOrigin() image.Point {
	return image.Pt(1, 0)
}

func (rig *respBodyRig) cellPoint(row, col int) (int, int) {
	v := &rig.tab.RespTable
	l := v.level()
	r := v.cellRect(l, row, col)
	o := rig.tableOrigin()
	return o.X + (r.Min.X+r.Max.X)/2, o.Y + (r.Min.Y+r.Max.Y)/2
}

func (rig *respBodyRig) headerPoint(col int) (int, int) {
	v := &rig.tab.RespTable
	l := v.level()
	x := l.idxW / 2
	if col >= 0 {
		x = l.idxW + l.colX(col) + l.colWidth(col)/2 - l.scrollX
	}
	o := rig.tableOrigin()
	return o.X + x, o.Y + v.headerH/2
}

func colIndex(t *testing.T, l *tableLevel, name string) int {
	t.Helper()
	for d, tc := range l.cols {
		if l.tbl.Columns[tc].Name == name {
			return d
		}
	}
	t.Fatalf("no column %q", name)
	return -1
}

func TestTableViewBuildsFromResponse(t *testing.T) {
	rig := tableRig(t, tableSample)
	v := &rig.tab.RespTable
	l := v.level()
	if l == nil || v.err != "" {
		t.Fatalf("table not built: err=%q", v.err)
	}
	if l.tbl.Rows() != 3 || len(l.order) != 3 {
		t.Fatalf("rows = %d", l.tbl.Rows())
	}
	names := []string{}
	for _, c := range l.tbl.Columns {
		names = append(names, c.Name)
	}
	if strings.Join(names, ",") != "id,name,status,owner.name,owner.team,tags,link,extra" {
		t.Errorf("columns = %v", names)
	}
	if len(l.colW) != len(names) || l.idxW <= 0 {
		t.Fatal("column widths not measured")
	}

	rig.tab.RespEditor.SetText(`{"broken":`)
	rig.frame()
	if v.level() != nil || rig.tab.respTableShown(nil) {
		t.Fatal("invalid JSON must fall back to the text view")
	}
	rig.tab.RespEditor.SetText("   ")
	rig.frame()
	if v.level() != nil || rig.tab.respTableShown(nil) {
		t.Fatal("an empty body must fall back to the text view")
	}
	rig.tab.RespEditor.SetText(`[{"k":1}]`)
	rig.frame()
	if v.level() == nil || v.level().tbl.Rows() != 1 {
		t.Fatal("a new response must rebuild the table")
	}
}

func TestTableViewSortByHeader(t *testing.T) {
	rig := tableRig(t, tableSample)
	v := &rig.tab.RespTable
	l := v.level()
	name := colIndex(t, l, "name")
	x, y := rig.headerPoint(name)
	rig.press(pointer.ButtonPrimary, x, y)
	if l.sortCol != noSort || l.selColT != l.cols[name] {
		t.Fatalf("a single header click selects the column without sorting: sort=%d sel=%d", l.sortCol, l.selColT)
	}
	rig.press(pointer.ButtonPrimary, x, y+1)
	if l.sortCol != l.cols[name] || l.sortDesc {
		t.Fatalf("a double click sorts ascending, got col=%d desc=%v", l.sortCol, l.sortDesc)
	}
	if l.selColT != -1 {
		t.Error("sorting clears the column selection")
	}
	rig.now += time.Second
	rig.press(pointer.ButtonPrimary, x, y)
	rig.press(pointer.ButtonPrimary, x, y+1)
	if l.sortCol != l.cols[name] || !l.sortDesc || l.tbl.CopyText(l.tbl.Cell(l.order[0], l.cols[name])) != "gamma" {
		t.Fatalf("another double click sorts descending: col=%d desc=%v", l.sortCol, l.sortDesc)
	}
	name = l.cols[name]
	l.setSort(name)
	l.refreshOrder("")
	if l.sortCol != noSort || l.order[0] != 0 {
		t.Error("third toggle restores source order")
	}
	l.setSort(sortByIndex)
	l.setSort(sortByIndex)
	l.refreshOrder("")
	if l.order[0] != 2 {
		t.Error("sorting by the index column descending")
	}
}

func TestTableViewDrillAndBack(t *testing.T) {
	rig := tableRig(t, `{"total":2,"data":[{"id":1,"items":[{"sku":"a"},{"sku":"b"}]},{"id":2}]}`)
	v := &rig.tab.RespTable
	root := v.level()
	if root.tbl.Shape != jsontable.ShapeKeyValue {
		t.Fatalf("root shape = %v", root.tbl.Shape)
	}
	x, y := rig.cellPoint(1, 0)
	rig.press(pointer.ButtonPrimary, x, y)
	rig.press(pointer.ButtonPrimary, x, y)
	if len(v.levels) != 2 || v.level().tbl.Rows() != 2 {
		t.Fatalf("double-click on an array cell must drill in, levels=%d", len(v.levels))
	}
	sub := v.level()
	items := colIndex(t, sub, "items")
	if !v.drill(0, items) || len(v.levels) != 3 || v.level().tbl.Rows() != 2 || v.level().tbl.Columns[0].Name != "sku" {
		t.Fatal("drill into nested items")
	}
	if v.drill(0, -5) || v.drill(99, 0) {
		t.Error("invalid targets must not drill")
	}
	v.up(0)
	if len(v.levels) != 1 {
		t.Fatal("up(0) returns to the root")
	}
	v.drill(1, 0)
	if !v.drill(0, -1) || v.level().tbl.Shape != jsontable.ShapeKeyValue {
		t.Fatal("drilling on the row index opens the row object")
	}
	rig.r.Queue(key.Event{Name: key.NameDeleteBackward, State: key.Press})
	rig.frame()
	if len(v.levels) != 2 {
		t.Fatalf("Backspace goes up one level, levels=%d", len(v.levels))
	}
	rig.r.Queue(key.Event{Name: key.NameLeftArrow, Modifiers: key.ModAlt, State: key.Press})
	rig.frame()
	if len(v.levels) != 1 {
		t.Error("Alt+Left returns to the root")
	}
	v.up(5)
	if len(v.levels) != 1 {
		t.Error("up beyond the stack is ignored")
	}
}

func TestTableViewKeyboard(t *testing.T) {
	var sb strings.Builder
	sb.WriteString("[")
	for i := range 3 {
		if i > 0 {
			sb.WriteByte(',')
		}
		sb.WriteString(`{"i":` + strconv.Itoa(i) + `,"a":"` + strings.Repeat("w", 40) + `","b":"` + strings.Repeat("z", 40) + `","c":"` + strings.Repeat("q", 40) + `","d":{"k":[1]}}`)
	}
	sb.WriteString("]")
	rig := tableRig(t, sb.String())
	v := &rig.tab.RespTable
	l := v.level()
	x, y := rig.cellPoint(0, 0)
	rig.press(pointer.ButtonPrimary, x, y)
	if l.selRow != 0 {
		t.Fatalf("click selects the row, got %d", l.selRow)
	}
	send := func(name key.Name, mods key.Modifiers) {
		rig.r.Queue(key.Event{Name: name, Modifiers: mods, State: key.Press})
		rig.frame()
	}
	send(key.NameDownArrow, 0)
	if l.selRow != 1 {
		t.Errorf("down moves the row selection, got %d", l.selRow)
	}
	send(key.NameRightArrow, 0)
	if l.scrollX <= 0 || l.selRow != 1 {
		t.Errorf("right scrolls horizontally without changing the row: scroll=%d row=%d", l.scrollX, l.selRow)
	}
	send(key.NameLeftArrow, 0)
	if l.scrollX != 0 {
		t.Errorf("left scrolls back, got %d", l.scrollX)
	}
	send(key.NameEnd, 0)
	if l.scrollX == 0 {
		t.Error("End scrolls to the right edge")
	}
	send(key.NameHome, 0)
	if l.scrollX != 0 {
		t.Error("Home scrolls to the left edge")
	}
	send(key.NameEnd, key.ModShortcut)
	if l.selRow != 2 {
		t.Errorf("Ctrl+End selects the last row, got %d", l.selRow)
	}
	send(key.NameHome, key.ModShortcut)
	send(key.NameUpArrow, 0)
	send(key.NamePageDown, 0)
	send(key.NamePageUp, 0)
	if l.selRow != 0 {
		t.Errorf("selection is clamped, got %d", l.selRow)
	}
	if got := v.copySelection(l, -1); !strings.HasPrefix(got, `{"i":0,`) {
		t.Errorf("Ctrl+C on one row copies the row object, got %q", got)
	}
	send("C", key.ModShortcut)
	send(key.NameReturn, 0)
	if len(v.levels) != 2 || v.level().tbl.Shape != jsontable.ShapeKeyValue {
		t.Fatal("Enter opens the selected row")
	}
	v.up(0)
	l = v.level()
	send(key.NameLeftArrow, key.ModAlt)
	if len(v.levels) != 1 {
		t.Error("Alt+Left goes back")
	}
	if got := v.copyText(l, 0, colIndex(t, l, "a")); got != strings.Repeat("w", 40) {
		t.Errorf("copy text = %q", got)
	}
	if got := v.copyText(l, 0, -1); got != "0" {
		t.Errorf("copy of the index cell = %q", got)
	}
	if v.copyText(l, 9, 0) != "" {
		t.Error("copy out of range")
	}
}

func TestTableViewContextMenu(t *testing.T) {
	rig := tableRig(t, tableSample)
	v := &rig.tab.RespTable
	l := v.level()
	link := colIndex(t, l, "link")
	v.reveal(l, 0, link)
	rig.frame()
	x, y := rig.cellPoint(0, link)
	rig.press(pointer.ButtonSecondary, x, y)
	if !v.MenuOpen || v.menuCol != link || v.menuSrc.kind != previewLink {
		t.Fatalf("right-click on a link cell opens the menu with Preview: open=%v col=%d kind=%v", v.MenuOpen, v.menuCol, v.menuSrc.kind)
	}
	items := v.menuItems()
	byLabel := map[string]widgets.MenuItem{}
	for _, it := range items {
		byLabel[it.Label] = it
	}
	if byLabel["Preview"].Disabled || !byLabel["Open"].Disabled || byLabel["Copy value"].Disabled {
		t.Errorf("menu state: %+v", byLabel)
	}
	v.CopyBtn.Click()
	rig.frame()
	if v.MenuOpen {
		t.Error("Copy closes the menu")
	}

	tags := colIndex(t, l, "tags")
	v.openMenu(l, 0, tags, image.Pt(10, 10), false)
	if v.menuItems()[4].Disabled {
		t.Error("Open is enabled on a non-empty array")
	}
	v.OpenBtn.Click()
	rig.frame()
	if len(v.levels) != 2 {
		t.Fatal("Open drills in")
	}
	v.up(0)
	l = v.level()
	v.openMenu(l, 1, colIndex(t, l, "status"), image.Pt(10, 10), false)
	if !v.menuItems()[0].Disabled {
		t.Error("Copy value is disabled on a missing cell")
	}
	v.CopyRowBtn.Click()
	rig.frame()
	v.openMenu(l, 0, -1, image.Pt(10, 10), false)
	if !v.menuItems()[2].Disabled || v.menuItems()[4].Disabled {
		t.Error("index cell: no column name, Open the row")
	}
	v.CopyPathBtn.Click()
	rig.frame()
	v.openMenu(l, 0, 0, image.Pt(10, 10), false)
	v.CopyPathBtn.Click()
	rig.frame()
	v.openMenu(l, 0, -1, image.Pt(10, 10), false)
	v.OpenBtn.Click()
	rig.frame()
	if len(v.levels) != 2 {
		t.Error("Open on the index cell drills into the row")
	}
}

func TestTableViewPreviewFromCell(t *testing.T) {
	b64 := testPNGBase64(t, 6, 4, false)
	rig := tableRig(t, `[{"thumb":"`+b64+`","n":1}]`)
	v := &rig.tab.RespTable
	l := v.level()
	x, y := rig.cellPoint(0, 0)
	rig.press(pointer.ButtonSecondary, x, y)
	if !v.MenuOpen || v.menuSrc.kind != previewImage {
		t.Fatalf("image cell must enable Preview, kind=%v", v.menuSrc.kind)
	}
	v.PreviewBtn.Click()
	rig.frame()
	if !v.Preview.Open {
		t.Fatal("Preview opens the shared overlay")
	}
	waitPreview(t, &v.Preview, rig.frame)
	if v.Preview.natural != image.Pt(6, 4) {
		t.Fatalf("preview natural = %v err=%q", v.Preview.natural, v.Preview.errText)
	}
	rig.r.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	rig.frame()
	if v.Preview.Open {
		t.Error("Escape closes the table preview")
	}
	_ = l
	v.Preview.Open = true
	v.Preview.gen = v.gen + 1
	rig.frame()
	if v.Preview.Open {
		t.Error("a stale preview closes when the source changes")
	}
}

func TestTableViewFilterUsesSearch(t *testing.T) {
	rig := tableRig(t, tableSample)
	v := &rig.tab.RespTable
	rig.tab.RespSearch.Open = true
	rig.tab.RespSearch.Editor.SetText("GAMMA")
	rig.frame()
	l := v.level()
	if len(l.order) != 1 || l.order[0] != 2 {
		t.Fatalf("filter must keep matching rows only, got %v", l.order)
	}
	rig.tab.RespSearch.Editor.SetText("no-such-text")
	rig.frame()
	if len(l.order) != 0 {
		t.Error("non matching filter empties the view")
	}
	rig.tab.RespSearch.Open = false
	rig.frame()
	if len(l.order) != 3 {
		t.Error("closing search clears the filter")
	}
	if searchFilter(nil) != "" {
		t.Error("nil search box")
	}
}

func TestTableViewColumnResizeAndScroll(t *testing.T) {
	var b strings.Builder
	b.WriteString("[")
	for i := range 200 {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(`{"a":` + strconv.Itoa(i) + `,"b":"` + strings.Repeat("w", 40) + `","c":"` + strings.Repeat("z", 40) + `","d":"` + strings.Repeat("q", 40) + `"}`)
	}
	b.WriteString("]")
	rig := tableRig(t, b.String())
	v := &rig.tab.RespTable
	l := v.level()
	before := l.colW[0]
	edgeX := rig.tableOrigin().X + l.idxW + l.colW[0] - l.scrollX
	hy := rig.tableOrigin().Y + v.headerH/2
	rig.r.Queue(pointer.Event{Kind: pointer.Press, Position: f32.Pt(float32(edgeX), float32(hy)), Buttons: pointer.ButtonPrimary, Source: pointer.Mouse})
	rig.frame()
	rig.r.Queue(pointer.Event{Kind: pointer.Move, Position: f32.Pt(float32(edgeX+40), float32(hy)), Buttons: pointer.ButtonPrimary, Source: pointer.Mouse})
	rig.frame()
	rig.r.Queue(pointer.Event{Kind: pointer.Release, Position: f32.Pt(float32(edgeX+40), float32(hy)), Source: pointer.Mouse})
	rig.frame()
	if l.colW[0] != before+40 || l.sortCol != noSort {
		t.Errorf("dragging the header edge resizes the column without sorting: %d -> %d sort=%d", before, l.colW[0], l.sortCol)
	}
	if v.resizeHandleAt(l, 0) != -1 {
		t.Error("no handle at the index column")
	}

	v.reveal(l, 150, 3)
	if l.scrollY == 0 || l.scrollX == 0 {
		t.Errorf("reveal scrolls to the far cell: %d,%d", l.scrollX, l.scrollY)
	}
	v.reveal(l, 0, 0)
	if l.scrollY != 0 || l.scrollX != 0 {
		t.Errorf("reveal back to origin: %d,%d", l.scrollX, l.scrollY)
	}
	l.scrollY = 1 << 30
	l.scrollX = -50
	v.clampScroll(l)
	if l.scrollY != len(l.order)*v.rowH-(v.gridSize.Y-v.headerH) || l.scrollX != 0 {
		t.Errorf("clamp: %d,%d", l.scrollX, l.scrollY)
	}
	if r, c, hdr := v.hit(l, image.Pt(l.idxW+1, v.headerH+1)); hdr || c != 0 || r < 0 {
		t.Errorf("hit test: %d %d %v", r, c, hdr)
	}
}

func TestTableViewAsyncBuild(t *testing.T) {
	var b strings.Builder
	b.WriteString("[")
	for i := 0; b.Len() < tableSyncBuildMax+1024; i++ {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(`{"n":` + strconv.Itoa(i) + `,"s":"placeholder value"}`)
	}
	b.WriteString("]")
	rig := tableRig(t, b.String())
	v := &rig.tab.RespTable
	deadline := time.Now().Add(10 * time.Second)
	for v.building {
		if time.Now().After(deadline) {
			t.Fatal("async table build never finished")
		}
		time.Sleep(5 * time.Millisecond)
		rig.frame()
	}
	if v.level() == nil || v.level().tbl.Rows() < 1000 {
		t.Fatal("large body must be built in the background")
	}
	v.sync([]byte(b.String()), v.gen, nil)
	if v.building {
		t.Error("same generation must not rebuild")
	}
}

func TestTableToggleAndPersistence(t *testing.T) {
	rig := newVStackRig()
	fixWindow(t, rig)
	rig.tab.RespEditor.SetText(tableSample)
	rig.tab.HeadersExpanded = false
	rig.frames(3)
	rig.tab.TableBtn.Click()
	rig.tab.ReqTableBtn.Click()
	rig.frames(3)
	if !rig.tab.TableEnabled || !rig.tab.ReqTableEnabled {
		t.Fatal("table toggles must switch on")
	}
	if rig.tab.RespTable.level() == nil || rig.tab.ReqTable.level() == nil {
		t.Fatalf("both panes must render tables: resp=%q req=%q", rig.tab.RespTable.err, rig.tab.ReqTable.err)
	}
	if rig.tab.ReqTable.level().tbl.Shape != jsontable.ShapeKeyValue {
		t.Error("request body {\"a\":1} is a key/value table")
	}
	rig.tab.ReqEditor.SetText(`[{"k":"v"},{"k":"w"}]`)
	rig.frames(2)
	if rig.tab.ReqTable.level().tbl.Rows() != 2 {
		t.Error("editing the request body rebuilds its table")
	}
	ts := marshalTab(t, rig.tab)
	if !ts.ReqTable || !ts.RespTable {
		t.Fatalf("table flags must persist: %+v", ts)
	}
	back := TabFromState(ts)
	if !back.TableEnabled || !back.ReqTableEnabled {
		t.Error("table flags must be restored")
	}
	rig.tab.TableBtn.Click()
	rig.frames(2)
	if rig.tab.TableEnabled {
		t.Error("second click turns the response table off")
	}
	if ts := marshalTab(t, NewRequestTab("plain")); ts.ReqTable || ts.RespTable {
		t.Error("table mode is off by default")
	}
}

func TestTableHelpers(t *testing.T) {
	if s, cut := capRunesEllipsis("abcdef", 4); s != "abc…" || !cut {
		t.Errorf("ellipsis = %q", s)
	}
	if s, cut := capRunesEllipsis("ab", 4); s != "ab" || cut {
		t.Errorf("short = %q", s)
	}
	if s, _ := capRunesEllipsis("ab", 0); s != "" {
		t.Errorf("zero = %q", s)
	}
	var v tableView
	if v.level() != nil {
		t.Error("empty view has no level")
	}
	v.drill(0, 0)
	v.up(0)
	tbl, err := buildTable([]byte(`[1,2]`))
	if err != "" || tbl.Rows() != 2 {
		t.Fatal("buildTable")
	}
	if _, err := buildTable([]byte(`[`)); err == "" {
		t.Error("buildTable must report errors")
	}
	v.apply(tbl, "")
	l := v.level()
	l.measure(8, 4)
	if l.contentW() != l.colW[0] {
		t.Error("contentW")
	}
	if c, _ := l.colAt(l.contentW() + 5); c != -1 {
		t.Error("colAt beyond content")
	}
	for _, k := range []jsontable.Kind{jsontable.String, jsontable.Number, jsontable.Bool, jsontable.Null, jsontable.Object, jsontable.Template, jsontable.Missing} {
		_ = v.cellColor(jsontable.Cell{Kind: k})
	}
	if v.menuCell(nil).Kind != jsontable.Missing {
		t.Error("menuCell without level")
	}
	big, _ := buildTable([]byte(`[{"a":1},{"a":2}]`))
	big.Truncated = true
	big.Documents = 2
	v.apply(big, "")
	if v.level() == nil || v.level().tbl != big {
		t.Error("apply installs the table")
	}
	v.apply(nil, "boom")
	if v.err != "boom" || v.level() != nil {
		t.Error("apply error")
	}
}

func displayNames(l *tableLevel) string {
	names := make([]string, len(l.cols))
	for d, tc := range l.cols {
		names[d] = l.tbl.Columns[tc].Name
	}
	return strings.Join(names, ",")
}

func TestTableViewNoErrorMessages(t *testing.T) {
	for _, body := range []string{`{"broken":`, "", "plain words", `[{"k":1},`} {
		rig := tableRig(t, body)
		if rig.tab.respTableShown(nil) {
			t.Errorf("%q: the table must not take over a body it cannot show", body)
		}
		rig.tab.TableEnabled = false
		rig.frame()
		if rig.tab.RespEditor.Text() != body {
			t.Errorf("%q: the body must stay in the text view", body)
		}
	}
	rig := tableRig(t, `[{"k":1}]`)
	if !rig.tab.respTableShown(nil) {
		t.Fatal("valid JSON is shown as a table")
	}
	rig.tab.ReqTableEnabled = true
	rig.tab.ReqEditor.SetText("not json")
	if rig.tab.reqTableShown(nil) {
		t.Error("the request table must fall back as well")
	}
	rig.tab.ReqEditor.SetText(`[{"k":{{v}}}]`)
	if !rig.tab.reqTableShown(nil) {
		t.Error("a templated request body is shown as a table")
	}
}

func TestTableViewColumnsByFrequency(t *testing.T) {
	rig := tableRig(t, tableSample)
	l := rig.tab.RespTable.level()
	if got := displayNames(l); got != "id,name,status,owner.name,tags,owner.team,link,extra" {
		t.Errorf("display order = %s", got)
	}
}

func TestTableLevelHideShowMoveReset(t *testing.T) {
	rig := tableRig(t, tableSample)
	v := &rig.tab.RespTable
	l := v.level()
	status := colIndex(t, l, "status")
	l.sortCol = l.cols[status]
	if !l.hideCol(status) {
		t.Fatal("hide failed")
	}
	if strings.Contains(displayNames(l), "status") || len(l.hidden) != 1 || l.sortCol != noSort {
		t.Fatalf("after hide: %s hidden=%v sort=%d", displayNames(l), l.hidden, l.sortCol)
	}
	if len(l.cols) != 7 {
		t.Errorf("visible cols = %d", len(l.cols))
	}
	if l.hideCol(-1) || l.hideCol(len(l.cols)) {
		t.Error("out-of-range hide")
	}
	l.hideCol(colIndex(t, l, "id"))
	if !l.showCol(l.hidden[0]) || displayNames(l) != "name,status,owner.name,tags,owner.team,link,extra" {
		t.Errorf("show restores the frequency slot: %s", displayNames(l))
	}
	if l.showCol(999) {
		t.Error("showing a visible column")
	}
	l.showAll()
	if len(l.hidden) != 0 || displayNames(l) != "id,name,status,owner.name,tags,owner.team,link,extra" {
		t.Errorf("show all: %s", displayNames(l))
	}

	if !l.moveCol(0, 2) || displayNames(l) != "name,status,id,owner.name,tags,owner.team,link,extra" || !l.custom {
		t.Errorf("move right: %s", displayNames(l))
	}
	l.moveCol(2, 0)
	if displayNames(l) != "id,name,status,owner.name,tags,owner.team,link,extra" {
		t.Errorf("move left: %s", displayNames(l))
	}
	if l.moveCol(0, 0) || l.moveCol(-1, 1) || l.moveCol(0, 99) {
		t.Error("invalid moves must be rejected")
	}
	l.hideCol(0)
	l.resetCols()
	if l.custom || len(l.hidden) != 0 || len(l.cols) != 8 {
		t.Errorf("reset: %s", displayNames(l))
	}

	one := newTableLevel(mustTable(t, `[{"only":1}]`))
	if one.hideCol(0) {
		t.Error("the last visible column cannot be hidden")
	}
}

func mustTable(t *testing.T, src string) *jsontable.Table {
	t.Helper()
	tbl, err := jsontable.Build([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	return tbl
}

func TestTableViewKeepsColumnLayoutOnRebuild(t *testing.T) {
	rig := tableRig(t, tableSample)
	v := &rig.tab.RespTable
	l := v.level()
	l.hideCol(colIndex(t, l, "status"))
	l.moveCol(colIndex(t, l, "tags"), 0)
	l.sortCol, l.sortDesc = l.cols[colIndex(t, l, "name")], true
	rig.tab.RespEditor.SetText(`[{"id":9,"name":"delta","status":"ok","tags":[1],"fresh":true}]`)
	rig.frame()
	nl := v.level()
	if nl == l {
		t.Fatal("not rebuilt")
	}
	if got := displayNames(nl); got != "tags,id,name,fresh" {
		t.Errorf("rebuilt order = %s", got)
	}
	if len(nl.hidden) != 1 || nl.tbl.Columns[nl.hidden[0]].Name != "status" {
		t.Errorf("hidden = %v", nl.hidden)
	}
	if nl.sortCol < 0 || nl.tbl.Columns[nl.sortCol].Name != "name" || !nl.sortDesc {
		t.Errorf("sort = %d %v", nl.sortCol, nl.sortDesc)
	}
}

func TestTableViewHeaderDragMovesColumn(t *testing.T) {
	rig := tableRig(t, tableSample)
	v := &rig.tab.RespTable
	l := v.level()
	x0, y := rig.headerPoint(0)
	x2, _ := rig.headerPoint(2)
	drop := x2 + l.colWidth(2)/4
	rig.r.Queue(pointer.Event{Kind: pointer.Press, Position: f32.Pt(float32(x0), float32(y)), Buttons: pointer.ButtonPrimary, Source: pointer.Mouse})
	rig.frame()
	rig.r.Queue(pointer.Event{Kind: pointer.Move, Position: f32.Pt(float32(drop), float32(y)), Buttons: pointer.ButtonPrimary, Source: pointer.Mouse})
	rig.frame()
	if !v.colDragging {
		t.Fatal("dragging a header must start a column move")
	}
	rig.r.Queue(pointer.Event{Kind: pointer.Release, Position: f32.Pt(float32(drop), float32(y)), Source: pointer.Mouse})
	rig.frame()
	rig.frame()
	if got := displayNames(l); got != "name,status,id,owner.name,tags,owner.team,link,extra" {
		t.Errorf("after drag = %s", got)
	}
	if l.sortCol != noSort {
		t.Error("a drag must not sort")
	}
	x, y := rig.headerPoint(0)
	rig.press(pointer.ButtonPrimary, x, y)
	rig.press(pointer.ButtonPrimary, x, y)
	if l.sortCol != l.cols[0] {
		t.Error("a header double click still sorts")
	}
}

func TestTableViewHeaderMenu(t *testing.T) {
	rig := tableRig(t, tableSample)
	v := &rig.tab.RespTable
	l := v.level()
	x, y := rig.headerPoint(colIndex(t, l, "status"))
	rig.press(pointer.ButtonSecondary, x, y)
	if !v.MenuOpen || !v.menuHeader {
		t.Fatal("right-clicking a header opens the column menu")
	}
	labels := map[string]widgets.MenuItem{}
	for _, it := range v.menuItems() {
		labels[it.Label] = it
	}
	if _, ok := labels["Copy value"]; ok {
		t.Error("the header menu has no cell actions")
	}
	if labels["Hide column"].Disabled || labels["Move left"].Disabled || labels["Move right"].Disabled || !labels["Show hidden columns"].Disabled || !labels["Reset columns"].Disabled {
		t.Errorf("header menu state: %+v", labels)
	}
	v.HideBtn.Click()
	rig.frame()
	if strings.Contains(displayNames(l), "status") || v.MenuOpen {
		t.Fatalf("hide from the menu: %s", displayNames(l))
	}

	x, y = rig.headerPoint(0)
	rig.press(pointer.ButtonSecondary, x, y)
	nodes := v.menuNodes()
	var show widgets.MenuNode
	for _, n := range nodes {
		if n.Item.Label == "Show hidden columns" {
			show = n
		}
	}
	if show.Item.Disabled || len(show.Children) != 3 || show.Children[2].Item.Label != "status" {
		t.Fatalf("show submenu = %+v", show)
	}
	v.MoveRBtn.Click()
	rig.frame()
	if !strings.HasPrefix(displayNames(l), "name,id") {
		t.Errorf("move right from the menu: %s", displayNames(l))
	}
	rig.press(pointer.ButtonSecondary, x, y)
	v.showBtns[0].Click()
	rig.frame()
	if len(l.hidden) != 0 {
		t.Error("show from the submenu")
	}
	rig.press(pointer.ButtonSecondary, x, y)
	v.ResetBtn.Click()
	rig.frame()
	if l.custom || displayNames(l) != "id,name,status,owner.name,tags,owner.team,link,extra" {
		t.Errorf("reset from the menu: %s", displayNames(l))
	}
	x1, y1 := rig.headerPoint(1)
	rig.press(pointer.ButtonSecondary, x1, y1)
	v.MoveLBtn.Click()
	rig.frame()
	if !strings.HasPrefix(displayNames(l), "name,id") {
		t.Errorf("move left from the menu: %s", displayNames(l))
	}
	rig.press(pointer.ButtonSecondary, x1, y1)
	v.HideBtn.Click()
	rig.frame()
	rig.press(pointer.ButtonSecondary, x1, y1)
	v.ShowAllBtn.Click()
	rig.frame()
	if len(l.hidden) != 0 {
		t.Error("show all from the submenu")
	}
	ix, iy := rig.headerPoint(-1)
	rig.press(pointer.ButtonSecondary, ix, iy)
	for _, it := range v.menuItems() {
		if (it.Label == "Hide column" || it.Label == "Move left" || it.Label == "Move right") && !it.Disabled {
			t.Errorf("%s must be disabled on the index column", it.Label)
		}
	}
}

func TestTableViewStreamedResponse(t *testing.T) {
	rig := tableRig(t, "")
	tab := rig.tab
	tab.isRequesting = true
	tab.RespEditor.Append(`[{"id":1,"name":"al`)
	rig.frame()
	if tab.respTableShown(nil) {
		t.Fatal("the table must wait for the request to finish")
	}
	tab.RespEditor.Append(`pha"},{"id":2}]`)
	tab.isRequesting = false
	rig.frame()
	if !tab.respTableShown(nil) || tab.RespTable.level() == nil || tab.RespTable.level().tbl.Rows() != 2 {
		t.Fatal("a streamed body must be tabulated once complete")
	}
	before := tab.RespTable.level()
	tab.RespEditor.Append("\n" + `{"id":3}`)
	rig.frame()
	if l := tab.RespTable.level(); l == nil || l == before || l.tbl.Documents != 2 {
		t.Fatal("appended data must rebuild the table")
	}
}

func TestTableViewAfterExecuteRequest(t *testing.T) {
	var b strings.Builder
	b.WriteString("[")
	for i := range 40 {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(`{"id":` + strconv.Itoa(i) + `,"kind":"placeholder","nested":{"n":` + strconv.Itoa(i) + `}}`)
	}
	b.WriteString("]")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(b.String()))
	}))
	defer srv.Close()

	rig := tableRig(t, "")
	tab := rig.tab
	tab.URLInput.SetText(srv.URL)
	tab.Method = "GET"
	tab.ExecuteRequest(context.Background(), rig.win, nil)
	deadline := time.Now().Add(5 * time.Second)
	for tab.IsRequesting() {
		if time.Now().After(deadline) {
			t.Fatal("the request never finished")
		}
		tab.pumpAppendChan()
		tab.PumpResponse(nil)
		rig.frame()
		time.Sleep(5 * time.Millisecond)
	}
	rig.frame()
	l := tab.RespTable.level()
	if !tab.respTableShown(nil) || l == nil || l.tbl.Rows() != 40 {
		t.Fatalf("the response must be shown as a table: shown=%v level=%v", tab.respTableShown(nil), l != nil)
	}
}

func TestTableViewRowMenuIsClosableFromOutside(t *testing.T) {
	rig := tableRig(t, tableSample)
	v := &rig.tab.RespTable
	for _, col := range []int{1, -1} {
		x, y := rig.cellPoint(2, col)
		rig.press(pointer.ButtonSecondary, x, y)
		if !v.MenuOpen || v.menuHeader || v.menuRow != 2 {
			t.Fatalf("col %d: right-click on a row opens the row menu", col)
		}
		if !rig.tab.ContextMenuOpen() {
			t.Fatalf("col %d: the row menu must be visible to the app's outside-click handling", col)
		}
		rig.tab.CloseContextMenus()
		rig.frame()
		if v.MenuOpen || rig.tab.ContextMenuOpen() {
			t.Fatalf("col %d: the row menu must close", col)
		}
	}
}

func (rig *respBodyRig) dragRows(fromRow, toRow, col int) {
	x, y0 := rig.cellPoint(fromRow, col)
	_, y1 := rig.cellPoint(toRow, col)
	rig.r.Queue(pointer.Event{Kind: pointer.Press, Position: f32.Pt(float32(x), float32(y0)), Buttons: pointer.ButtonPrimary, Source: pointer.Mouse})
	rig.frame()
	rig.r.Queue(pointer.Event{Kind: pointer.Move, Position: f32.Pt(float32(x), float32(y1)), Buttons: pointer.ButtonPrimary, Source: pointer.Mouse})
	rig.frame()
	rig.r.Queue(pointer.Event{Kind: pointer.Release, Position: f32.Pt(float32(x), float32(y1)), Source: pointer.Mouse})
	rig.frame()
}

func TestTableViewDragSelectsRows(t *testing.T) {
	rig := tableRig(t, tableSample)
	v := &rig.tab.RespTable
	l := v.level()
	name := colIndex(t, l, "name")
	rig.dragRows(0, 2, name)
	if lo, hi := l.selRange(); lo != 0 || hi != 2 {
		t.Fatalf("drag selects rows 0..2, got %d..%d", lo, hi)
	}
	if got := v.copySelection(l, name); got != "alpha\nbeta\ngamma" {
		t.Errorf("column copy = %q", got)
	}
	rows := v.copySelection(l, -1)
	if !strings.HasPrefix(rows, `[{"id":1`) || !strings.HasSuffix(rows, `"tags":[]}]`) || strings.Count(rows, `"id":`) != 3 {
		t.Errorf("rows copy = %q", rows)
	}
	rig.dragRows(2, 1, name)
	if lo, hi := l.selRange(); lo != 1 || hi != 2 {
		t.Errorf("dragging upwards selects 1..2, got %d..%d", lo, hi)
	}
	x, y := rig.cellPoint(0, name)
	rig.press(pointer.ButtonPrimary, x, y)
	if lo, hi := l.selRange(); lo != 0 || hi != 0 {
		t.Errorf("a plain click collapses the selection, got %d..%d", lo, hi)
	}
	if got := v.copySelection(l, name); got != "alpha" {
		t.Errorf("single copy = %q", got)
	}
}

func TestTableViewShiftAndKeyboardSelection(t *testing.T) {
	rig := tableRig(t, tableSample)
	v := &rig.tab.RespTable
	l := v.level()
	x, y := rig.cellPoint(0, 0)
	rig.press(pointer.ButtonPrimary, x, y)
	_, y2 := rig.cellPoint(2, 0)
	rig.now += 600 * time.Millisecond
	rig.r.Queue(
		pointer.Event{Kind: pointer.Press, Position: f32.Pt(float32(x), float32(y2)), Buttons: pointer.ButtonPrimary, Modifiers: key.ModShift, Source: pointer.Mouse, Time: rig.now},
		pointer.Event{Kind: pointer.Release, Position: f32.Pt(float32(x), float32(y2)), Modifiers: key.ModShift, Source: pointer.Mouse, Time: rig.now},
	)
	rig.frame()
	rig.frame()
	if lo, hi := l.selRange(); lo != 0 || hi != 2 {
		t.Fatalf("shift+click extends to 0..2, got %d..%d", lo, hi)
	}
	rig.r.Queue(key.Event{Name: key.NameUpArrow, Modifiers: key.ModShift, State: key.Press})
	rig.frame()
	if lo, hi := l.selRange(); lo != 0 || hi != 1 {
		t.Errorf("shift+up shrinks to 0..1, got %d..%d", lo, hi)
	}
	rig.r.Queue(key.Event{Name: key.NameDownArrow, State: key.Press})
	rig.frame()
	if lo, hi := l.selRange(); lo != 2 || hi != 2 {
		t.Errorf("a plain arrow collapses onto the new row, got %d..%d", lo, hi)
	}
	rig.r.Queue(key.Event{Name: "A", Modifiers: key.ModShortcut, State: key.Press})
	rig.frame()
	if lo, hi := l.selRange(); lo != 0 || hi != 2 {
		t.Errorf("Ctrl+A selects every row, got %d..%d", lo, hi)
	}
	l.setSort(l.cols[0])
	if lo, _ := l.selRange(); lo != -1 {
		t.Error("sorting clears the selection")
	}
}

func TestTableViewMultiRowMenu(t *testing.T) {
	rig := tableRig(t, tableSample)
	v := &rig.tab.RespTable
	l := v.level()
	name := colIndex(t, l, "name")
	rig.dragRows(0, 2, name)
	x, y := rig.cellPoint(1, name)
	rig.press(pointer.ButtonSecondary, x, y)
	if lo, hi := l.selRange(); lo != 0 || hi != 2 {
		t.Fatalf("right-click inside the selection keeps it, got %d..%d", lo, hi)
	}
	labels := map[string]bool{}
	for _, it := range v.menuItems() {
		labels[it.Label] = !it.Disabled
	}
	if !labels["Copy 3 values"] || !labels["Copy 3 rows as JSON"] {
		t.Errorf("multi-row labels: %v", labels)
	}
	v.CopyRowBtn.Click()
	rig.frame()
	if v.MenuOpen {
		t.Error("copy closes the menu")
	}
	ox, oy := rig.cellPoint(0, 0)
	rig.dragRows(0, 1, 0)
	_, oy = rig.cellPoint(2, 0)
	rig.press(pointer.ButtonSecondary, ox, oy)
	if lo, hi := l.selRange(); lo != 2 || hi != 2 {
		t.Errorf("right-click outside the selection selects that row, got %d..%d", lo, hi)
	}
	if !slicesContainsLabel(v.menuItems(), "Copy value") {
		t.Error("single-row labels are back")
	}
}

func slicesContainsLabel(items []widgets.MenuItem, label string) bool {
	for _, it := range items {
		if it.Label == label {
			return true
		}
	}
	return false
}

func TestTableViewDragSelectionAutoScrolls(t *testing.T) {
	var b strings.Builder
	b.WriteString("[")
	for i := range 300 {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(`{"n":` + strconv.Itoa(i) + `}`)
	}
	b.WriteString("]")
	rig := tableRig(t, b.String())
	v := &rig.tab.RespTable
	l := v.level()
	x, y := rig.cellPoint(0, 0)
	rig.r.Queue(pointer.Event{Kind: pointer.Press, Position: f32.Pt(float32(x), float32(y)), Buttons: pointer.ButtonPrimary, Source: pointer.Mouse})
	rig.frame()
	rig.r.Queue(pointer.Event{Kind: pointer.Move, Position: f32.Pt(float32(x), float32(rig.size.Y+40)), Buttons: pointer.ButtonPrimary, Source: pointer.Mouse})
	for range 10 {
		rig.frame()
	}
	if l.scrollY <= 0 || l.selRow <= 0 || l.selAnch != 0 {
		t.Fatalf("dragging below the grid scrolls and extends: scroll=%d sel=%d anchor=%d", l.scrollY, l.selRow, l.selAnch)
	}
	before := l.scrollY
	rig.r.Queue(pointer.Event{Kind: pointer.Release, Position: f32.Pt(float32(x), float32(rig.size.Y+40)), Source: pointer.Mouse})
	rig.frame()
	rig.frame()
	if l.scrollY != before {
		t.Error("scrolling stops after release")
	}
}

func TestTableGridLinesStandOut(t *testing.T) {
	surface := widgets.KVSurface()
	dist := func(c color.NRGBA) int {
		d := func(a, b uint8) int { return max(int(a)-int(b), int(b)-int(a)) }
		return d(c.R, surface.R) + d(c.G, surface.G) + d(c.B, surface.B)
	}
	if dist(tableGridColor()) <= dist(theme.Border) {
		t.Errorf("grid lines must contrast more than the plain border: %v vs %v", tableGridColor(), theme.Border)
	}
}

func (rig *respBodyRig) blurFrame() {
	rig.ops.Reset()
	gtx := layout.Context{
		Ops:         rig.ops,
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(rig.size),
		Now:         time.Unix(1700000000, 0).Add(rig.now),
		Source:      rig.r.Source(),
	}
	gtx.Execute(key.FocusCmd{})
	rig.tab.layoutResponseBody(gtx, rig.th, rig.win, false)
	rig.r.Frame(rig.ops)
	rig.frame()
	rig.frame()
}

func TestTableViewSelectionClearsWhenFocusLeaves(t *testing.T) {
	rig := tableRig(t, tableSample)
	v := &rig.tab.RespTable
	l := v.level()
	rig.dragRows(0, 2, 0)
	if lo, hi := l.selRange(); lo != 0 || hi != 2 {
		t.Fatalf("setup: rows 0..2, got %d..%d", lo, hi)
	}
	rig.frame()
	rig.blurFrame()
	if lo, _ := l.selRange(); lo != -1 {
		t.Fatal("focus moving to another field must clear the row selection")
	}
	x, y := rig.headerPoint(1)
	rig.press(pointer.ButtonPrimary, x, y)
	if l.selColT != l.cols[1] {
		t.Fatal("setup: column selected")
	}
	rig.blurFrame()
	if l.selColT != -1 {
		t.Error("focus moving away must clear the column selection")
	}
	rig.dragRows(0, 1, 0)
	x, y = rig.cellPoint(1, 0)
	rig.press(pointer.ButtonSecondary, x, y)
	rig.blurFrame()
	if lo, _ := l.selRange(); lo != 0 {
		t.Error("an open row menu keeps the selection")
	}
}

func TestTableViewColumnSelection(t *testing.T) {
	rig := tableRig(t, tableSample)
	v := &rig.tab.RespTable
	l := v.level()
	name := colIndex(t, l, "name")
	x, y := rig.headerPoint(name)
	rig.press(pointer.ButtonPrimary, x, y)
	if l.selColT != l.cols[name] || l.selRow != -1 {
		t.Fatalf("header click selects the column: col=%d row=%d", l.selColT, l.selRow)
	}
	if got := v.copyColumn(l, l.selColT); got != "alpha\nbeta\ngamma" {
		t.Errorf("column copy = %q", got)
	}
	cx, cy := rig.cellPoint(1, 0)
	rig.now += time.Second
	rig.press(pointer.ButtonPrimary, cx, cy)
	if l.selColT != -1 || l.selRow != 1 {
		t.Errorf("a row click replaces the column selection: col=%d row=%d", l.selColT, l.selRow)
	}
	rig.now += time.Second
	rig.press(pointer.ButtonPrimary, x, y)
	l.hideCol(name)
	if l.selColT != -1 {
		t.Error("hiding the selected column clears the selection")
	}
	ix, iy := rig.headerPoint(-1)
	rig.now += time.Second
	rig.press(pointer.ButtonPrimary, ix, iy)
	if lo, hi := l.selRange(); lo != 0 || hi != 2 {
		t.Errorf("clicking the # header selects every row, got %d..%d", lo, hi)
	}
	x, y = rig.headerPoint(0)
	rig.now += time.Second
	rig.press(pointer.ButtonSecondary, x, y)
	if l.selColT != l.cols[0] || !v.menuHeader {
		t.Error("right-click on a header selects that column and opens its menu")
	}
	l.selectCol(999)
	if l.selColT != -1 {
		t.Error("selecting an unknown column selects nothing")
	}
}

func reqPaneShowsTable(rig *vstackRig) bool {
	rig.frames(2)
	return rig.tab.reqTableLive
}

func TestRequestTableDoesNotReplaceTheEditorWhileTyping(t *testing.T) {
	rig := newVStackRig()
	fixWindow(t, rig)
	rig.tab.BodyType = model.BodyRaw
	rig.tab.ReqEditor.SetText("")
	rig.tab.HeadersExpanded = false
	rig.frames(3)
	rig.tab.ReqTableBtn.Click()
	rig.frames(2)
	if !rig.tab.ReqTableEnabled || reqPaneShowsTable(rig) {
		t.Fatal("the toggle is on and an empty body stays in the editor")
	}
	rig.r.Source().Execute(key.FocusCmd{Tag: &rig.tab.ReqEditor})
	rig.frames(2)
	for _, typed := range []string{`{`, `{"a"`, `{"a":1}`, `{"a":1,"b":[1,2]}`} {
		rig.tab.ReqEditor.SetText(typed)
		if reqPaneShowsTable(rig) {
			t.Fatalf("typing %q swapped the focused editor for the table", typed)
		}
	}
	rig.r.Source().Execute(key.FocusCmd{})
	if !reqPaneShowsTable(rig) {
		t.Error("once the editor loses focus the valid body is shown as a table")
	}
	rig.r.Source().Execute(key.FocusCmd{Tag: &rig.tab.ReqEditor})
	if !reqPaneShowsTable(rig) {
		t.Error("a table that is already shown stays")
	}
	rig.tab.ReqTableBtn.Click()
	rig.frames(2)
	rig.r.Source().Execute(key.FocusCmd{Tag: &rig.tab.ReqEditor})
	rig.frames(2)
	rig.tab.ReqTableBtn.Click()
	if !reqPaneShowsTable(rig) {
		t.Error("turning the toggle on shows the table at once, even with the editor focused")
	}
}

func TestTruncatedTableReservesANoteRow(t *testing.T) {
	full := tableRig(t, tableSample)
	full.frame()
	fullH := full.tab.RespTable.gridSize.Y

	rig := tableRig(t, sparseRecords(20000, 1000))
	v := &rig.tab.RespTable
	deadline := time.Now().Add(20 * time.Second)
	for v.building {
		if time.Now().After(deadline) {
			t.Fatal("table build never finished")
		}
		time.Sleep(5 * time.Millisecond)
		rig.frame()
	}
	rig.frame()
	if l := v.level(); l == nil || !l.tbl.Truncated {
		t.Fatal("the sparse body is truncated")
	}
	if v.gridSize.Y != fullH-v.rowH {
		t.Errorf("the grid gives up one row for the note: full=%d truncated=%d row=%d", fullH, v.gridSize.Y, v.rowH)
	}
}
