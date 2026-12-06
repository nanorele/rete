//go:build windows

package browser

import (
	"fmt"
	"os"
	"strings"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

// process is a launched browser.
type process struct {
	pid    int
	handle windows.Handle
	job    *killJob
	jobErr error
}

// environment is the environment block of a new process: this process's own
// with env laid over it.
func environment(env []string) *uint16 {
	if len(env) == 0 {
		return nil
	}
	name := func(kv string) string {
		if i := strings.IndexByte(kv, '='); i > 0 {
			return strings.ToUpper(kv[:i])
		}
		return strings.ToUpper(kv)
	}
	over := make(map[string]bool, len(env))
	for _, kv := range env {
		over[name(kv)] = true
	}
	var all []string
	for _, kv := range os.Environ() {
		if !over[name(kv)] {
			all = append(all, kv)
		}
	}
	// A block: the variables one after another, each ended by a zero, and a
	// zero more at the end.
	var buf []uint16
	for _, kv := range append(all, env...) {
		buf = append(buf, utf16.Encode([]rune(kv))...)
		buf = append(buf, 0)
	}
	buf = append(buf, 0)
	return &buf[0]
}

// startProcess launches a browser inside job. The process is created
// suspended and resumed once it is in the job, so every process it spawns
// belongs to the job as well. env is laid over the environment the process
// inherits.
//
// The browser runs as the person, with the sandbox it has of its own. Having
// the system confine the whole browser on top of that was tried, both by
// starting it at low integrity and with a restricted identity: Chrome, Edge
// and Firefox all fail to start or to load a page that way, because the part
// of a browser that sets up its own sandbox needs the rights of an ordinary
// program to do it.
func startProcess(path string, args, env []string, job *killJob) (*process, error) {
	exe, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	cmdline, err := windows.UTF16PtrFromString(windows.ComposeCommandLine(append([]string{path}, args...)))
	if err != nil {
		return nil, err
	}
	var si windows.StartupInfo
	si.Cb = uint32(unsafe.Sizeof(si))
	var pi windows.ProcessInformation
	flags := uint32(windows.CREATE_SUSPENDED)
	block := environment(env)
	if block != nil {
		flags |= windows.CREATE_UNICODE_ENVIRONMENT
	}
	if err := windows.CreateProcess(exe, cmdline, nil, nil, false, flags, block, nil, &si, &pi); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	job, jobErr := confine(job, pi.Process)
	_, _ = windows.ResumeThread(pi.Thread)
	_ = windows.CloseHandle(pi.Thread)
	return &process{pid: int(pi.ProcessId), handle: pi.Process, job: job, jobErr: jobErr}, nil
}

func confine(job *killJob, proc windows.Handle) (*killJob, error) {
	if job == nil {
		return nil, nil
	}
	if err := windows.AssignProcessToJobObject(job.handle, proc); err != nil {
		return nil, err
	}
	return job, nil
}

func (p *process) confined() (bool, error) { return p.job != nil, p.jobErr }

// wait blocks until the browser has exited: the process that was launched
// and every process it left behind.
//
// The launched process is not always the browser for its whole life. A
// browser that restarts itself (Firefox does after clearing its caches, or
// to come up in another mode) starts its successor and exits, with success.
// The successor is in the same job, and as long as anything is, the browser
// is still running.
func (p *process) wait() error {
	if _, err := windows.WaitForSingleObject(p.handle, windows.INFINITE); err != nil {
		return err
	}
	var code uint32
	err := windows.GetExitCodeProcess(p.handle, &code)
	_ = windows.CloseHandle(p.handle)
	if err == nil && code == 0 {
		for p.job.active() > 0 {
			time.Sleep(150 * time.Millisecond)
		}
	}
	if err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("exit status %d", code)
	}
	return nil
}
