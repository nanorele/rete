package jsontable

import (
	"bytes"
	"cmp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

type Shape uint8

const (
	ShapeScalar Shape = iota
	ShapeRecords
	ShapeValues
	ShapeMatrix
	ShapeObjectMap
	ShapeKeyValue
)

func (s Shape) String() string {
	switch s {
	case ShapeRecords:
		return "records"
	case ShapeValues:
		return "values"
	case ShapeMatrix:
		return "matrix"
	case ShapeObjectMap:
		return "object map"
	case ShapeKeyValue:
		return "key/value"
	}
	return "scalar"
}

const (
	FlattenDepth = 4
	MaxColumns   = 1024
	MaxCells     = 8 << 20
	ValueColumn  = "(value)"
)

type Column struct {
	Name   string
	Path   []string
	Count  int
	Filled int
	kinds  uint16
}

func (c Column) Numeric() bool {
	return c.kinds != 0 && c.kinds&^(1<<Number|1<<Null) == 0 && c.kinds&(1<<Number) != 0
}

func (c Column) Has(k Kind) bool { return c.kinds&(1<<k) != 0 }

type Table struct {
	Src        []byte
	Shape      Shape
	Columns    []Column
	Documents  int
	Truncated  bool
	SourceRows int

	cells     []Cell
	rowLabels []string
	rowCells  []Cell
	rows      int
}

func (t *Table) Rows() int { return t.rows }

func (t *Table) ColumnsByFrequency() []int {
	order := make([]int, len(t.Columns))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int {
		if c := cmp.Compare(t.Columns[b].Filled, t.Columns[a].Filled); c != 0 {
			return c
		}
		return cmp.Compare(t.Columns[b].Count, t.Columns[a].Count)
	})
	return order
}

func (t *Table) Filled(c Cell) bool {
	switch c.Kind {
	case Missing, Null:
		return false
	case Object, Array:
		return c.N > 0
	case String:
		raw := t.Raw(c)
		return len(raw) > 2 && len(bytes.TrimSpace(raw[1:len(raw)-1])) > 0
	}
	return true
}

func (t *Table) Cell(row, col int) Cell {
	if row < 0 || row >= t.rows || col < 0 || col >= len(t.Columns) {
		return Cell{}
	}
	return t.cells[row*len(t.Columns)+col]
}

func (t *Table) RowLabel(row int) string {
	if row < 0 || row >= t.rows {
		return ""
	}
	if t.rowLabels != nil {
		return t.rowLabels[row]
	}
	return strconv.Itoa(row)
}

func (t *Table) Keyed() bool { return t.rowLabels != nil }

func (t *Table) RowCell(row int) Cell {
	if row < 0 || row >= len(t.rowCells) {
		return Cell{}
	}
	return t.rowCells[row]
}

func (t *Table) Raw(c Cell) []byte {
	if c.Kind == Missing || int(c.End) > len(t.Src) || c.Start > c.End {
		return nil
	}
	return t.Src[c.Start:c.End]
}

func (t *Table) CopyText(c Cell) string {
	switch c.Kind {
	case Missing:
		return ""
	case String:
		return Unquote(t.Raw(c))
	}
	return string(t.Raw(c))
}

func Summary(c Cell) string {
	switch c.Kind {
	case Object:
		switch c.N {
		case 0:
			return "{}"
		case 1:
			return "{ 1 key }"
		}
		return "{ " + strconv.Itoa(int(c.N)) + " keys }"
	case Array:
		switch c.N {
		case 0:
			return "[]"
		case 1:
			return "[ 1 item ]"
		}
		return "[ " + strconv.Itoa(int(c.N)) + " items ]"
	}
	return ""
}

func (t *Table) Display(c Cell, maxRunes int) (string, bool) {
	if maxRunes <= 0 {
		maxRunes = 1
	}
	switch c.Kind {
	case Missing:
		return "", false
	case Object, Array:
		return Summary(c), false
	case String:
		return displayString(t.Raw(c), maxRunes)
	}
	return capRunes(string(t.Raw(c)), maxRunes)
}

