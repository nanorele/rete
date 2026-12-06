//go:build windows

package browser

import (
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"rete/internal/persist"
)

func TestBrowserIsNeverLookedUpInTheCurrentFolder(t *testing.T) {
	dir := t.TempDir()
	rel := filepath.Join("Google", "Chrome", "Application", "chrome.exe")
	if err := os.MkdirAll(filepath.Join(dir, filepath.Dir(rel)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, rel), []byte("not a browser"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	if got := firstExisting([]string{"", filepath.Join("", "Google", "Chrome", "Application", "chrome.exe")}); got != "" {
		t.Fatalf("with %%ProgramFiles%% unset the browser was found at the relative path %q, that is, in whatever folder the application was started from", got)
	}
	abs := filepath.Join(dir, rel)
	if got := firstExisting([]string{abs}); got != abs {
		t.Fatalf("firstExisting(%q) = %q", abs, got)
	}
}

func TestBrowserThatCouldNotBePutInTheJobIsStillStoppedWithItsSession(t *testing.T) {
	persist.SetConfigOverride(t.TempDir())
	t.Cleanup(func() { persist.SetConfigOverride("") })

	job := newKillJob()
	if job == nil {
		t.Fatal("no job object")
	}
	t.Cleanup(job.close)
	if got, err := confine(job, 0); got != nil || err == nil {
		t.Fatalf("a process that could not be assigned to the job is reported as confined by it (err %v)", err)
	}
	if got, err := confine(nil, 0); got != nil || err != nil {
		t.Fatalf("confine made up a job")
	}

	s := newTestSession(t, nil)
	s.Profile = Profile{ID: "abcdef123", Engine: EngineChrome}
	s.job = newKillJob()
	s.adopt(&process{})
	if s.job != nil {
		t.Fatalf("the session keeps a job its browser is not in: stopping would close the job and leave the browser running")
	}
	log, _ := os.ReadFile(DiagPath())
	if !strings.Contains(string(log), "chrome/abcdef") || !strings.Contains(string(log), "job") {
		t.Fatalf("the diagnostic log does not mention it: %q", log)
	}

	inJob := newTestSession(t, nil)
	inJob.job = newKillJob()
	t.Cleanup(func() { inJob.job.close() })
	inJob.adopt(&process{job: inJob.job})
	if inJob.job == nil {
		t.Fatalf("a browser that is in its job lost it")
	}
}

var procGetObjectType = gdi32.NewProc("GetObjectType")

func TestWindowDPIWithoutGetDpiForWindow(t *testing.T) {
	old := dpiProc
	dpiProc = user32.NewProc("ReteNoSuchProcedure")
	t.Cleanup(func() { dpiProc = old })
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("on a Windows without GetDpiForWindow the application panics: %v", r)
		}
	}()
	if dpi := windowDPI(0); dpi < 96 || dpi > 960 {
		t.Fatalf("windowDPI = %d", dpi)
	}
	if w := frameWidth(0); w != 0 {
		t.Fatalf("frameWidth of no window = %d", w)
	}
	dpiProc = old
	if dpi := windowDPI(0); dpi < 96 || dpi > 960 {
		t.Fatalf("windowDPI of no window = %d, want the screen's", dpi)
	}
}

func TestBackdropBrushIsKeptWhenTheViewIsGone(t *testing.T) {
	was := color.NRGBA{R: 0x33, G: 0x22, B: 0x11, A: 255}
	brush, _, _ := procCreateSolidBrush.Call(0x00112233)
	if brush == 0 {
		t.Fatal("no brush")
	}
	backdropMu.Lock()
	oldBrush, oldColor := backdropBrush, backdropColor
	backdropBrush, backdropColor = brush, was
	backdropMu.Unlock()
	t.Cleanup(func() {
		backdropMu.Lock()
		backdropBrush, backdropColor = oldBrush, oldColor
		backdropMu.Unlock()
		_, _, _ = procDeleteObject.Call(brush)
	})

	applyBackdrop(0, color.NRGBA{R: 200, A: 255})

	backdropMu.Lock()
	gotBrush, gotColor := backdropBrush, backdropColor
	backdropMu.Unlock()
	if kind, _, _ := procGetObjectType.Call(brush); kind == 0 {
		t.Errorf("the brush the window class still paints with was deleted although the new one could not be set")
	}
	if gotBrush != brush || gotColor != was {
		t.Errorf("a colour that was not applied is remembered as the current one (%v): setting it again would be skipped", gotColor)
	}
}

func TestWindowThatCouldNotBeMovedIsLogged(t *testing.T) {
	persist.SetConfigOverride(t.TempDir())
	t.Cleanup(func() { persist.SetConfigOverride("") })
	v := &View{host: NativeHost{Handle: 1, Run: func(f func()) { f() }}, chromium: true, frames: make(map[uintptr]*viewFrame)}
	v.adopt(0, 1, true)
	log, _ := os.ReadFile(DiagPath())
	if !strings.Contains(string(log), "could not be moved into the application window") {
		t.Fatalf("a browser window that stayed outside the application window left no trace in the diagnostic log: %q", log)
	}
}
