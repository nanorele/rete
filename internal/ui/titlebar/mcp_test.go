package titlebar

import (
	"strings"
	"testing"
	"time"

	"rete/internal/ui/theme"

	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/io/system"
)

func TestMCPCommandAndTexts(t *testing.T) {
	if got := MCPCommand("http://127.0.0.1:1/mcp"); got != "claude mcp add --transport http rete http://127.0.0.1:1/mcp" {
		t.Errorf("command = %q", got)
	}
	m := &MCPState{}
	if m.statusText() != "MCP: off" || !strings.Contains(strings.Join(m.instructions(), " "), "Turn the switch on") {
		t.Errorf("off = %q %v", m.statusText(), m.instructions())
	}
	m.On, m.URL = true, "http://127.0.0.1:1/mcp"
	if m.statusText() != "MCP: on" || !strings.Contains(m.instructions()[0], m.URL) {
		t.Errorf("on = %v", m.instructions())
	}
	m.Err = "busy"
	if !strings.Contains(m.instructions()[0], "busy") {
		t.Errorf("err = %v", m.instructions())
	}
	if mcpDotColor(false, "x") != theme.DangerText || mcpDotColor(true, "") != theme.AccentText || mcpDotColor(false, "") != theme.FgMuted {
		t.Error("dot colours")
	}
}

func mcpBtnX(rg *rig) float32 {
	return float32(rg.sz.X - 46*3 - 25)
}

func hoverMCP(t *testing.T, rg *rig) {
	t.Helper()
	x := mcpBtnX(rg)
	rg.move(x, 15)
	rg.frames(2)
	if !rg.b.MCP.PopupOpen {
		t.Fatal("hovering the button must open the popup")
	}
	rg.move(x, 40)
	rg.frames(2)
	if !rg.b.MCP.PopupOpen {
		t.Fatal("moving from the button into the popup keeps it open")
	}
}

func TestMCPPopupOpensOnHoverAndClosesOnLeave(t *testing.T) {
	rg := newRig(t, 900)
	calls := 0
	rg.b.MCP.OnToggle = func() { calls++ }
	rg.frames(2)
	x := mcpBtnX(rg)
	rg.move(x, 15)
	rg.press(x, 15)
	rg.release(x, 15)
	if calls != 0 || !rg.b.MCP.PopupOpen {
		t.Fatalf("a click must not toggle the server: calls=%d open=%v", calls, rg.b.MCP.PopupOpen)
	}
	rg.move(x, 60)
	if !rg.b.MCP.PopupOpen {
		t.Fatal("hovering the popup keeps it open")
	}
	rg.move(10, 15)
	if rg.b.MCP.PopupOpen {
		t.Error("the popup must close as soon as the pointer leaves it")
	}
	rg.move(x, 15)
	rg.frames(1)
	if !rg.b.MCP.PopupOpen {
		t.Fatal("re-hovering reopens the popup")
	}
	rg.move(x, 400)
	if rg.b.MCP.PopupOpen {
		t.Error("leaving through the bottom closes the popup at once")
	}
}

func TestMCPPopupSwitchToggles(t *testing.T) {
	rg := newRig(t, 900)
	rg.b.MCP.OnToggle = func() { rg.b.MCP.On = !rg.b.MCP.On }
	rg.frames(2)
	hoverMCP(t, rg)
	sx, sy := float32(rg.sz.X-46*3-12-18), float32(30+12+10)
	rg.move(sx, sy)
	rg.press(sx, sy)
	rg.release(sx, sy)
	if !rg.b.MCP.On || !rg.b.MCP.Switch.Value {
		t.Fatalf("switch must turn the server on: on=%v value=%v", rg.b.MCP.On, rg.b.MCP.Switch.Value)
	}
	rg.press(sx, sy)
	rg.release(sx, sy)
	if rg.b.MCP.On || rg.b.MCP.Switch.Value {
		t.Fatalf("switch must turn the server off: on=%v value=%v", rg.b.MCP.On, rg.b.MCP.Switch.Value)
	}
	rg.b.MCP.On = true
	rg.frames(1)
	if !rg.b.MCP.Switch.Value {
		t.Error("the switch must follow the server state")
	}
	lx := float32(rg.sz.X - 46*3 - 300)
	rg.move(lx, sy)
	rg.press(lx, sy)
	rg.release(lx, sy)
	if !rg.b.MCP.On {
		t.Error("clicking the status label must not toggle the server")
	}
}

