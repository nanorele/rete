//go:build !linux || nox11

package explorer

import (
	"image"

	"rete/internal/browser/embed"

	"github.com/nanorele/gio/layout"
)

type nestedState struct{}

func (s *Section) layoutNested(layout.Context, *embed.View, image.Point) bool { return false }

func drawnView(*embed.View) bool { return false }
