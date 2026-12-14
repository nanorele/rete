//go:build windows

package proc

import (
	"os"
	"testing"
)

func TestTreeSkipsStaleParent(t *testing.T) {
	parents := map[int]int{100: 4, 200: 100, 300: 100, 400: 300, 500: 200, 600: 100}
	born := map[int]int64{100: 1000, 200: 900, 300: 1000, 400: 1100, 500: 950}
	tree := descend(100, parents, func(pid int) (int64, bool) {
		at, ok := born[pid]
		return at, ok
	})
	for _, pid := range []int{100, 300, 400} {
		if !tree[pid] {
			t.Errorf("process %d is missing from the tree", pid)
		}
	}
	if tree[200] {
		t.Error("a process born before the root is taken for its child because its dead parent had the same id")
	}
	if tree[500] {
		t.Error("the child of a stale process is in the tree")
	}
	if tree[600] {
		t.Error("a process whose start time is unknown is in the tree")
	}
}

func TestTreeIncludesARunningChild(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	child := startHelper(t, self, nil)
	tree := Tree(os.Getpid())
	if !tree[os.Getpid()] || !tree[child.Pid] {
		t.Fatalf("the tree of this process misses itself or its child %d: %v", child.Pid, tree)
	}
}