func capRunes(s string, n int) (string, bool) {
	if len(s) <= n {
		return s, false
	}
	i, count := 0, 0
	for i < len(s) && count < n {
		_, sz := utf8.DecodeRuneInString(s[i:])
		i += sz
		count++
	}
	if i >= len(s) {
		return s, false
	}
	return s[:i], true
}

func displayString(raw []byte, maxRunes int) (string, bool) {
	if len(raw) >= 2 {
		raw = raw[1 : len(raw)-1]
	}
	var b strings.Builder
	b.Grow(min(len(raw), maxRunes*2))
	count := 0
	for i := 0; i < len(raw); {
		if count >= maxRunes {
			return b.String(), true
		}
		c := raw[i]
		if c == '\\' && i+1 < len(raw) {
			switch raw[i+1] {
			case 'n', 'r':
				b.WriteString("↵")
				i += 2
			case 't':
				b.WriteByte(' ')
				i += 2
			case 'u':
				if i+6 > len(raw) {
					b.Write(raw[i:])
					i = len(raw)
					continue
				}
				r := hexRune(raw[i+2 : i+6])
				i += 6
				if r >= 0xd800 && r < 0xdc00 && i+6 <= len(raw) && raw[i] == '\\' && raw[i+1] == 'u' {
					if lo := hexRune(raw[i+2 : i+6]); lo >= 0xdc00 && lo < 0xe000 {
						r = 0x10000 + (r-0xd800)<<10 + (lo - 0xdc00)
						i += 6
					}
				}
				if r < 0x20 || r >= 0xd800 && r < 0xe000 {
					r = utf8.RuneError
				}
				b.WriteRune(r)
			case 'b', 'f':
				i += 2
				continue
			default:
				b.WriteByte(raw[i+1])
				i += 2
			}
			count++
			continue
		}
		r, sz := utf8.DecodeRune(raw[i:])
		b.WriteRune(r)
		i += sz
		count++
	}
	return b.String(), false
}

type builder struct {
	t       *Table
	src     []byte
	colIdx  map[string]int
	entries []entry
	keys    map[string]string
	full    bool
}

type entry struct {
	row  int32
	col  int32
	cell Cell
}

func (b *builder) key(raw []byte) string {
	if k, ok := b.keys[string(raw)]; ok {
		return k
	}
	k := Unquote(raw)
	if len(b.keys) < 1<<16 {
		b.keys[string(raw)] = k
	}
	return k
}

func (b *builder) column(path []string) int {
	id := strings.Join(path, "\x00")
	if i, ok := b.colIdx[id]; ok {
		return i
	}
	if len(b.t.Columns) >= MaxColumns {
		b.t.Truncated = true
		return -1
	}
	i := len(b.t.Columns)
	b.colIdx[id] = i
	b.t.Columns = append(b.t.Columns, Column{Name: strings.Join(path, "."), Path: slices.Clone(path)})
	return i
}

func (b *builder) put(row, col int, c Cell) {
	if col < 0 {
		return
	}
	if len(b.entries) >= MaxCells {
		b.full = true
		b.t.Truncated = true
		return
	}
	b.entries = append(b.entries, entry{row: int32(row), col: int32(col), cell: c})
	b.t.Columns[col].kinds |= 1 << c.Kind
}

func (b *builder) flatten(row int, obj Cell, prefix []string, depth int) error {
	return eachMember(b.src, obj, func(ks, ke int, v Cell) error {
		path := append(prefix[:len(prefix):len(prefix)], b.key(b.src[ks:ke]))
		if v.Kind == Object && v.N > 0 && depth < FlattenDepth {
			return b.flatten(row, v, path, depth+1)
		}
		b.put(row, b.column(path), v)
		return nil
	})
}

