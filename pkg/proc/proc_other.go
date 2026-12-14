//go:build !windows

package proc

import (
	"os"
	"os/exec"
	"syscall"
)

type Process struct {
	Pid int
	cmd *exec.Cmd
}

func Start(path string, args, env []string, _ *Job) (*Process, error) {
	cmd := exec.Command(path, args...)
	if len(env) > 0 {
		cmd.Env = append(os.Environ(), env...)
	}
	cmd.SysProcAttr = sysProcAttr()
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &Process{Pid: cmd.Process.Pid, cmd: cmd}, nil
}

func (p *Process) Wait() error { return p.cmd.Wait() }

func (p *Process) Confined() (bool, error) { return false, nil }

func (p *Process) Release() {}

type Job struct{}

func NewJob() *Job    { return nil }
func (j *Job) Close() {}

func KillTree(pid int) {
	if pid <= 1 {
		return
	}
	_ = syscall.Kill(-pid, syscall.SIGKILL)
}
