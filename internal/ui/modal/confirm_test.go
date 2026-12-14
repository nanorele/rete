package modal

import (
	"image"
	"testing"

	"github.com/nanorele/gio/font/gofont"
	"github.com/nanorele/gio/io/input"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/text"
	"github.com/nanorele/gio/widget/material"
)

func testTheme() *material.Theme {
	th := material.NewTheme()
	th.Shaper = text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection()))
	return th
}

func frame(r *input.Router, size image.Point) layout.Context {
	return layout.Context{Ops: new(op.Ops), Source: r.Source(), Constraints: layout.Exact(size)}
}

func TestConfirmWithoutInputStaysUnanswered(t *testing.T) {
	var c Confirm
	r := new(input.Router)
	if answered, _ := c.Update(frame(r, image.Pt(640, 480))); answered {
		t.Fatal("a dialog nobody touched is answered")
	}
}

func TestConfirmTakesFocusOnceAndDrawsItsPanel(t *testing.T) {
	c := Confirm{Open: true, Title: "Delete request?", Detail: "It cannot be undone.", OKLabel: "Delete"}
	th := testTheme()
	r := new(input.Router)
	focused := 0
	for i := 0; i < 3; i++ {
		gtx := frame(r, image.Pt(640, 480))
		c.Layout(gtx, th, func(layout.Context) { focused++ })
		r.Frame(gtx.Ops)
	}
	if focused != 1 {
		t.Fatalf("focus was taken %d times, want once", focused)
	}
}

func TestCloseConfirmWithoutInputStaysUndecided(t *testing.T) {
	var c CloseConfirm
	r := new(input.Router)
	if got := c.Update(frame(r, image.Pt(640, 480))); got != CloseUndecided {
		t.Fatalf("choice = %v without any input", got)
	}
}
