package mitm

import (
	"image"
	"runtime"
	"testing"

	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op/clip"
)

func (rig *uiRig) hostedSidebarFrame() { rig.hostedSidebarFrameW(p4SidebarW) }

func (rig *uiRig) hostedSidebarFrameW(w int) {
	gtx := rig.gtx()
	gtx.Constraints = layout.Exact(image.Pt(w, rig.sz.Y))
	host := clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops)
	pointer.CursorDefault.Add(gtx.Ops)
	rig.s.LayoutSidebar(gtx, rig.host)
	host.Pop()
	rig.r.Frame(gtx.Ops)
}

func (rig *uiRig) hostedFrame() {
	gtx := rig.gtx()
	host := clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops)
	pointer.CursorDefault.Add(gtx.Ops)
	rig.s.Layout(gtx, rig.host)
	host.Pop()
	rig.r.Frame(gtx.Ops)
}

func (rig *uiRig) cursorAt(frame func(), x, y int) pointer.Cursor {
	rig.r.Queue(pointer.Event{Kind: pointer.Move, Position: f32.Pt(float32(x), float32(y)), Source: pointer.Mouse})
	frame()
	frame()
	return rig.r.Cursor()
}

func TestP5M1_SidebarFieldsShowTheTextCursorInsideTheAppSidebar(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 1700))
	rig.pinFont()
	s := rig.s
	s.SecTargetsOpen, s.SecTLSOpen, s.SecIRulesOpen, s.SecMROpen, s.SecScopeOpen = true, true, true, true, true
	s.Proxy.Targets.Add(&Target{Domain: "shop.example.com", Upstream: UpstreamManual, TLS: TLSDecrypt})
	for i := 0; i < 3; i++ {
		rig.hostedSidebarFrame()
	}
	s.TargetRows["shop.example.com"].Expanded = true
	for i := 0; i < 3; i++ {
		rig.hostedSidebarFrame()
	}

	fields := []string{
		"example.com  or  *.example.com",
		"real ip:port",
		"0",
		"example.com",
		"Header-Name",
		"new value  (empty = delete)",
		"optional comment",
		"substring or regex",
	}
	for _, hint := range fields {
		l := mustLabel(t, rig.labels(), hint)
		if got := rig.cursorAt(rig.hostedSidebarFrame, l.bounds.Min.X+8, l.bounds.Min.Y+6); got != pointer.CursorText {
			t.Errorf("field %q: cursor is %v over the text field, want the text I-beam", hint, got)
		}
	}
	for _, name := range []string{"Add domain", "Add condition", "Add rule", "Add scope rule", "Targets · reverse proxy", "Generate CA", "request", "include"} {
		l := mustLabel(t, rig.labels(), name)
		if got := rig.cursorAt(rig.hostedSidebarFrame, l.bounds.Min.X+3, l.bounds.Min.Y+5); got != pointer.CursorPointer {
			t.Errorf("button %q: cursor is %v, want the hand", name, got)
		}
	}
	l := mustLabel(t, rig.labels(), "ADD REVERSE-PROXY DOMAIN")
	if got := rig.cursorAt(rig.hostedSidebarFrame, l.bounds.Min.X+3, l.bounds.Min.Y+4); got != pointer.CursorDefault {
		t.Errorf("caption: cursor is %v over plain text, want the default arrow", got)
	}
}

