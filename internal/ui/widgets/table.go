package widgets

import (
	"rete/internal/ui/theme"

	"github.com/nanorele/gio-x/component"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget/material"
)

const TableHInset = component.TableHInset

type TableColumn = component.TableColumn

type Table struct {
	*component.ColumnTable
	base  []unit.Dp
	scale float32
}

func NewTable(cols []TableColumn) *Table {
	own := append([]TableColumn(nil), cols...)
	base := make([]unit.Dp, len(own))
	for i, c := range own {
		base[i] = c.Width
	}
	return &Table{ColumnTable: component.NewColumnTable(own), base: base, scale: 1}
}

func tableTextScale(m unit.Metric) float32 {
	if m.PxPerDp > 0 && m.PxPerSp > m.PxPerDp {
		return m.PxPerSp / m.PxPerDp
	}
	return 1
}

func TableColPx(gtx layout.Context, w unit.Dp) int {
	return gtx.Dp(unit.Dp(float32(w) * tableTextScale(gtx.Metric)))
}

func (t *Table) fit(gtx layout.Context) {
	s := tableTextScale(gtx.Metric)
	if s == t.scale || len(t.base) == 0 {
		return
	}
	t.scale = s
	cols := t.ColumnTable.Columns()
	for i := range cols {
		if i < len(t.base) {
			cols[i].Width = unit.Dp(float32(t.base[i]) * s)
		}
	}
}

func (t *Table) Header(gtx layout.Context, th *material.Theme) layout.Dimensions {
	t.fit(gtx)
	return t.ColumnTable.Header(gtx, th, tableColors())
}

func (t *Table) HeaderCells(gtx layout.Context, colors component.TableColors, cell func(i int) layout.Widget) layout.Dimensions {
	t.fit(gtx)
	return t.ColumnTable.HeaderCells(gtx, colors, cell)
}

func (t *Table) Row(gtx layout.Context, cell func(i int) layout.Widget) layout.Dimensions {
	t.fit(gtx)
	return t.ColumnTable.Row(gtx, cell)
}

func (t *Table) Cell(gtx layout.Context, i int, w layout.Widget) layout.FlexChild {
	t.fit(gtx)
	return t.ColumnTable.Cell(gtx, i, w)
}

func tableColors() component.TableColors {
	return component.TableColors{
		HeaderBg:     theme.BgDark,
		HeaderFg:     theme.FgMuted,
		Separator:    theme.BorderLight,
		ResizeHandle: theme.AccentMark,
	}
}
