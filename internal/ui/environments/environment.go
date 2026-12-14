package environments

import (
	"image"
	"image/color"
	"io"
	"time"

	"rete/internal/model"
	"rete/internal/ui/theme"
	"rete/internal/ui/widgets"

	"github.com/nanorele/gio/gesture"
	"github.com/nanorele/gio/widget"
	"github.com/uorg-saver/easyjson"
)

type EnvVarRow struct {
	KeyEditor widget.Editor
	ValEditor widget.Editor
	DelBtn    widget.Clickable
	SplitDrag gesture.Drag
	splitLX   float32
	Disabled  bool
	Type      string
}

type CtxMenuState struct {
	AtPointer bool
	Pos       image.Point
}

type EnvironmentUI struct {
	Data            *model.ParsedEnvironment
	SelectBtn       widget.Clickable
	EditBtn         widget.Clickable
	QuickEditBtn    widget.Clickable
	RenameBtn       widget.Clickable
	DupBtn          widget.Clickable
	DelBtn          widget.Clickable
	SepBtn          widget.Clickable
	ExportBtn       widget.Clickable
	IsSeparator     bool
	MenuBtn         widget.Clickable
	MenuOpen        bool
	MenuClickY      float32
	CtxMenu         CtxMenuState
	ContentHeightPx int

	List           widget.List
	Rows           []*EnvVarRow
	KeyColW        float32
	KeyColBelowMin bool
	rowW           int
	AddBtn         widget.Clickable
	SaveBtn        widget.Clickable
	BackBtn        widget.Clickable
	NameEditor     widget.Editor
	ColorEditor    widget.Editor
	ColorReset     widget.Clickable
	ColorSwatchBtn widget.Clickable

	dirtyRevs   []uint64
	dirtyCached bool
	dirtyValid  bool
	saveErr     error
	keyWidths   widgets.KeyWidthCache

	IsRenaming      bool
	RenamingFocused bool
	InlineNameEd    widget.Editor
	LastClickAt     time.Time
	ActiveBeforeTap string
	NameScroll      widgets.ScrollLabel
	Drag            gesture.Drag
	DragOriginY     float32

	RowHovered  bool
	MenuHovered bool
}

func (ui *EnvironmentUI) InitEditor() {
	if ui.NameEditor.Text() != ui.Data.Name {
		ui.NameEditor.SetText(ui.Data.Name)
	}
	ui.ColorEditor.SingleLine = true
	ui.ColorEditor.Submit = true
	if ui.ColorEditor.Text() != ui.Data.HighlightColor {
		ui.ColorEditor.SetText(ui.Data.HighlightColor)
	}
	for i, v := range ui.Data.Vars {
		var r *EnvVarRow
		if i < len(ui.Rows) {
			r = ui.Rows[i]
		} else {
			r = &EnvVarRow{}
			ui.Rows = append(ui.Rows, r)
		}
		if r.KeyEditor.Text() != v.Key {
			r.KeyEditor.SetText(v.Key)
		}
		if r.ValEditor.Text() != v.Value {
			r.ValEditor.SetText(v.Value)
		}
		r.Disabled = v.Disabled
		r.Type = v.Type
	}
	if len(ui.Rows) > len(ui.Data.Vars) {
		ui.Rows = ui.Rows[:len(ui.Data.Vars)]
	}
	ui.dirtyValid = false
	ui.List.Axis = 1
}

func HighlightColor(env *model.ParsedEnvironment) color.NRGBA {
	if env != nil && env.HighlightColor != "" {
		if c, ok := theme.ParseHex(env.HighlightColor); ok {
			return c
		}
	}
	return theme.Accent
}

func ParseEnvironment(r io.Reader, id string) (*model.ParsedEnvironment, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}

	var ext model.ExtEnvironment
	if err := easyjson.Unmarshal(data, &ext); err != nil {
		return nil, err
	}

	if ext.Name == "" && len(ext.Values) == 0 {
		return nil, io.ErrUnexpectedEOF
	}

	envName := ext.Name
	if envName == "" {
		envName = "Imported Environment"
	}

	var vars []model.EnvVar
	for _, v := range ext.Values {
		vars = append(vars, v.EnvVar())
	}

	return &model.ParsedEnvironment{
		ID:             id,
		Name:           envName,
		Vars:           vars,
		HighlightColor: ext.HighlightColor,
	}, nil
}