func TestP5M1_MainZoneFieldsShowTheTextCursor(t *testing.T) {
	for _, hosted := range []bool{false, true} {
		rig := newUIRig(t, image.Pt(1400, 800))
		rig.pinFont()
		seedFlows(rig.s)
		rig.s.Selected = rig.s.Store.Snapshot()[0].ID
		frame := func() { rig.frame() }
		if hosted {
			frame = rig.hostedFrame
		}
		for i := 0; i < 3; i++ {
			frame()
		}
		ls := rig.labels()
		bind := mustLabel(t, ls, "Bind:")
		if got := rig.cursorAt(frame, bind.bounds.Min.X+90, bind.bounds.Min.Y+5); got != pointer.CursorText {
			t.Errorf("hosted=%v: cursor is %v over the bind address field, want the text I-beam", hosted, got)
		}
		hint := mustLabel(t, ls, "filter flows…")
		for _, dx := range []int{-12, 8, 120} {
			if got := rig.cursorAt(frame, hint.bounds.Min.X+dx, hint.bounds.Min.Y+5); got != pointer.CursorText {
				t.Errorf("hosted=%v: cursor is %v over the flow filter (dx=%d), want the text I-beam", hosted, got, dx)
			}
		}
		for _, name := range []string{"Start", "Clear", "History", "Hide static", "Request", "Copy"} {
			l := mustLabel(t, ls, name)
			if got := rig.cursorAt(frame, l.bounds.Min.X+3, l.bounds.Min.Y+5); got != pointer.CursorPointer {
				t.Errorf("hosted=%v: cursor is %v over %q, want the hand", hosted, got, name)
			}
		}

		rig.s.CtxFlowID = rig.s.Selected
		rig.s.AnnotateFlowID = rig.s.Selected
		rig.s.AnnotateOpen = true
		for i := 0; i < 3; i++ {
			frame()
		}
		c := mustLabel(t, rig.labels(), "comment…")
		if got := rig.cursorAt(frame, c.bounds.Min.X+8, c.bounds.Min.Y+5); got != pointer.CursorText {
			t.Errorf("hosted=%v: cursor is %v over the annotate comment field, want the text I-beam", hosted, got)
		}
		save := mustLabel(t, rig.labels(), "Save")
		if got := rig.cursorAt(frame, save.bounds.Min.X+3, save.bounds.Min.Y+5); got != pointer.CursorPointer {
			t.Errorf("hosted=%v: cursor is %v over Save, want the hand", hosted, got)
		}
		rig.s.AnnotateOpen = false
	}
}

func TestP5M1_HeldMessageEditorShowsTheTextCursor(t *testing.T) {
	for _, hosted := range []bool{false, true} {
		rig, out := heldRig(t, []byte("HTTP/1.1 200 OK\r\nContent-Type: text/plain\r\n\r\nhello"))
		frame := func() { rig.frame() }
		if hosted {
			frame = rig.hostedFrame
		}
		for i := 0; i < 3; i++ {
			frame()
		}
		note := mustLabel(t, rig.labels(), "edit the message above, then Forward")
		fwd := mustLabel(t, rig.labels(), "Forward")
		for _, y := range []int{140, 300, note.bounds.Min.Y - 40} {
			if got := rig.cursorAt(frame, 200, y); got != pointer.CursorText {
				t.Errorf("hosted=%v: cursor is %v inside the held message editor at y=%d, want the text I-beam", hosted, got, y)
			}
		}
		if got := rig.cursorAt(frame, fwd.bounds.Min.X+3, fwd.bounds.Min.Y+5); got != pointer.CursorPointer {
			t.Errorf("hosted=%v: cursor is %v over Forward, want the hand", hosted, got)
		}
		rig.s.ForwardBtn.Click()
		rig.frames(2)
		<-out
	}
}

func TestP5M2_LiveFlowInInspectorIsNotCopiedEveryFrame(t *testing.T) {
	rig := newUIRig(t, image.Pt(1280, 720))
	rig.pinFont()
	const bodySize = 8 << 20
	f := rig.s.Store.Add(&Flow{Kind: FlowHTTP, Method: "POST", Host: "up.example.com", Path: "/upload", URL: "https://up.example.com/upload",
		ReqHeaders: [][2]string{{"Content-Type", "application/octet-stream"}}, ReqBody: make([]byte, bodySize)})
	rig.s.Selected = f.ID
	rig.frames(5)
	var a, b runtime.MemStats
	runtime.ReadMemStats(&a)
	rig.frames(20)
	runtime.ReadMemStats(&b)
	if perFrame := (b.TotalAlloc - a.TotalAlloc) / 20; perFrame > bodySize/8 {
		t.Errorf("a selected in-flight flow with an %d MB request body allocates %d KB per frame: the inspector copies the body on every redraw", bodySize>>20, perFrame>>10)
	}

	rig.s.Store.SetAnnotation(f.ID, "red", "note")
	if got := rig.s.inspectedFlow(); got == nil || got.Comment != "note" || len(got.ReqBody) != bodySize {
		t.Errorf("after annotating, the inspected flow is %+v, want the fresh comment and the same body", got)
	}
	rig.s.Store.Update(f, func() { f.Status = "200 OK"; f.StatusCode = 200; f.RespBody = []byte("done") })
	if got := rig.s.inspectedFlow(); got == nil || got.StatusCode != 200 || string(got.RespBody) != "done" {
		t.Errorf("after the response arrived, the inspected flow still shows the old state: %+v", got)
	}
	rig.s.Store.MarkAllEnded()
	if got := rig.s.inspectedFlow(); got == nil || got.Live() {
		t.Error("after the proxy stopped, the inspected flow still counts as in flight")
	}
	rig.s.Store.Delete(f.ID)
	if got := rig.s.inspectedFlow(); got != nil {
		t.Error("a deleted flow is still inspected")
	}
}
