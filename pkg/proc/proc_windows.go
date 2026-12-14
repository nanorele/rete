//go:build windows

package proc

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf16"
	"unsafe"

	"rete/pkg/errs"

	"golang.org/x/sys/windows"
)

type Process struct {
	Pid     int
	handle  windows.Handle
	job     *Job
	jobErr  error
	release sync.Once
}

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
	var buf []uint16
	for _, kv := range append(all, env...) {
		buf = append(buf, utf16.Encode([]rune(kv))...)
		buf = append(buf, 0)
	}
	buf = append(buf, 0)
	return &buf[0]
}

func Start(path string, args, env []string, job *Job) (*Process, error) {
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
		return nil, errs.Wrap(path, err)
	}
	job, jobErr := confine(job, pi.Process)
	_, _ = windows.ResumeThread(pi.Thread)
	_ = windows.CloseHandle(pi.Thread)
	return &Process{Pid: int(pi.ProcessId), handle: pi.Process, job: job, jobErr: jobErr}, nil
}

func confine(job *Job, proc windows.Handle) (*Job, error) {
	if job == nil {
		return nil, nil
	}
	job.mu.Lock()
	defer job.mu.Unlock()
	if err := windows.AssignProcessToJobObject(job.handle, proc); err != nil {
		return nil, err
	}
	if job.image == "" {
		job.image = imageOf(proc)
	}
	return job, nil
}

func (p *Process) Confined() (bool, error) { return p.job != nil, p.jobErr }

func (p *Process) Wait() error {
	if _, err := windows.WaitForSingleObject(p.handle, windows.INFINITE); err != nil {
		return err
	}
	var code uint32
	err := windows.GetExitCodeProcess(p.handle, &code)
	if err == nil && code == 0 {
		for p.job.active() > 0 {
			time.Sleep(150 * time.Millisecond)
		}
	}
	if err != nil {
		return err
	}
	if code != 0 {
		return errors.New("exit status " + strconv.FormatUint(uint64(code), 10))
	}
	return nil
}

func (p *Process) Release() {
	p.release.Do(func() { _ = windows.CloseHandle(p.handle) })
}

type Job struct {
	mu     sync.Mutex
	handle windows.Handle
	image  string
}

func NewJob() *Job {
	h, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil
	}
	if err := limitJob(h, windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE); err != nil {
		_ = windows.CloseHandle(h)
		return nil
	}
	return &Job{handle: h}
}

func limitJob(h windows.Handle, flags uint32) error {
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = flags
	_, err := windows.SetInformationJobObject(h, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)))
	return err
}

func imageOf(proc windows.Handle) string {
	buf := make([]uint16, windows.MAX_LONG_PATH)
	size := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(proc, 0, &buf[0], &size); err != nil {
		return ""
	}
	return windows.UTF16ToString(buf[:size])
}

func ownImage(own, image string) bool {
	if own == "" || image == "" {
		return true
	}
	if strings.EqualFold(filepath.Base(own), filepath.Base(image)) {
		return true
	}
	dir := strings.ToLower(filepath.Dir(own))
	if !strings.HasSuffix(dir, `\`) {
		dir += `\`
	}
	return strings.HasPrefix(strings.ToLower(image), dir)
}

func jobPids(h windows.Handle) []uint32 {
	type idList struct {
		assigned uint32
		listed   uint32
		ids      [1]uintptr
	}
	for n := 256; n <= 1<<16; n *= 4 {
		buf := make([]uintptr, 2+n)
		err := windows.QueryInformationJobObject(h, windows.JobObjectBasicProcessIdList,
			uintptr(unsafe.Pointer(&buf[0])), uint32(unsafe.Offsetof(idList{}.ids)+uintptr(n)*unsafe.Sizeof(buf[0])), nil)
		if errors.Is(err, windows.ERROR_MORE_DATA) {
			continue
		}
		if err != nil {
			return nil
		}
		list := (*idList)(unsafe.Pointer(&buf[0]))
		ids := unsafe.Slice(&list.ids[0], min(int(list.listed), n))
		out := make([]uint32, 0, len(ids))
		for _, pid := range ids {
			out = append(out, uint32(pid))
		}
		return out
	}
	return nil
}

func (j *Job) members() (own []windows.Handle, foreign int) {
	for _, pid := range jobPids(j.handle) {
		h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, pid)
		if err != nil {
			if !errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
				foreign++
			}
			continue
		}
		if ownImage(j.image, imageOf(h)) {
			own = append(own, h)
			continue
		}
		_ = windows.CloseHandle(h)
		foreign++
	}
	return own, foreign
}

func release(handles []windows.Handle) {
	for _, h := range handles {
		_ = windows.CloseHandle(h)
	}
}

func (j *Job) active() int {
	if j == nil {
		return 0
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.handle == 0 {
		return 0
	}
	own, _ := j.members()
	release(own)
	return len(own)
}

func (j *Job) Close() {
	if j == nil {
		return
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.handle == 0 {
		return
	}
	for round := 0; round < 8; round++ {
		own, foreign := j.members()
		if foreign == 0 {
			release(own)
			break
		}
		if len(own) == 0 {
			_ = limitJob(j.handle, 0)
			break
		}
		for _, h := range own {
			_ = windows.TerminateProcess(h, 1)
		}
		for _, h := range own {
			_, _ = windows.WaitForSingleObject(h, 500)
		}
		release(own)
	}
	_ = windows.CloseHandle(j.handle)
	j.handle = 0
}

func KillTree(pid int) {
	if pid <= 0 {
		return
	}
	for p := range Tree(pid) {
		h, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, uint32(p))
		if err != nil {
			continue
		}
		_ = windows.TerminateProcess(h, 1)
		_ = windows.CloseHandle(h)
	}
}
