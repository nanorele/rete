//go:build linux

package proc

import (
	"os"
	"strconv"
	"strings"
)

func Tree(root int) map[int]bool {
	out := map[int]bool{root: true}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return out
	}
	parents := make(map[int]int, len(entries))
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		data, err := os.ReadFile("/proc/" + e.Name() + "/stat")
		if err != nil {
			continue
		}
		s := string(data)
		end := strings.LastIndexByte(s, ')')
		if end < 0 {
			continue
		}
		fields := strings.Fields(s[end+1:])
		if len(fields) < 2 {
			continue
		}
		if ppid, err := strconv.Atoi(fields[1]); err == nil {
			parents[pid] = ppid
		}
	}
	for changed := true; changed; {
		changed = false
		for pid, ppid := range parents {
			if !out[pid] && out[ppid] {
				out[pid] = true
				changed = true
			}
		}
	}
	return out
}