func (b *builder) finish() {
	t := b.t
	t.SourceRows = t.rows
	cols := len(t.Columns)
	if cols == 0 || t.rows == 0 {
		return
	}
	if t.rows*cols > MaxCells {
		t.rows = max(MaxCells/cols, 1)
		t.rowCells = t.rowCells[:t.rows]
		if t.rowLabels != nil {
			t.rowLabels = t.rowLabels[:t.rows]
		}
		t.Truncated = true
	}
	t.cells = make([]Cell, t.rows*cols)
	for _, e := range b.entries {
		if int(e.row) < t.rows {
			i := int(e.row)*cols + int(e.col)
			old := t.cells[i]
			if old.Kind == Missing && e.cell.Kind != Missing {
				t.Columns[e.col].Count++
			}
			if t.Filled(old) {
				t.Columns[e.col].Filled--
			}
			if t.Filled(e.cell) {
				t.Columns[e.col].Filled++
			}
			t.cells[i] = e.cell
		}
	}
	b.entries = nil
}

func Build(src []byte) (*Table, error) {
	docs, err := roots(src)
	if err != nil {
		return nil, err
	}
	if len(docs) > 1 {
		t, err := buildElements(src, docs)
		if t != nil {
			t.Documents = len(docs)
		}
		return t, err
	}
	return BuildCell(src, docs[0])
}

func BuildCell(src []byte, root Cell) (*Table, error) {
	switch root.Kind {
	case Array:
		var elems []Cell
		if err := eachElement(src, root, func(c Cell) error {
			elems = append(elems, c)
			return nil
		}); err != nil {
			return nil, err
		}
		return buildElements(src, elems)
	case Object:
		return buildObject(src, root)
	}
	b := newBuilder(src)
	b.t.Shape = ShapeScalar
	b.t.rows = 1
	b.t.rowLabels = []string{"$"}
	b.t.rowCells = []Cell{root}
	b.put(0, b.column([]string{"value"}), root)
	b.finish()
	return b.t, nil
}

func newBuilder(src []byte) *builder {
	return &builder{t: &Table{Src: src}, src: src, colIdx: map[string]int{}, keys: map[string]string{}}
}

func buildElements(src []byte, elems []Cell) (*Table, error) {
	b := newBuilder(src)
	t := b.t
	t.rows = len(elems)
	t.rowCells = elems
	objects, arrays, scalars := 0, 0, 0
	for _, e := range elems {
		switch e.Kind {
		case Object:
			objects++
		case Array:
			arrays++
		default:
			scalars++
		}
	}
	switch {
	case len(elems) == 0:
		t.Shape = ShapeRecords
	case arrays == len(elems):
		t.Shape = ShapeMatrix
		for row, e := range elems {
			col := 0
			if err := eachElement(src, e, func(c Cell) error {
				if col < MaxColumns {
					for len(t.Columns) <= col {
						b.column([]string{strconv.Itoa(len(t.Columns))})
					}
					b.put(row, col, c)
				} else {
					t.Truncated = true
				}
				col++
				return nil
			}); err != nil {
				return nil, err
			}
			if b.full {
				t.rows = row + 1
				break
			}
		}
	case scalars == len(elems):
		t.Shape = ShapeValues
		col := b.column([]string{"value"})
		for row, e := range elems {
			b.put(row, col, e)
		}
	default:
		t.Shape = ShapeRecords
		valueCol := -1
		for row, e := range elems {
			if e.Kind == Object && e.N > 0 {
				if err := b.flatten(row, e, nil, 1); err != nil {
					return nil, err
				}
			} else {
				if valueCol < 0 {
					valueCol = b.column([]string{ValueColumn})
				}
				b.put(row, valueCol, e)
			}
			if b.full {
				t.rows = row + 1
				break
			}
		}
	}
	b.finish()
	return t, nil
}

type member struct {
	key  string
	cell Cell
}