func TestMCPPopupCursors(t *testing.T) {
	rg := newRig(t, 900)
	rg.b.MCP.On = true
	rg.b.MCP.URL = "http://127.0.0.1:1/mcp"
	rg.frames(2)
	rg.move(mcpBtnX(rg), 15)
	if c := rg.r.Cursor(); c == pointer.CursorPointer {
		t.Error("the MCP button keeps the normal cursor")
	}
	hoverMCP(t, rg)
	for _, y := range []float32{45, 75} {
		rg.move(float32(rg.sz.X-46*3-300), y)
		if c := rg.r.Cursor(); c == pointer.CursorPointer {
			t.Errorf("y=%v: plain popup text must keep the normal cursor", y)
		}
	}
	sx, sy := float32(rg.sz.X-46*3-12-18), float32(30+12+10)
	rg.move(sx, sy)
	if c := rg.r.Cursor(); c != pointer.CursorPointer {
		t.Errorf("the switch shows the hand cursor, got %v", c)
	}
}

func TestMCPPopupEscapeAndCopy(t *testing.T) {
	rg := newRig(t, 900)
	rg.b.MCP.On = true
	rg.b.MCP.URL = "http://127.0.0.1:1/mcp"
	rg.frames(2)
	hoverMCP(t, rg)
	rg.b.MCP.CopyBtn.Click()
	rg.frames(2)
	if rg.b.MCP.copied.IsZero() {
		t.Error("copy must record the time")
	}
	rg.b.MCP.copied = time.Time{}
	rg.b.MCP.CmdBtn.Click()
	rg.frames(2)
	if rg.b.MCP.copied.IsZero() {
		t.Error("clicking the command must copy it")
	}
	rg.move(mcpBtnX(rg), 15)
	rg.frames(1)
	rg.r.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	rg.frames(2)
	if rg.b.MCP.PopupOpen {
		t.Error("escape must close the popup")
	}
	rg.move(mcpBtnX(rg)+1, 16)
	rg.frames(2)
	if rg.b.MCP.PopupOpen {
		t.Error("escape keeps the popup closed while the pointer stays on the button")
	}
	rg.move(10, 15)
	rg.move(mcpBtnX(rg), 15)
	rg.frames(1)
	if !rg.b.MCP.PopupOpen {
		t.Error("re-entering after escape opens the popup again")
	}
}

func TestMCPPopupPressInsideKeepsItOpen(t *testing.T) {
	rg := newRig(t, 900)
	rg.frames(2)
	hoverMCP(t, rg)
	x := mcpBtnX(rg)
	rg.press(x, 40)
	rg.release(x, 40)
	if !rg.b.MCP.PopupOpen {
		t.Error("a press inside the popup must not close it")
	}
}

func TestMCPPopupIsClientArea(t *testing.T) {
	rg := newRig(t, 900)
	rg.frames(2)
	hoverMCP(t, rg)
	x := mcpBtnX(rg)
	for _, y := range []float32{30, 31, 60} {
		for _, px := range []float32{x, x - 200} {
			if a, ok := rg.r.ActionAt(f32.Pt(px, y)); !ok || a != system.ActionRaise {
				t.Errorf("popup at (%v,%v) must be client area for the OS hit test, got %v %v", px, y, a, ok)
			}
		}
	}
	sx, sy := float32(rg.sz.X-46*3-12-18), float32(30+12+10)
	if a, ok := rg.r.ActionAt(f32.Pt(sx, sy)); !ok || a != system.ActionRaise {
		t.Errorf("the switch inside the popup must be client area too, got %v %v", a, ok)
	}
}
