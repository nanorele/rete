package workspace

import (
	"testing"
)

func TestLayoutPrefsCarryCollapseState(t *testing.T) {
	src := NewRequestTab("src")
	src.Method = MethodWS
	src.ReqBodyCollapsed = true
	src.RespBodyCollapsed = true
	ws := src.EnsureWS()
	ws.HeadersCollapsed = true
	ws.ComposeCollapsed = true
	ws.MessagesCollapsed = true

	var p LayoutPrefs
	src.MergeLayoutPrefs(&p)

	dst := NewRequestTab("dst")
	dst.Method = MethodWS
	dst.EnsureWS()
	dst.ApplyLayoutPrefs(p)

	if !dst.ReqBodyCollapsed || !dst.RespBodyCollapsed {
		t.Errorf("http collapse state not shared: req=%v resp=%v", dst.ReqBodyCollapsed, dst.RespBodyCollapsed)
	}
	if !dst.WS.HeadersCollapsed || !dst.WS.ComposeCollapsed || !dst.WS.MessagesCollapsed {
		t.Errorf("ws collapse state not shared: %+v", dst.WS)
	}
}