func buildObject(src []byte, root Cell) (*Table, error) {
	b := newBuilder(src)
	t := b.t
	var members []member
	allObjects := root.N >= 2
	if err := eachMember(src, root, func(ks, ke int, v Cell) error {
		members = append(members, member{key: b.key(src[ks:ke]), cell: v})
		if v.Kind != Object || v.N == 0 {
			allObjects = false
		}
		return nil
	}); err != nil {
		return nil, err
	}
	if allObjects {
		t.Shape = ShapeObjectMap
		t.rows = len(members)
		t.rowLabels = make([]string, len(members))
		t.rowCells = make([]Cell, len(members))
		for row, m := range members {
			t.rowLabels[row] = m.key
			t.rowCells[row] = m.cell
			if err := b.flatten(row, m.cell, nil, 1); err != nil {
				return nil, err
			}
			if b.full {
				t.rows = row + 1
				break
			}
		}
		b.finish()
		return t, nil
	}
	t.Shape = ShapeKeyValue
	col := b.column([]string{"value"})
	var walk func(prefix string, ms []member, depth int) error
	walk = func(prefix string, ms []member, depth int) error {
		for _, m := range ms {
			label := m.key
			if prefix != "" {
				label = prefix + "." + m.key
			}
			if m.cell.Kind == Object && m.cell.N > 0 && depth < FlattenDepth {
				var sub []member
				if err := eachMember(src, m.cell, func(ks, ke int, v Cell) error {
					sub = append(sub, member{key: b.key(src[ks:ke]), cell: v})
					return nil
				}); err != nil {
					return err
				}
				if err := walk(label, sub, depth+1); err != nil {
					return err
				}
				continue
			}
			if b.full {
				return nil
			}
			row := t.rows
			t.rows++
			t.rowLabels = append(t.rowLabels, label)
			t.rowCells = append(t.rowCells, m.cell)
			b.put(row, col, m.cell)
		}
		return nil
	}
	if err := walk("", members, 1); err != nil {
		return nil, err
	}
	if t.rowLabels == nil {
		t.rowLabels = []string{}
	}
	b.finish()
	return t, nil
}

type sortKey struct {
	rank int
	num  float64
	str  string
}

func (t *Table) sortKey(c Cell) sortKey {
	switch c.Kind {
	case Number:
		f, err := strconv.ParseFloat(string(t.Raw(c)), 64)
		if err != nil {
			return sortKey{rank: 1, str: string(t.Raw(c))}
		}
		return sortKey{rank: 0, num: f}
	case String:
		return sortKey{rank: 1, str: strings.ToLower(Unquote(t.Raw(c)))}
	case Bool:
		return sortKey{rank: 2, str: string(t.Raw(c))}
	case Object, Array:
		return sortKey{rank: 3, num: float64(c.N)}
	case Template:
		return sortKey{rank: 4, str: string(t.Raw(c))}
	case Null:
		return sortKey{rank: 5}
	}
	return sortKey{rank: 6}
}

func compareKeys(a, b sortKey) int {
	if a.rank != b.rank {
		return cmp.Compare(a.rank, b.rank)
	}
	if a.rank == 0 || a.rank == 3 {
		return cmp.Compare(a.num, b.num)
	}
	return strings.Compare(a.str, b.str)
}

func (t *Table) Order(col int, desc bool) []int {
	order := make([]int, t.rows)
	for i := range order {
		order[i] = i
	}
	keys := make([]sortKey, t.rows)
	for i := range keys {
		switch {
		case col >= 0:
			keys[i] = t.sortKey(t.Cell(i, col))
		case t.rowLabels != nil:
			keys[i] = sortKey{rank: 1, str: strings.ToLower(t.rowLabels[i])}
		default:
			keys[i] = sortKey{num: float64(i)}
		}
	}
	slices.SortStableFunc(order, func(a, b int) int {
		ka, kb := keys[a], keys[b]
		missA, missB := ka.rank == 6, kb.rank == 6
		if missA || missB {
			return cmp.Compare(boolInt(missA), boolInt(missB))
		}
		c := compareKeys(ka, kb)
		if desc {
			return -c
		}
		return c
	})
	return order
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (t *Table) RowMatches(row int, query string) bool {
	if query == "" {
		return true
	}
	q := strings.ToLower(query)
	if strings.Contains(strings.ToLower(t.RowLabel(row)), q) {
		return true
	}
	for col := range t.Columns {
		c := t.Cell(row, col)
		if c.Kind == Missing {
			continue
		}
		if strings.Contains(strings.ToLower(t.CopyText(c)), q) {
			return true
		}
	}
	return false
}
