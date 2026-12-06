package sidebar

import (
	"fmt"
	"image"
	"testing"
	"time"
)

func TestSidebarFrameCostLargeCollection(t *testing.T) {
	rig := newSideRig(t, image.Pt(260, 800))
	*rig.host.EnvsExpanded = false
	methods := []string{"GET", "POST", "PUT", "DELETE", "PATCH"}
	for c := 0; c < 4; c++ {
		root := rig.addCollection(fmt.Sprintf("col%d", c))
		root.Expanded = false
		for i := 0; i < 5000; i++ {
			n := mkNode(fmt.Sprintf("r%d", i), false)
			n.Request = rig.addRequest(root, "seed", methods[i%len(methods)]).Request
			_ = n
		}
		root.Expanded = false
	}
	rig.rebuildVisible()
	rig.frames(3)
	const n = 200
	start := time.Now()
	for i := 0; i < n; i++ {
		rig.frame()
	}
	per := time.Since(start) / n
	t.Logf("sidebar frame with 4x5000 collapsed nodes: %v/frame", per)
}
