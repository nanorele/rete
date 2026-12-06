package workspace

import (
	"context"
	"image"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nanorele/gio/io/key"
)

func TestReview5URLEnterAsksForTheFrameThatSends(t *testing.T) {
	rig := newVStackRig()
	rig.frames(2)
	rig.r.Source().Execute(key.FocusCmd{Tag: &rig.tab.URLInput})
	rig.frames(2)
	if !review5Focused(rig, &rig.tab.URLInput) {
		t.Fatalf("setup: URL field not focused")
	}
	rig.r.Queue(key.Event{Name: key.NameReturn, State: key.Press})
	rig.frame()
	if !rig.tab.URLSubmitted {
		t.Fatalf("setup: Enter did not submit the URL")
	}
	wake, ok := rig.r.WakeupTime()
	if !ok || wake.After(rig.now) {
		t.Errorf("Enter in the URL field set URLSubmitted after the host had polled it for this frame and asked for no new frame (next wake-up in %v, ok=%v): the request starts only on the next unrelated event or caret blink", wake.Sub(rig.now), ok)
	}
}

func TestReview5KeyboardOpenedMenuIsPlacedAtItsButton(t *testing.T) {
	rig := newVStackRig()
	rig.size = image.Pt(1000, 700)
	fixWindow(t, rig)
	rig.frames(3)
	box, ok := rig.hoverBox(&rig.tab.MethodBtn, image.Rect(0, 2, 300, 36), 4, 6)
	if !ok {
		t.Fatalf("setup: method button not found")
	}
	rig.clickXY((box.Min.X+box.Max.X)/2, (box.Min.Y+box.Max.Y)/2)
	if !rig.tab.MethodListOpen || !rig.tab.methodMenu.ok {
		t.Fatalf("setup: pointer click did not open the method menu (open=%v origin=%+v)", rig.tab.MethodListOpen, rig.tab.methodMenu)
	}
	byMouse := rig.tab.methodMenu.pt
	rig.tab.MethodListOpen = false
	rig.frames(2)

	rig.hoverAt(900, 650)
	rig.r.Source().Execute(key.FocusCmd{Tag: &rig.tab.MethodBtn})
	rig.frames(2)
	rig.r.Queue(key.Event{Name: key.NameReturn, State: key.Press})
	rig.frame()
	rig.r.Queue(key.Event{Name: key.NameReturn, State: key.Release})
	rig.frames(2)
	if !rig.tab.MethodListOpen {
		t.Skip("the method button does not take keyboard activation in this build")
	}
	if got := rig.tab.methodMenu; got.ok && got.pt != byMouse {
		t.Errorf("the method menu opened from the keyboard is placed for a button at %v, the button is at %v: the origin is derived from the mouse position (900,650) and a stale press, so the menu is clamped/flipped against the wrong window edges", got.pt, byMouse)
	}
}

func TestReview5ProtocolSwitchStopsTheRunner(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(5 * time.Millisecond)
		w.WriteHeader(200)
	}))
	defer srv.Close()

	rig := newRunnerRig()
	rig.tab.URLInput.SetText(srv.URL)
	r := rig.tab.EnsureRun()
	r.IterEditor.SetText("100000")
	r.WorkEditor.SetText("1")
	rig.frames(2)
	rig.tab.StartRun(context.Background(), rig.win, nil)
	t.Cleanup(r.stop)
	if !r.running.Load() {
		t.Fatalf("setup: run not started")
	}
	rig.tab.ProtocolClickables[1].Click()
	rig.frames(2)
	if rig.tab.Method != MethodWS {
		t.Fatalf("setup: protocol not switched (%q)", rig.tab.Method)
	}
	deadline := time.Now().Add(2 * time.Second)
	for r.running.Load() && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if r.running.Load() {
		t.Errorf("the tab is a WebSocket tab now (no Multiple tab, the action button reads CONNECT) but the load run keeps sending requests with nothing on screen to stop it")
	}
}

func TestReview5ExampleSwitchDoesNotOrphanTheArrivedResponseFile(t *testing.T) {
	tab, _ := p3ExampleTab(t)
	rig := newVStackRig()
	rig.tab = tab
	rig.frames(2)

	f, err := os.CreateTemp(t.TempDir(), "rete-resp-*.tmp")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("late body")
	_ = f.Close()
	tab.isRequesting = true
	if !tab.sendResponse(context.Background(), tabResponse{requestID: tab.requestID.Load(), status: "200 OK", respFile: f.Name(), respSize: 9}) {
		t.Fatalf("setup: response not queued")
	}
	tab.applyExample(nil, 0)
	rig.frames(3)
	if tab.respFile == f.Name() {
		t.Fatalf("setup: the late response replaced the example")
	}
	if _, err := os.Stat(f.Name()); err == nil {
		t.Errorf("a response that arrived just before an example was selected is dropped, but its temp file %s stays on disk with nothing referring to it", filepath.Base(f.Name()))
	}
}
