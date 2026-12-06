package widgets

import (
	"image"
	"image/color"

	"rete/internal/ui/theme"

	"github.com/nanorele/gio-x/component"

	"github.com/nanorele/gio/io/event"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/widget/material"
)

const (
	MenuRadiusDp    = component.MenuRadiusDp
	MenuRowRadiusDp = component.MenuRowRadiusDp
	MenuBorderDp    = component.MenuBorderDp
	MenuListPadDp   = component.MenuListPadDp
	MenuRowPadVDp   = component.MenuRowPadVDp
	MenuRowPadHDp   = component.MenuRowPadHDp
	MenuGutterDp    = component.MenuGutterDp
	MenuMinWidthDp  = component.MenuMinWidthDp
)

type MenuItem = component.MenuEntry

type MenuAnchor = component.MenuAnchor

// menuColors are the colours of a popup menu. A menu has a fill of its own
// and a second one under the pointer; whatever the theme, or the caller,
// gives as text colours is made readable on both, so no menu ever shows dark
// text on a dark surface or light on light.
func menuColors(th *material.Theme) component.MenuColors {
	fg := theme.FgMuted
	if th != nil {
		fg = th.Fg
	}
	surface, hover := theme.BgMenu, theme.BgHover
	onMenu := func(c color.NRGBA, ratio float32) color.NRGBA { return theme.Legible(c, ratio, surface, hover) }
	return component.MenuColors{
		Surface:  surface,
		Border:   MenuBorderColor(),
		Hover:    hover,
		Divider:  theme.DividerLight,
		Fg:       onMenu(fg, menuTextContrast),
		Muted:    onMenu(theme.FgMuted, menuTextContrast),
		Disabled: onMenu(theme.FgDisabled, menuDisabledContrast),
		Danger:   onMenu(theme.Danger, menuTextContrast),
	}
}

// The contrast menu text keeps against the menu: the level for body text,
// and the lower one for entries that cannot be chosen.
const (
	menuTextContrast     = 4.5
	menuDisabledContrast = 3
)

func menuStyle(th *material.Theme, minWidthDp int) menuStyler {
	return menuStyler{component.AnchoredMenu{
		Theme:      th,
		MinWidthDp: minWidthDp,
		MonoFace:   MonoTypeface,
		CheckIcon:  IconCheck,
		Colors:     menuColors(th),
	}}
}

func MenuShadow(gtx layout.Context, sz image.Point) {
	component.MenuShadow(gtx, sz)
}

func MenuSurface(gtx layout.Context, tag event.Tag, minWidthDp int, content layout.Widget) layout.Dimensions {
	return menuStyle(nil, minWidthDp).surface(gtx, tag, content)
}

func MenuList(gtx layout.Context, th *material.Theme, tag event.Tag, minWidthDp int, items []MenuItem) layout.Dimensions {
	return menuStyle(th, minWidthDp).list(gtx, tag, items)
}

func DeferMenuSurfaceAt(gtx layout.Context, tag event.Tag, anchor MenuAnchor, minWidthDp int, content layout.Widget) layout.Dimensions {
	return menuStyle(nil, minWidthDp).deferSurfaceAt(gtx, tag, anchor, content)
}

func DeferMenuAt(gtx layout.Context, th *material.Theme, tag event.Tag, anchor MenuAnchor, minWidthDp int, items []MenuItem) layout.Dimensions {
	return menuStyle(th, minWidthDp).deferAt(gtx, tag, anchor, items)
}

func DeferMenuFlipAt(gtx layout.Context, th *material.Theme, tag event.Tag, anchor, flipped MenuAnchor, limitY int, minWidthDp int, items []MenuItem) layout.Dimensions {
	return DeferMenuFlipBetween(gtx, th, tag, anchor, flipped, -1<<30, limitY, minWidthDp, items)
}

func DeferMenuFlipBetween(gtx layout.Context, th *material.Theme, tag event.Tag, anchor, flipped MenuAnchor, topY, limitY int, minWidthDp int, items []MenuItem) layout.Dimensions {
	m := menuStyle(th, minWidthDp)
	return m.deferFlipAt(gtx, tag, anchor, flipped, topY, limitY, m.itemsContent(items))
}

func DeferMenu(gtx layout.Context, th *material.Theme, tag event.Tag, anchor image.Point, minWidthDp int, items []MenuItem) layout.Dimensions {
	return DeferMenuAt(gtx, th, tag, MenuAnchor{Pt: anchor, Clamp: gtx.Constraints.Max}, minWidthDp, items)
}

func DeferMenuSurface(gtx layout.Context, tag event.Tag, anchor image.Point, minWidthDp int, content layout.Widget) layout.Dimensions {
	return DeferMenuSurfaceAt(gtx, tag, MenuAnchor{Pt: anchor, Clamp: gtx.Constraints.Max}, minWidthDp, content)
}

func MenuRow(gtx layout.Context, th *material.Theme, it MenuItem) layout.Dimensions {
	return menuStyle(th, MenuMinWidthDp).Row(gtx, it)
}
