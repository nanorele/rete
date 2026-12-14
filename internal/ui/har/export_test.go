package har

import (
	"bytes"
	"errors"
	"image"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rete/pkg/har"
)

const harNoPagesDoc = `{
  "log": {"version":"1.2","entries":[
    {"request":{"method":"GET","url":"https://x/a"},"response":{"status":200,"content":{"mimeType":"text/plain"}}}
  ]}
}`

func TestLayout_ExportDirButtonNoopWithoutResources(t *testing.T) {
	rig := newRig(t, harNoPagesDoc, image.Pt(1200, 700))
	if len(rig.s.Resources) != 0 {
		t.Fatalf("precondition: doc must have no resources, got %d", len(rig.s.Resources))
	}
	rig.frames(2)
	rig.s.Banner = ""
	rig.s.ExportDirBtn.Click()
	rig.frames(3)
	if rig.s.Banner != "" {
		t.Errorf("Export → Folder with no resources must stay a no-op, banner=%q", rig.s.Banner)
	}
}

func TestExportMsg_Table(t *testing.T) {
	cases := []struct {
		written, total int
		dest, want     string
	}{
		{3, 3, "/out", "Exported 3 files to /out"},
		{0, 0, "/out", "Exported 0 files to /out"},
		{1, 3, "/out", "Exported 1 of 3 files to /out (2 skipped)"},
	}
	for _, c := range cases {
		if got := exportMsg(c.written, c.total, c.dest); got != c.want {
			t.Errorf("exportMsg(%d,%d,%q) = %q, want %q", c.written, c.total, c.dest, got, c.want)
		}
	}
}

func waitDrain(t *testing.T, st *Section) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if st.DrainLoads() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("no load result arrived within the deadline")
}

func TestBrowse_Variants(t *testing.T) {
	t.Run("nil-chooser", func(t *testing.T) {
		rig := newRig(t, "", image.Pt(800, 600))
		rig.s.host = rig.host
		rig.host.ChooseHAR = nil
		rig.s.browse()
		if rig.s.DrainLoads() {
			t.Error("a nil chooser must not queue anything")
		}
	})

	t.Run("cancelled", func(t *testing.T) {
		rig := newRig(t, "", image.Pt(800, 600))
		rig.s.host = rig.host
		rig.host.ChooseHAR = func() (io.ReadCloser, error) { return nil, nil }
		rig.s.browse()
		time.Sleep(50 * time.Millisecond)
		if rig.s.DrainLoads() {
			t.Error("a cancelled chooser must not queue anything")
		}
	})

	t.Run("error", func(t *testing.T) {
		rig := newRig(t, "", image.Pt(800, 600))
		rig.s.host = rig.host
		rig.host.ChooseHAR = func() (io.ReadCloser, error) { return nil, errors.New("nope") }
		rig.s.browse()
		waitDrain(t, rig.s)
		if !rig.s.BannerErr || !strings.Contains(rig.s.Banner, "nope") {
			t.Errorf("banner = %q err=%v", rig.s.Banner, rig.s.BannerErr)
		}
	})

	t.Run("success", func(t *testing.T) {
		rig := newRig(t, "", image.Pt(800, 600))
		rig.s.host = rig.host
		rig.host.ChooseHAR = func() (io.ReadCloser, error) {
			return io.NopCloser(strings.NewReader(harBigDoc)), nil
		}
		rig.s.browse()
		waitDrain(t, rig.s)
		if rig.s.Doc == nil || len(rig.s.Doc.Entries) != 5 {
			t.Fatalf("browse did not load the document: %q", rig.s.Banner)
		}
	})
}

type memWriteCloser struct {
	bytes.Buffer
	closeErr error
	closed   bool
}

func (m *memWriteCloser) Close() error { m.closed = true; return m.closeErr }

