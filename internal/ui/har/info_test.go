package har

import (
	"image"
	"testing"
)

func TestInfoRows_AllSections(t *testing.T) {
	rig := newRig(t, harBigDoc, image.Pt(800, 600))
	rows := infoRows(rig.s.Doc.Summary())

	headers := map[string]bool{}
	kv := map[string]string{}
	for _, r := range rows {
		if r.header {
			headers[r.key] = true
		} else {
			kv[r.key] = r.val
		}
	}
	for _, h := range []string{"Archive", "Methods", "Status codes", "Content types"} {
		if !headers[h] {
			t.Errorf("missing header section %q", h)
		}
	}
	if kv["HAR version"] != "1.2" {
		t.Errorf("HAR version = %q", kv["HAR version"])
	}
	if kv["Creator"] != "Chrome 125" {
		t.Errorf("Creator = %q, want \"Chrome 125\"", kv["Creator"])
	}
	if kv["Pages"] != "2" {
		t.Errorf("Pages = %q, want 2", kv["Pages"])
	}
	if kv["Requests"] != "5" {
		t.Errorf("Requests = %q, want 5", kv["Requests"])
	}
}

func TestInfoRows_MinimalArchive(t *testing.T) {
	rig := newRig(t, `{"log":{"version":"1.2","entries":[],"pages":[]}}`, image.Pt(800, 600))
	rows := infoRows(rig.s.Doc.Summary())
	kv := map[string]string{}
	for _, r := range rows {
		if r.header {
			if r.key != "Archive" {
				t.Errorf("an archive with no entries must not emit the %q section", r.key)
			}
			continue
		}
		kv[r.key] = r.val
	}
	if kv["Creator"] != "—" || kv["Browser"] != "—" {
		t.Errorf("missing creator/browser must render as a dash: %q / %q", kv["Creator"], kv["Browser"])
	}
	if kv["First request"] != "—" || kv["Last request"] != "—" {
		t.Errorf("missing timestamps must render as a dash: %q / %q", kv["First request"], kv["Last request"])
	}
	if kv["Requests"] != "0" || kv["Files with body"] != "0" {
		t.Errorf("counts = %q / %q, want 0 / 0", kv["Requests"], kv["Files with body"])
	}
}

func TestHarInfoRows_HasHeadersAndStats(t *testing.T) {
	st := &Section{}
	st.Ensure()
	st.ApplyLoad([]byte(harTestDoc), "x.har", nil)
	rows := infoRows(st.Doc.Summary())

	var headers, kvs int
	found := map[string]bool{}
	for _, r := range rows {
		if r.header {
			headers++
			found[r.key] = true
		} else {
			kvs++
		}
	}
	if !found["Archive"] || !found["Methods"] || !found["Status codes"] {
		t.Errorf("missing expected header sections: %+v", found)
	}
	if kvs == 0 {
		t.Error("expected key/value rows")
	}
}

func TestInfoRows_CachedAndInvalidated(t *testing.T) {
	st := &Section{}
	st.Ensure()
	st.ApplyLoad([]byte(harTestDoc), "x.har", nil)
	if st.infoCached {
		t.Error("infoCached must be false until the Info view is first rendered")
	}
	if !st.infoCached {
		st.infoRows = infoRows(st.Doc.Summary())
		st.infoCached = true
	}
	first := st.infoRows
	if len(first) == 0 {
		t.Fatal("infoRows empty after build")
	}
	st.ApplyLoad([]byte(harTestDoc), "y.har", nil)
	if st.infoCached || st.infoRows != nil {
		t.Error("reload must reset the info cache")
	}
	st.clear()
	if st.infoCached || st.infoRows != nil {
		t.Error("clear must reset the info cache")
	}
}

func TestJoinNameVersionAndOrDash(t *testing.T) {
	if got := joinNameVersion("Firefox", "126"); got != "Firefox 126" {
		t.Errorf("join = %q", got)
	}
	if got := joinNameVersion("Firefox", ""); got != "Firefox" {
		t.Errorf("join no version = %q", got)
	}
	if got := joinNameVersion("", ""); got != "—" {
		t.Errorf("join empty = %q", got)
	}
	if got := orDash("  "); got != "—" {
		t.Errorf("orDash blank = %q", got)
	}
	if got := orDash("x"); got != "x" {
		t.Errorf("orDash = %q", got)
	}
}
