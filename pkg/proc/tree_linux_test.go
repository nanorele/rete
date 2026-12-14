//go:build linux

package proc

import (
	"os"
	"os/exec"
	"testing"
)

func TestProcessTreeIncludesChildren(t *testing.T) {
	cmd := exec.Command("sleep", "30")
	if err := cmd.Start(); err != nil {
		t.Skip("cannot start a child process:", err)
	}
	defer func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()
	tree := Tree(os.Getpid())
	if !tree[os.Getpid()] {
		t.Fatal("the root process is missing from its own tree")
	}
	if !tree[cmd.Process.Pid] {
		t.Fatalf("child %d is missing from the tree of %d", cmd.Process.Pid, os.Getpid())
	}
	if tree[1] {
		t.Fatal("init must not be part of the tree")
	}
}