func TestExportZip_Variants(t *testing.T) {
	t.Run("no-resources", func(t *testing.T) {
		rig := newRig(t, harNoPagesDoc, image.Pt(800, 600))
		rig.s.host = rig.host
		called := false
		rig.host.CreateFile = func(string) (io.WriteCloser, error) { called = true; return nil, nil }
		rig.s.exportZip()
		time.Sleep(30 * time.Millisecond)
		if called {
			t.Error("export must not run without resources")
		}
	})

	t.Run("nil-creator", func(t *testing.T) {
		rig := newRig(t, harBigDoc, image.Pt(800, 600))
		rig.s.host = rig.host
		rig.host.CreateFile = nil
		rig.s.exportZip()
		time.Sleep(30 * time.Millisecond)
		if rig.s.Banner != "" && strings.Contains(rig.s.Banner, "Export") {
			t.Errorf("nil creator must be a no-op, banner=%q", rig.s.Banner)
		}
	})

	t.Run("create-error", func(t *testing.T) {
		rig := newRig(t, harBigDoc, image.Pt(800, 600))
		rig.s.host = rig.host
		rig.host.CreateFile = func(string) (io.WriteCloser, error) { return nil, errors.New("disk full") }
		rig.s.exportZip()
		waitBanner(t, rig.s, "disk full")
		if !rig.s.BannerErr {
			t.Error("create error must set BannerErr")
		}
	})

	t.Run("cancelled", func(t *testing.T) {
		rig := newRig(t, harBigDoc, image.Pt(800, 600))
		rig.s.host = rig.host
		rig.host.CreateFile = func(string) (io.WriteCloser, error) { return nil, nil }
		rig.s.exportZip()
		time.Sleep(30 * time.Millisecond)
		if strings.Contains(rig.s.Banner, "Export failed") {
			t.Errorf("cancel must not report a failure, banner=%q", rig.s.Banner)
		}
	})

	t.Run("close-error", func(t *testing.T) {
		rig := newRig(t, harBigDoc, image.Pt(800, 600))
		rig.s.host = rig.host
		rig.host.CreateFile = func(string) (io.WriteCloser, error) {
			return &memWriteCloser{closeErr: errors.New("fsync failed")}, nil
		}
		rig.s.exportZip()
		waitBanner(t, rig.s, "fsync failed")
	})

	t.Run("success", func(t *testing.T) {
		rig := newRig(t, harBigDoc, image.Pt(800, 600))
		rig.s.host = rig.host
		var sink *memWriteCloser
		var name string
		rig.host.CreateFile = func(n string) (io.WriteCloser, error) {
			name = n
			sink = &memWriteCloser{}
			return sink, nil
		}
		rig.s.exportZip()
		waitBanner(t, rig.s, "Exported")
		if rig.s.BannerErr {
			t.Errorf("success must not set BannerErr: %q", rig.s.Banner)
		}
		if name != "capture.zip" {
			t.Errorf("suggested name = %q, want capture.zip", name)
		}
		if sink == nil || !sink.closed || sink.Len() == 0 {
			t.Error("zip writer must be written to and closed")
		}
		if !bytes.HasPrefix(sink.Bytes(), []byte("PK")) {
			t.Errorf("output is not a zip archive: %x", sink.Bytes()[:4])
		}
	})
}

func waitBanner(t *testing.T, st *Section, substr string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		st.DrainLoads()
		if strings.Contains(st.Banner, substr) {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("banner never contained %q (got %q)", substr, st.Banner)
}

func TestExportDir_NoResourcesIsNoop(t *testing.T) {
	rig := newRig(t, harNoPagesDoc, image.Pt(800, 600))
	rig.s.host = rig.host
	if len(rig.s.Resources) != 0 {
		t.Fatalf("precondition: doc must have no resources, got %d", len(rig.s.Resources))
	}
	rig.s.Banner = ""
	rig.s.exportDir()
	time.Sleep(30 * time.Millisecond)
	if rig.s.Banner != "" {
		t.Errorf("no-resource export must not set a banner, got %q", rig.s.Banner)
	}
}

func TestHarExportName(t *testing.T) {
	cases := map[string]string{
		"capture.har": "capture.zip",
		"a.b.har":     "a.b.zip",
		"noext":       "noext.zip",
		"":            "har-export.zip",
	}
	for in, want := range cases {
		if got := exportName(in); got != want {
			t.Errorf("exportName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestExportDirBannerReportsCause(t *testing.T) {
	cause := errors.New("access is denied")
	msg, isErr := exportDirBanner(0, 4, "/stub/out", cause)
	if msg != "Export failed: access is denied" || !isErr {
		t.Errorf("nothing written: banner = %q, err flag %v", msg, isErr)
	}
	msg, isErr = exportDirBanner(3, 4, "/stub/out", cause)
	if msg != "Exported 3 of 4 files to /stub/out (1 skipped), first error: access is denied" || !isErr {
		t.Errorf("partial export: banner = %q, err flag %v", msg, isErr)
	}
	msg, isErr = exportDirBanner(4, 4, "/stub/out", nil)
	if msg != "Exported 4 files to /stub/out" || isErr {
		t.Errorf("clean export: banner = %q, err flag %v", msg, isErr)
	}
	msg, isErr = exportDirBanner(2, 4, "/stub/out", nil)
	if msg != "Exported 2 of 4 files to /stub/out (2 skipped)" || !isErr {
		t.Errorf("skipped without error: banner = %q, err flag %v", msg, isErr)
	}
}

func TestWriteDirOSFailureReachesTheBanner(t *testing.T) {
	rig := newRig(t, harBigDoc, image.Pt(800, 600))
	if len(rig.s.Resources) == 0 {
		t.Fatal("precondition: the sample must have resources")
	}
	blocker := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	n, err := har.WriteDirOS(blocker, rig.s.Resources)
	msg, isErr := exportDirBanner(n, len(rig.s.Resources), blocker, err)
	if n != 0 || !isErr || !strings.HasPrefix(msg, "Export failed: ") {
		t.Errorf("export into a path that is a file: n=%d banner=%q err flag %v", n, msg, isErr)
	}
}
