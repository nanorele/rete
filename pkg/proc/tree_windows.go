//go:build windows

package proc

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

func Tree(root int) map[int]bool {
	out := map[int]bool{root: true}
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return out
	}
	defer func() { _ = windows.CloseHandle(snap) }()
	parents := make(map[int]int)
	var pe windows.ProcessEntry32
	pe.Size = uint32(unsafe.Sizeof(pe))
	for err = windows.Process32First(snap, &pe); err == nil; err = windows.Process32Next(snap, &pe) {
		parents[int(pe.ProcessID)] = int(pe.ParentProcessID)
	}
	return descend(root, parents, bornAt)
}

func bornAt(pid int) (int64, bool) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return 0, false
	}
	defer func() { _ = windows.CloseHandle(h) }()
	var created, exited, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(h, &created, &exited, &kernel, &user); err != nil {
		return 0, false
	}
	return created.Nanoseconds(), true
}

func descend(root int, parents map[int]int, born func(pid int) (int64, bool)) map[int]bool {
	out := map[int]bool{root: true}
	type birth struct {
		at    int64
		known bool
	}
	births := make(map[int]birth)
	when := func(pid int) birth {
		b, ok := births[pid]
		if !ok {
			b.at, b.known = born(pid)
			births[pid] = b
		}
		return b
	}
	for changed := true; changed; {
		changed = false
		for pid, ppid := range parents {
			if out[pid] || !out[ppid] || pid == ppid {
				continue
			}
			child, parent := when(pid), when(ppid)
			if !child.known || !parent.known || child.at < parent.at {
				continue
			}
			out[pid] = true
			changed = true
		}
	}
	return out
}
