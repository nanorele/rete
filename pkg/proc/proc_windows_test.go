//go:build windows

package proc

import (
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

const helperEnv = "RETE_PROC_TEST_HELPER"

func TestMain(m *testing.M) {
	if os.Getenv(helperEnv) != "" {
		time.Sleep(time.Minute)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func startHelper(t *testing.T, path string, job *Job) *Process {
	t.Helper()
	p, err := Start(path, nil, []string{helperEnv + "=1"}, job)
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, uint32(p.Pid))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = windows.TerminateProcess(h, 1)
		_, _ = windows.WaitForSingleObject(h, 5000)
		_ = windows.CloseHandle(h)
	})
	if ok, err := p.Confined(); job != nil && !ok {
		t.Skip("the helper could not be put in a job:", err)
	}
	return p
}

func helperHandle(t *testing.T, p *Process) windows.Handle {
	t.Helper()
	h, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, uint32(p.Pid))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = windows.CloseHandle(h) })
	return h
}

func running(h windows.Handle, wait time.Duration) bool {
	ev, _ := windows.WaitForSingleObject(h, uint32(wait.Milliseconds()))
	return ev == uint32(windows.WAIT_TIMEOUT)
}

func selfAndForeignCopy(t *testing.T) (self, foreign string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	src, err := os.Open(self)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = src.Close() }()
	foreign = filepath.Join(t.TempDir(), "foreign.exe")
	dst, err := os.Create(foreign)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(dst, src); err != nil {
		t.Fatal(err)
	}
	if err := dst.Close(); err != nil {
		t.Fatal(err)
	}
	return self, foreign
}

func TestJobActiveIgnoresForeignImages(t *testing.T) {
	job := NewJob()
	if job == nil {
		t.Fatal("no job object")
	}
	t.Cleanup(job.Close)
	self, foreign := selfAndForeignCopy(t)
	startHelper(t, self, job)
	startHelper(t, foreign, job)
	if n := job.active(); n != 1 {
		t.Fatalf("the job counts %d live processes, want only the 1 started from its own program folder", n)
	}
}

func TestWaitIgnoresForeignProgramLeftInTheJob(t *testing.T) {
	job := NewJob()
	if job == nil {
		t.Fatal("no job object")
	}
	t.Cleanup(job.Close)
	self, foreign := selfAndForeignCopy(t)
	own := startHelper(t, self, job)
	startHelper(t, foreign, job)
	if err := windows.TerminateProcess(helperHandle(t, own), 0); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- own.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("wait = %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the process is still waited for while only a foreign program is left in its job")
	}
}

func TestJobCloseKillsOwnImagesAndSparesForeignPrograms(t *testing.T) {
	job := NewJob()
	if job == nil {
		t.Fatal("no job object")
	}
	self, foreign := selfAndForeignCopy(t)
	own := helperHandle(t, startHelper(t, self, job))
	other := helperHandle(t, startHelper(t, foreign, job))
	job.Close()
	job.Close()
	if running(own, 5*time.Second) {
		t.Error("closing the job left its own process running")
	}
	if !running(other, 500*time.Millisecond) {
		t.Error("closing the job killed a foreign program started from inside it")
	}
}

func TestJobCloseRaceWithWait(t *testing.T) {
	job := NewJob()
	if job == nil {
		t.Fatal("no job object")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	first := startHelper(t, self, job)
	startHelper(t, self, job)
	if err := windows.TerminateProcess(helperHandle(t, first), 0); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- first.Wait() }()
	time.Sleep(400 * time.Millisecond)
	job.Close()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("wait did not return after the job was closed")
	}
}

func TestJobDoesNotClaimAProcessItCouldNotHold(t *testing.T) {
	job := NewJob()
	if job == nil {
		t.Fatal("no job object")
	}
	t.Cleanup(job.Close)
	if got, err := confine(job, 0); got != nil || err == nil {
		t.Fatalf("a process that could not be assigned to the job is reported as confined by it (err %v)", err)
	}
	if got, err := confine(nil, 0); got != nil || err != nil {
		t.Fatalf("confine made up a job")
	}
}

func TestProcessIdStaysReservedUntilRelease(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	p := startHelper(t, self, nil)
	if err := windows.TerminateProcess(helperHandle(t, p), 3); err != nil {
		t.Fatal(err)
	}
	if err := p.Wait(); err == nil || err.Error() != "exit status 3" {
		t.Fatalf("wait = %v", err)
	}
	var code uint32
	if err := windows.GetExitCodeProcess(p.handle, &code); err != nil || code != 3 {
		t.Fatalf("the process handle was let go before the tree could be stopped: code %d, %v", code, err)
	}
	p.Release()
	p.Release()
	if err := windows.GetExitCodeProcess(p.handle, &code); err == nil {
		t.Fatal("release kept the handle open")
	}
}

func TestOwnImageTellsBrowserFilesFromForeignPrograms(t *testing.T) {
	const own = `C:\stub\Browser\Application\browser.exe`
	for image, want := range map[string]bool{
		`C:\stub\Browser\Application\browser.exe`:      true,
		`c:\STUB\browser\application\1.2.3\helper.exe`: true,
		`C:\stub\Browser\Applications\mail.exe`:        false,
		`C:\stub\Mail\mail.exe`:                        false,
		`C:\stub\Shims\Browser.exe`:                    true,
		"":                                             true,
	} {
		if got := ownImage(own, image); got != want {
			t.Errorf("ownImage(%q) = %v, want %v", image, got, want)
		}
	}
	if !ownImage("", `C:\stub\Mail\mail.exe`) {
		t.Error("a job that does not know its program must treat every process as its own")
	}
}
