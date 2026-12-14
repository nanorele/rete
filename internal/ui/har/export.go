package har

import (
	"errors"
	"io"
	"strconv"
	"strings"

	"rete/pkg/folderpick"
	"rete/pkg/har"

	"github.com/nanorele/gio-x/explorer"
	"github.com/nanorele/gio/app"
)

func dialogCancelled(err error) bool {
	return errors.Is(err, explorer.ErrUserDecline)
}

func (s *Section) dialogBusy() bool {
	return s.dialogOpen.Load()
}

func (s *Section) beginDialog() bool {
	return s.dialogOpen.CompareAndSwap(false, true)
}

func (s *Section) endDialog(win *app.Window) {
	s.dialogOpen.Store(false)
	if win != nil {
		win.Invalidate()
	}
}

func (s *Section) browse() {
	choose := s.host.ChooseHAR
	if choose == nil || !s.beginDialog() {
		return
	}
	s.ensureLoaded()
	win := s.host.Window
	go func() {
		defer s.endDialog(win)
		rc, err := choose()
		if err != nil || rc == nil {
			if err != nil && !dialogCancelled(err) {
				s.queueLoad(nil, "", err)
			}
			return
		}
		defer func() { _ = rc.Close() }()
		name := ""
		if f, ok := rc.(interface{ Name() string }); ok {
			name = baseName(f.Name())
		}
		data, rerr := io.ReadAll(rc)
		s.queuePrepared(data, name, rerr)
	}()
}

func (s *Section) exportZip() {
	create := s.host.CreateFile
	if create == nil || len(s.Resources) == 0 || !s.beginDialog() {
		return
	}
	resources := s.Resources
	suggested := exportName(s.Source)
	s.ensureLoaded()
	win := s.host.Window
	go func() {
		defer s.endDialog(win)
		w, err := create(suggested)
		if err != nil || w == nil {
			if err != nil && !dialogCancelled(err) {
				s.setBanner("Export failed: "+err.Error(), true)
			}
			return
		}
		n, werr := har.WriteZip(w, resources)
		cerr := w.Close()
		switch {
		case werr != nil:
			s.setBanner("Export failed: "+werr.Error(), true)
		case cerr != nil:
			s.setBanner("Export failed: "+cerr.Error(), true)
		default:
			s.setBanner(exportMsg(n, len(resources), suggested), false)
		}
	}()
}

func (s *Section) exportDir() {
	if len(s.Resources) == 0 || !s.beginDialog() {
		return
	}
	resources := s.Resources
	s.ensureLoaded()
	win := s.host.Window
	go func() {
		defer s.endDialog(win)
		if !folderpick.Supported() {
			s.setBanner("Export failed: no folder picker is available on this system", true)
			return
		}
		dir, ok := folderpick.PickFolderDialog("Export HAR resources to folder")
		if !ok {
			return
		}
		n, err := har.WriteDirOS(dir, resources)
		s.setBanner(exportDirBanner(n, len(resources), dir, err))
	}()
}

func exportDirBanner(written, total int, dest string, err error) (string, bool) {
	switch {
	case err != nil && written == 0:
		return "Export failed: " + err.Error(), true
	case err != nil:
		return exportMsg(written, total, dest) + ", first error: " + err.Error(), true
	}
	return exportMsg(written, total, dest), written < total
}

func exportMsg(written, total int, dest string) string {
	if written < total {
		return "Exported " + strconv.Itoa(written) + " of " + strconv.Itoa(total) +
			" files to " + dest + " (" + strconv.Itoa(total-written) + " skipped)"
	}
	return "Exported " + strconv.Itoa(written) + " files to " + dest
}

func exportName(source string) string {
	base := source
	if base == "" {
		base = "har-export"
	}
	if i := strings.LastIndexByte(base, '.'); i > 0 {
		base = base[:i]
	}
	return base + ".zip"
}
