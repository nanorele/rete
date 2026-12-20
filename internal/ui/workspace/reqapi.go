package workspace

import (
	"errors"
	"slices"
	"strings"

	"rete/internal/ui/widgets"

	"github.com/nanorele/gio/widget/material"
)

var ErrExampleRange = errors.New("example index out of range")

type ResponseInfo struct {
	ContentType string
	Size        int64
	Binary      bool
	JSON        bool
	Timings     Timings
}

func ResolveTemplate(input string, env map[string]string) (string, []string) {
	out := processTemplate(input, env)
	var missing []string
	for i := 0; i < len(out); {
		start, end, ok := widgets.FindVar(out, i)
		if !ok {
			break
		}
		if k := strings.TrimSpace(out[start+2 : end-2]); !slices.Contains(missing, k) {
			missing = append(missing, k)
		}
		i = end
	}
	return out, missing
}

func (t *RequestTab) ShowExample(th *material.Theme, i int) error {
	if i < -1 || i >= len(t.Examples) {
		return ErrExampleRange
	}
	t.applyExample(th, i)
	return nil
}

func (t *RequestTab) Response() ResponseInfo {
	return ResponseInfo{
		ContentType: t.respContentType,
		Size:        t.respSize,
		Binary:      t.respBinary,
		JSON:        t.respIsJSON,
		Timings:     t.LastTimings,
	}
}
