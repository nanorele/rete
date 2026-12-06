package widgets

import (
	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/widget"
)

func HandleEditorTab(gtx layout.Context, ed *widget.Editor) bool {
	if ed == nil || ed.SingleLine {
		return false
	}
	changed := false
	for {
		ev, ok := gtx.Event(key.Filter{Focus: ed, Name: key.NameTab})
		if !ok {
			break
		}
		e, ok := ev.(key.Event)
		if !ok || e.State != key.Press || ed.ReadOnly {
			continue
		}
		ed.Insert("\t")
		changed = true
	}
	return changed
}
