//go:build !windows

package browser

import (
	"os"
	"os/exec"
	"syscall"
)

type process struct {
	pid int
	cmd *exec.Cmd
}

func startProcess(path string, args, env []string, _ *killJob) (*process, error) {
	cmd := exec.Command(path, args...)
	if len(env) > 0 {
		cmd.Env = append(os.Environ(), env...)
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &process{pid: cmd.Process.Pid, cmd: cmd}, nil
}

func (p *process) wait() error { return p.cmd.Wait() }

func (p *process) confined() (bool, error) { return false, nil }
