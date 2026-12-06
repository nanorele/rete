package ui

import (
	"image"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"rete/internal/model"
	"rete/internal/persist"
	"rete/internal/ui/collections"
	"rete/internal/ui/workspace"
)

func TestSidebarHost_PointerStateIsStableAcrossFrames(t *testing.T) {
	rig := newUIRig(t, image.Pt(1000, 700))
	a := reflect.ValueOf(rig.ui.sidebarHost()).Elem()
	b := reflect.ValueOf(rig.ui.sidebarHost()).Elem()
	for i := 0; i < a.NumField(); i++ {
		f := a.Type().Field(i)
		if f.Type.Kind() != reflect.Pointer {
			continue
		}
		if a.Field(i).IsNil() {
			t.Errorf("sidebarHost().%s is nil: per-frame hosts must alias AppUI state, a lazily allocated widget loses its events every frame", f.Name)
			continue
		}
		if a.Field(i).Pointer() != b.Field(i).Pointer() {
			t.Errorf("sidebarHost().%s differs between two calls", f.Name)
		}
	}
}

func TestToggleSettings_DiscardsEditorStateOnClose(t *testing.T) {
	rig := newUIRig(t, image.Pt(1000, 700))
	ui := rig.ui
	ui.toggleSettings()
	if !ui.SettingsOpen || ui.SettingsState == nil {
		t.Fatal("first toggle must open settings with a fresh editor")
	}
	ui.toggleSettings()
	if ui.SettingsOpen {
		t.Fatal("second toggle must close settings")
	}
	if ui.SettingsState != nil {
		t.Fatal("closing with the title-bar gear must discard the editor state, a stale draft overwrites later changes")
	}
}

func TestOpenRequestInTab_DoesNotBlockOnUnreachableBodyFile(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("needs a UNC path that blocks os.Stat")
	}
	rig := newUIRig(t, image.Pt(1000, 700))
	ui := rig.ui
	node := reqNode("upload", 1)
	node.Request.BodyType = model.BodyBinary
	node.Request.BinaryPath = `\\10.255.255.1\share\body.bin`

	done := make(chan struct{})
	start := time.Now()
	go func() {
		ui.openRequestInTab(node)
		close(done)
	}()
	select {
	case <-done:
		if d := time.Since(start); d > 500*time.Millisecond {
			t.Fatalf("opening a request with an unreachable body file blocked the caller for %v", d)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("opening a request with an unreachable body file blocked the caller for more than 3s")
	}
}

func TestOpenRequestInTab_FileSizeArrivesAsync(t *testing.T) {
	rig := newUIRig(t, image.Pt(1000, 700))
	ui := rig.ui
	path := filepath.Join(t.TempDir(), "body.bin")
	if err := os.WriteFile(path, make([]byte, 1234), 0o600); err != nil {
		t.Fatal(err)
	}
	node := reqNode("upload", 1)
	node.Request.BodyType = model.BodyBinary
	node.Request.BinaryPath = path
	ui.openRequestInTab(node)
	rt := ui.Tabs[len(ui.Tabs)-1]
	deadline := time.Now().Add(2 * time.Second)
	for rt.BinaryFileSize == 0 && time.Now().Before(deadline) {
		ui.drainUITasks()
		time.Sleep(5 * time.Millisecond)
	}
	if rt.BinaryFileSize != 1234 {
		t.Fatalf("binary body size = %d, want 1234", rt.BinaryFileSize)
	}
}

func TestFlushSaveState_MarshalsOffTheFrame(t *testing.T) {
	rig := newUIRig(t, image.Pt(1000, 700))
	ui := rig.ui
	tab := workspace.NewRequestTab("big")
	tab.ReqEditor.SetText(strings.Repeat("{\"k\":\"v\",\"n\":[1,2,3]}\n", (16<<20)/22))
	ui.Tabs = append(ui.Tabs, tab)

	state := ui.buildStateSnapshot()
	m0 := time.Now()
	if _, err := persist.MarshalIndentEasy(&state, "  "); err != nil {
		t.Fatal(err)
	}
	marshalDur := time.Since(m0)

	ui.saveNeeded = true
	ui.saveMarkedAt = time.Now().Add(-time.Minute)
	f0 := time.Now()
	ui.flushSaveState()
	flushDur := time.Since(f0)
	ui.stateSaveWG.Wait()

	if flushDur > marshalDur/2 {
		t.Fatalf("flushSaveState spent %v on the calling goroutine; marshalling the same state takes %v, so it is still done in the frame", flushDur, marshalDur)
	}
	data, err := os.ReadFile(persist.StateFilePath())
	if err != nil || len(data) < 16<<20 {
		t.Fatalf("state file not written completely: err=%v size=%d", err, len(data))
	}
}

func TestFlushCollectionSaves_DoesNotRearmTimerEveryFrame(t *testing.T) {
	rig := newUIRig(t, image.Pt(800, 600))
	ui := rig.ui
	ui.markCollectionDirty(colWithID("pending-col"))
	armed := ui.collectionFlushArms
	for i := 0; i < 10; i++ {
		ui.flushCollectionSaves()
	}
	if got := ui.collectionFlushArms - armed; got != 0 {
		t.Fatalf("10 frames with one pending save armed %d extra timers; each one wakes the window again", got)
	}
}

func bigCollection(id string) *collections.ParsedCollection {
	root := &collections.CollectionNode{Name: "root", IsFolder: true}
	col := &collections.ParsedCollection{ID: id, Name: id, Root: root}
	root.Collection = col
	body := strings.Repeat("x", 400)
	for f := 0; f < 50; f++ {
		fld := &collections.CollectionNode{Name: "folder", IsFolder: true, Parent: root, Collection: col, Depth: 1}
		for i := 0; i < 100; i++ {
			fld.Children = append(fld.Children, &collections.CollectionNode{Name: "req", Parent: fld, Collection: col, Depth: 2,
				Request: &model.ParsedRequest{Name: "req", Method: "POST", URL: "https://example.com/api/v1/items", Body: body,
					Headers: map[string]string{"Content-Type": "application/json", "Authorization": "Bearer {{token}}"}}})
		}
		root.Children = append(root.Children, fld)
	}
	return col
}

func TestFlushCollectionSaves_EncodesOffTheFrame(t *testing.T) {
	rig := newUIRig(t, image.Pt(800, 600))
	ui := rig.ui
	col := bigCollection("big-col")

	s0 := time.Now()
	_, data := collections.Snapshot(col)
	snapDur := time.Since(s0)
	if len(data) < 1<<20 {
		t.Fatalf("fixture too small: %d bytes", len(data))
	}

	ui.markCollectionDirty(col)
	ui.dirtyCollections[col.ID].last = time.Now().Add(-2 * collectionSaveDebounce)
	f0 := time.Now()
	ui.flushCollectionSaves()
	flushDur := time.Since(f0)
	ui.collectionSaveWG.Wait()

	if flushDur > snapDur*2/3 {
		t.Fatalf("flushCollectionSaves spent %v on the calling goroutine; a full snapshot+encode takes %v, so the JSON encoding still runs in the frame", flushDur, snapDur)
	}
	written, err := os.ReadFile(filepath.Join(persist.CollectionsDir(), col.ID+".json"))
	if err != nil || len(written) != len(data) {
		t.Fatalf("collection file wrong: err=%v size=%d want %d", err, len(written), len(data))
	}
}
