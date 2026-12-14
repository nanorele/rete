package sidebar

import (
	"image"
	"testing"
)

func TestRowHeightStableWhenRenameStarts(t *testing.T) {
	rig := newSideRig(t, image.Pt(260, 800))
	*rig.host.EnvsExpanded = true
	*rig.host.ScriptsExpanded = true
	root := rig.addCollection("Col")
	fld := rig.addFolder(root, "Folder")
	req := rig.addRequest(root, "request", "GET")
	scr := rig.addScript("s1", "One")
	env := rig.addEnv("e1", "Dev")
	rig.frames(3)

	fldH, reqH := fld.RowHeightPx, req.RowHeightPx
	scrH, envH := *rig.host.ScriptRowH, *rig.host.EnvRowH

	req.MenuOpen = true
	rig.frame()
	rig.click(&req.EditBtn)
	rig.frames(3)
	if !req.IsRenaming {
		t.Fatal("setup: request rename did not start")
	}
	if got := req.RowHeightPx; got != reqH {
		t.Errorf("request row height %d -> %d when rename starts", reqH, got)
	}

	fld.MenuOpen = true
	rig.frame()
	rig.click(&fld.EditBtn)
	rig.frames(3)
	if !fld.IsRenaming {
		t.Fatal("setup: folder rename did not start")
	}
	if got := fld.RowHeightPx; got != fldH {
		t.Errorf("folder row height %d -> %d when rename starts", fldH, got)
	}

	scr.startRename()
	rig.frames(3)
	if got := *rig.host.ScriptRowH; got != scrH {
		t.Errorf("script row height %d -> %d when rename starts", scrH, got)
	}

	env.IsRenaming = true
	env.InlineNameEd.SingleLine = true
	env.InlineNameEd.Submit = true
	env.InlineNameEd.SetText(env.Data.Name)
	rig.frames(3)
	if got := *rig.host.EnvRowH; got != envH {
		t.Errorf("environment row height %d -> %d when rename starts", envH, got)
	}
}
