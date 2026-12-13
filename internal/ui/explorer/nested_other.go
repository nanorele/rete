//go:build !linux || nox11

package explorer

import (
	"image"

	"rete/internal/browser"

	"github.com/nanorele/gio/layout"
)

type nestedState struct{}

func (s *Section) layoutNested(layout.Context, *browser.View, image.Point) bool { return false }

func drawnView(*browser.View) bool { return false }
