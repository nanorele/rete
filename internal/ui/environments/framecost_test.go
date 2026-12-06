package environments

import (
	"fmt"
	"image"
	"testing"
	"time"

	"rete/internal/model"

	"github.com/nanorele/gio/io/input"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget/material"
)

func TestEditorFrameCostManyRows(t *testing.T) {
	vars := make([]model.EnvVar, 3000)
	for i := range vars {
		vars[i] = model.EnvVar{Key: fmt.Sprintf("key%d", i), Value: fmt.Sprintf("value-%d", i)}
	}
	ui := &EnvironmentUI{Data: &model.ParsedEnvironment{ID: "e", Name: "Big", Vars: vars}}
	ui.InitEditor()
	host := &EditorHost{Theme: material.NewTheme()}
	var r input.Router
	now := time.Unix(1700000000, 0)
	frame := func() {
		now = now.Add(16 * time.Millisecond)
		gtx := layout.Context{
			Ops:         new(op.Ops),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(900, 700)),
			Source:      r.Source(),
			Now:         now,
		}
		ui.LayoutEditor(gtx, host)
		r.Frame(gtx.Ops)
	}
	for i := 0; i < 3; i++ {
		frame()
	}
	const n = 100
	start := time.Now()
	for i := 0; i < n; i++ {
		frame()
	}
	t.Logf("env editor frame with 3000 variables: %v/frame", time.Since(start)/n)
}
