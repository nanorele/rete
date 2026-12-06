package ui

import (
	"image"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"rete/internal/model"
	"rete/internal/ui/environments"
	"rete/internal/ui/tabbar"
	"rete/internal/ui/workspace"

	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/layout"
)

func review5EnvRig(t *testing.T) (*uiRig, *environments.EnvironmentUI) {
	t.Helper()
	rig := newUIRig(t, image.Pt(1000, 700))
	u := rig.ui
	u.TabBar = tabbar.NewStrip()
	env := &environments.EnvironmentUI{Data: &model.ParsedEnvironment{
		ID:   "env-review5",
		Name: "Env",
		Vars: []model.EnvVar{{Key: "token", Value: "old"}},
	}}
	u.Environments = append(u.Environments, env)
	u.ActiveEnvID = env.Data.ID
	u.activeEnvDirty = true
	u.refreshActiveEnv()
	return rig, env
}

func review5TypeInVarPopup(u *AppUI, tab *workspace.RequestTab, value string) {
	u.VarPopup.OpenAt("token", "old", &tab.URLInput, struct{ Start, End int }{0, 9}, f32.Pt(300, 200), u.ActiveEnvID)
	u.VarPopup.Editor.SetText(value)
}

func review5EnvValue(env *environments.EnvironmentUI, name string) string {
	for _, v := range env.Data.Vars {
		if v.Key == name {
			return v.Value
		}
	}
	return ""
}

func TestReview5SendShortcutUsesTheValueTypedInTheVarPopup(t *testing.T) {
	got := make(chan string, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got <- r.URL.Path
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(srv.Close)

	rig, _ := review5EnvRig(t)
	u := rig.ui
	tab := workspace.NewRequestTab("req")
	tab.URLInput.SetText(srv.URL + "/{{token}}")
	u.Tabs = append(u.Tabs, tab)
	u.ActiveIdx = 0
	t.Cleanup(func() {
		tab.CancelRequest()
		tab.MarkClosed()
	})

	draw := func() layout.Context {
		return rig.frame(func(gtx layout.Context) { u.layoutApp(gtx) })
	}
	draw()
	review5TypeInVarPopup(u, tab, "new")
	draw()
	gtx := draw()
	gtx.Execute(key.FocusCmd{Tag: &u.VarPopup.Editor})
	draw()
	if !draw().Focused(&u.VarPopup.Editor) || !u.VarPopup.Changed() {
		t.Fatalf("setup: the popup field must be focused and hold an uncommitted value (open=%v)", u.VarPopup.Open)
	}
	press(rig, key.NameReturn, key.ModShortcut)
	draw()

	select {
	case path := <-got:
		if path != "/new" {
			t.Fatalf("Ctrl+Enter sent %q: the request went out with the old value of {{token}} although the popup on screen shows \"new\"", path)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("setup: the request never reached the test server")
	}
}

func TestReview5ClosingATabKeepsTheValueTypedInTheVarPopup(t *testing.T) {
	rig, env := review5EnvRig(t)
	u := rig.ui
	tab := workspace.NewRequestTab("req")
	tab.URLInput.SetText("https://example.test/{{token}}")
	u.Tabs = append(u.Tabs, tab, workspace.NewRequestTab("other"))
	u.ActiveIdx = 0

	review5TypeInVarPopup(u, tab, "new")
	u.requestCloseTab(0)
	if u.VarPopup.Open {
		t.Fatal("setup: closing the tab must close the popup")
	}
	if got := review5EnvValue(env, "token"); got != "new" {
		t.Fatalf("the value typed into the variable popup was dropped when the tab closed (token = %q); moving the mouse away would have saved it", got)
	}
}

func TestReview5FlowCanvasKeepsKeyboardFocusAfterAConfirmation(t *testing.T) {
	rig := newUIRig(t, image.Pt(1200, 800))
	u := rig.ui
	u.TabBar = tabbar.NewStrip()
	u.Tabs = append(u.Tabs, workspace.NewRequestTab("req"))
	u.SidebarSection = "flows"
	u.Flow = u.newFlowEditor()
	u.Flow.CreateNew()
	draw := func() layout.Context {
		return rig.frame(func(gtx layout.Context) { u.layoutApp(gtx) })
	}
	draw()
	gtx := draw()
	gtx.Execute(key.FocusCmd{Tag: u.Flow})
	draw()
	if !draw().Focused(u.Flow) {
		t.Skip("setup: the canvas does not take keyboard focus in this rig")
	}

	u.Flow.ConfirmDelete("Delete block \"B\"?", "This cannot be undone.", func() {})
	draw()
	draw()
	press(rig, key.NameReturn, 0)
	draw()
	if u.confirm.Open {
		t.Fatal("setup: Enter must answer the confirmation")
	}
	draw()
	if !draw().Focused(u.Flow) {
		t.Fatal("after the confirmation closes the canvas has no keyboard focus: Delete, Ctrl+C, Ctrl+V and Ctrl+D do nothing until the canvas is clicked again")
	}
}
