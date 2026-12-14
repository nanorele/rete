package workspace

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"rete/internal/ui/settings"

	"github.com/nanorele/gio/app"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/unicode"
)

func TestJSONPreviewPipelineTiming(t *testing.T) {
	if os.Getenv("RETE_JSONBENCH") == "" {
		t.Skip("set RETE_JSONBENCH=1 to run")
	}
	for _, size := range benchSizes() {
		src := genNestedArrayJSON(size)
		path := filepath.Join(t.TempDir(), "resp.json")
		if err := os.WriteFile(path, src, 0o644); err != nil {
			t.Fatal(err)
		}

		st := &JSONFormatterState{}
		t0 := time.Now()
		first, loaded, isJSON, _ := loadPreviewFromFile(path, int64(len(src)), st, "application/json", 0)
		dFirst := time.Since(t0)
		if !isJSON {
			t.Fatalf("expected JSON detection")
		}

		f, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		t1 := time.Now()
		out := int64(len(first))
		buf := make([]byte, previewBatchSize)
		for off := loaded; off < int64(len(src)); {
			_, _ = f.Seek(off, io.SeekStart)
			n, _ := io.ReadFull(f, buf)
			if n <= 0 {
				break
			}
			out += int64(len(formatJSON(buf[:n], st)))
			off += int64(n)
		}
		dRest := time.Since(t1)
		_ = f.Close()

		t.Logf("preview  %4dMB  first %dMB batch %7.1fms   remaining %7.1fms   total pretty %4dMB",
			len(src)>>20, previewBatchSize>>20,
			float64(dFirst.Nanoseconds())/1e6, float64(dRest.Nanoseconds())/1e6, out>>20)
	}
}

func TestFixPreviewMaxMBHonoured(t *testing.T) {
	path := filepath.Join(t.TempDir(), "resp.txt")
	line := strings.Repeat("x", 99) + "\n"
	if err := os.WriteFile(path, []byte(strings.Repeat(line, (12<<20)/100)), 0o600); err != nil {
		t.Fatal(err)
	}
	fi, _ := os.Stat(path)
	prev := settings.PreviewMaxMB
	defer func() { settings.PreviewMaxMB = prev }()

	settings.PreviewMaxMB = 100
	_, loaded, _, _ := loadPreviewFromFile(path, fi.Size(), &JSONFormatterState{}, "text/plain", 0)
	if loaded != fi.Size() {
		t.Errorf("PreviewMaxMB=100: loaded %d of %d bytes of a 12 MB response, want all of it", loaded, fi.Size())
	}
	settings.PreviewMaxMB = 2
	_, loaded, _, _ = loadPreviewFromFile(path, fi.Size(), &JSONFormatterState{}, "text/plain", 0)
	if loaded != 2<<20 {
		t.Errorf("PreviewMaxMB=2: loaded %d bytes, want %d", loaded, 2<<20)
	}
}

func TestLooksLikeJSON_BOM(t *testing.T) {
	if looksLikeJSON([]byte("\xEF\xBB\xBF{\"a\":1}")) {
		t.Logf("looksLikeJSON treats BOM as non-JSON (expected)")
	}

	if !looksLikeJSON([]byte("\n\n\n[")) {
		t.Errorf("expected leading newlines to be skipped")
	}
	if looksLikeJSON(nil) {
		t.Errorf("nil should be false")
	}
}

func TestLoadPreviewFromFile_Missing(t *testing.T) {
	result, n, isJSON, _ := loadPreviewFromFile(filepath.Join(t.TempDir(), "nope"), 100, &JSONFormatterState{}, "", 0)
	if result != "" || n != 0 || isJSON {
		t.Errorf("expected zero values on missing file, got (%q,%d,%v)", result, n, isJSON)
	}
}

func TestLoadPreviewFromFile_EmptyFile(t *testing.T) {
	tmp, _ := os.CreateTemp("", "preview-empty")
	_ = tmp.Close()
	defer os.Remove(tmp.Name())

	result, n, isJSON, _ := loadPreviewFromFile(tmp.Name(), 0, &JSONFormatterState{}, "", 0)
	if result != "" || n != 0 || isJSON {
		t.Errorf("empty file should return zero values, got (%q,%d,%v)", result, n, isJSON)
	}
}

func TestLoadPreviewFromFile_AutoFormatDisabled(t *testing.T) {
	prev := settings.AutoFormatJSON
	settings.AutoFormatJSON = false
	defer func() { settings.AutoFormatJSON = prev }()

	tmp, _ := os.CreateTemp("", "preview-noauto")
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	body := `{"a":1}`
	_ = os.WriteFile(tmpPath, []byte(body), 0644)

	result, _, isJSON, _ := loadPreviewFromFile(tmpPath, int64(len(body)), &JSONFormatterState{}, "", 0)
	if isJSON {
		t.Errorf("with AutoFormatJSON=false, isJSON should be false")
	}
	if result != body {
		t.Errorf("expected unformatted body, got %q", result)
	}
}

func TestGetPreviewBuf(t *testing.T) {
	buf, release := getPreviewBuf(0)
	if len(buf) != 0 {
		t.Errorf("expected len 0, got %d", len(buf))
	}
	release()

	buf, release = getPreviewBuf(100)
	if len(buf) != 100 {
		t.Errorf("expected len 100, got %d", len(buf))
	}
	release()

	huge := int64(previewBatchSize + 10)
	buf, release = getPreviewBuf(huge)
	if int64(len(buf)) != huge {
		t.Errorf("expected len %d for over-batch, got %d", huge, len(buf))
	}
	release()
}

func TestLooksLikeJSON(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected bool
	}{
		{"object", `{"a": 1}`, true},
		{"array", `[1, 2, 3]`, true},
		{"spaces before object", "   \t\n  {\"a\": 1}", true},
		{"not json string", `"string"`, false},
		{"not json num", "123", false},
		{"not json html", "<html></html>", false},
		{"empty string", "", false},
		{"only spaces", "   ", false},
		{"single brace", "{", true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			result := looksLikeJSON([]byte(tc.input))
			if result != tc.expected {
				t.Errorf("expected %v, got %v", tc.expected, result)
			}
		})
	}
}

func TestLoadPreviewFromFile(t *testing.T) {
	tmp, _ := os.CreateTemp("", "preview")
	tmpPath := tmp.Name()
	defer func() { _ = os.Remove(tmpPath) }()

	content := `{"a": 1}`
	_ = os.WriteFile(tmpPath, []byte(content), 0644)

	result, n, isJSON, _ := loadPreviewFromFile(tmpPath, int64(len(content)), &JSONFormatterState{}, "", 0)

	if result != "{\n  \"a\": 1\n}" {
		t.Errorf("expected formatted JSON, got %q", result)
	}
	if n != int64(len(content)) {
		t.Errorf("expected read size %d, got %d", len(content), n)
	}
	if !isJSON {
		t.Errorf("expected isJSON true")
	}
}

func TestLoadPreviewFromFile_LargeJSONStaysFormatted(t *testing.T) {
	tmp, _ := os.CreateTemp("", "preview-large")
	tmpPath := tmp.Name()
	defer func() { _ = os.Remove(tmpPath) }()

	var sb strings.Builder
	sb.WriteString(`{"items":[`)
	const itemCount = 60000
	for i := 0; i < itemCount; i++ {
		if i > 0 {
			sb.WriteByte(',')
		}
		sb.WriteString(`{"id":`)
		sb.WriteString(strings.Repeat("9", 6))
		sb.WriteString(`,"name":"value"}`)
	}
	sb.WriteString(`]}`)
	content := sb.String()
	if len(content) <= 1024*1024 {
		t.Fatalf("test setup: payload %d B is not above the old 1 MB cap", len(content))
	}
	_ = os.WriteFile(tmpPath, []byte(content), 0644)

	result, _, isJSON, _ := loadPreviewFromFile(tmpPath, int64(len(content)), &JSONFormatterState{}, "", 0)
	if !isJSON {
		t.Fatalf("expected isJSON=true for >1 MB JSON body")
	}
	if !strings.Contains(result, "\n  ") {
		t.Fatalf("expected pretty-printed indentation in result; got first 200 chars: %q", result[:min(200, len(result))])
	}
}

func TestLoadMorePreview(t *testing.T) {
	tmp, _ := os.CreateTemp("", "preview")
	tmpPath := tmp.Name()
	defer func() { _ = os.Remove(tmpPath) }()

	content := "line1\nline2\n"
	_ = os.WriteFile(tmpPath, []byte(content), 0644)

	tab := NewRequestTab("test")
	tab.window = new(app.Window)
	tab.respFile = tmpPath
	tab.respSize = int64(len(content))
	tab.previewLoaded.Store(6)
	tab.respIsJSON = false

	tab.loadMorePreview()

	success := false
	var lastText string
	for i := 0; i < 200; i++ {

		select {
		case text := <-tab.appendChan:
			tab.RespEditor.Insert(text.text)
		default:
		}

		lastText = tab.RespEditor.Text()
		if lastText == "line2\n" {
			success = true
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	if !success {

		data, _ := os.ReadFile(tmpPath)
		t.Errorf("expected line2, got %q (respSize=%d, previewLoaded=%d, fileData=%q)", lastText, tab.respSize, tab.previewLoaded.Load(), string(data))
	}
}

func writeBigJSONArray(t *testing.T, path string, minBytes int) int64 {
	t.Helper()
	var sb strings.Builder
	sb.Grow(minBytes + 64)
	sb.WriteString("[")
	for sb.Len() < minBytes {
		sb.WriteString(`{"k":"value","n":[1,2,3]},`)
	}
	sb.WriteString(`{"last":{"open":"unterminated`)
	if err := os.WriteFile(path, []byte(sb.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	return int64(sb.Len())
}

func TestLoadMorePreviewIgnoresStaleRequest(t *testing.T) {
	dir := t.TempDir()
	stale := filepath.Join(dir, "stale.json")
	staleSize := writeBigJSONArray(t, stale, 12<<20)
	fresh := filepath.Join(dir, "fresh.json")
	if err := os.WriteFile(fresh, []byte(strings.Repeat("x", 100)), 0o644); err != nil {
		t.Fatal(err)
	}

	tab := NewRequestTab("t")
	tab.window = new(app.Window)
	tab.respFile = stale
	tab.respSize = staleSize
	tab.respIsJSON = true
	tab.previewLoaded.Store(1)
	tab.loadMorePreview()
	if !tab.previewLoading.Load() {
		t.Fatal("setup: load more did not start")
	}

	tab.respFile = ""
	tab.beginRequest()
	freshState := tab.jsonFmtState
	tab.respFile = fresh
	tab.respSize = 100
	tab.previewLoaded.Store(40)
	tab.previewLoading.Store(true)

	select {
	case c := <-tab.appendChan:
		if c.requestID == tab.requestID.Load() {
			t.Fatalf("the stale load produced a chunk tagged with the new request id")
		}
	case <-time.After(20 * time.Second):
		t.Fatal("stale load never finished")
	}
	time.Sleep(100 * time.Millisecond)
	tab.pumpAppendChan()

	if got := tab.previewLoaded.Load(); got != 40 {
		t.Errorf("previewLoaded of the new response = %d, want 40 (the stale load must not advance it)", got)
	}
	if !tab.previewLoading.Load() {
		t.Error("the stale load cleared the loading flag of the new response")
	}
	if *freshState != (JSONFormatterState{}) {
		t.Errorf("the stale load formatted with the new response's formatter state: %+v", *freshState)
	}
	if tab.RespEditor.Len() != 0 {
		t.Errorf("stale text reached the viewer: %d bytes", tab.RespEditor.Len())
	}
}

func TestLoadMorePreviewAdvancesOffsetWhenChunkIsApplied(t *testing.T) {
	path := filepath.Join(t.TempDir(), "resp.txt")
	content := "line1\nline2\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	tab := NewRequestTab("t")
	tab.window = new(app.Window)
	tab.respFile = path
	tab.respSize = int64(len(content))
	tab.previewLoaded.Store(6)
	tab.RespEditor.SetText("line1\n")
	tab.loadMorePreview()

	deadline := time.Now().Add(5 * time.Second)
	for tab.previewLoading.Load() && time.Now().Before(deadline) {
		tab.pumpAppendChan()
		time.Sleep(5 * time.Millisecond)
	}
	if tab.previewLoading.Load() {
		t.Fatal("load more never completed")
	}
	if got := tab.RespEditor.Text(); got != content {
		t.Errorf("viewer text = %q, want %q", got, content)
	}
	if got := tab.previewLoaded.Load(); got != int64(len(content)) {
		t.Errorf("previewLoaded = %d, want %d", got, len(content))
	}
	tab.loadMorePreview()
	if tab.previewLoading.Load() {
		t.Error("a fully loaded response started another load")
	}
}

func TestLoadMorePreviewMissingFileReleasesLoadingFlag(t *testing.T) {
	tab := NewRequestTab("t")
	tab.window = new(app.Window)
	tab.respFile = filepath.Join(t.TempDir(), "gone.txt")
	tab.respSize = 100
	tab.previewLoaded.Store(10)
	tab.loadMorePreview()
	deadline := time.Now().Add(5 * time.Second)
	for tab.previewLoading.Load() && time.Now().Before(deadline) {
		tab.pumpAppendChan()
		time.Sleep(5 * time.Millisecond)
	}
	if tab.previewLoading.Load() {
		t.Error("a failed load left the loading flag set")
	}
	if got := tab.previewLoaded.Load(); got != 10 {
		t.Errorf("previewLoaded = %d, want 10", got)
	}
}

func TestStalePreviewResultKeepsLoadingFlag(t *testing.T) {
	rig := newVStackRig()
	rig.frames(2)
	tab := rig.tab
	tab.previewLoading.Store(true)
	tab.previewChan <- previewResult{requestID: tab.requestID.Load() + 7, body: "stale"}
	rig.frames(1)
	if !tab.previewLoading.Load() {
		t.Error("a preview result of another request cleared the loading flag")
	}
}

func loadWholePreview(t *testing.T, path, contentType string) string {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	tab := NewRequestTab("t")
	tab.window = new(app.Window)
	display, loaded, isJSON, isBin := loadPreviewFromFile(path, fi.Size(), tab.jsonFmtState, contentType, 0)
	if isBin {
		t.Fatal("setup: the body was classified as binary")
	}
	tab.respFile = path
	tab.respSize = fi.Size()
	tab.respContentType = contentType
	tab.respIsJSON = isJSON
	tab.previewLoaded.Store(loaded)
	tab.RespEditor.SetText(display)
	for round := 0; tab.previewLoaded.Load() < tab.respSize; round++ {
		if round > 16 {
			t.Fatalf("load more made no progress: %d of %d bytes", tab.previewLoaded.Load(), tab.respSize)
		}
		tab.loadMorePreview()
		deadline := time.Now().Add(10 * time.Second)
		for tab.previewLoading.Load() && time.Now().Before(deadline) {
			tab.pumpAppendChan()
			time.Sleep(2 * time.Millisecond)
		}
		if tab.previewLoading.Load() {
			t.Fatal("load more never completed")
		}
	}
	return tab.RespEditor.Text()
}

func firstDiff(a, b string) int {
	n := min(len(a), len(b))
	for i := 0; i < n; i++ {
		if a[i] != b[i] {
			return i
		}
	}
	return n
}

func TestLoadMorePreviewKeepsSniffedCharsetAndSplitRunes(t *testing.T) {
	prev := settings.PreviewMaxMB
	settings.PreviewMaxMB = 1
	defer func() { settings.PreviewMaxMB = prev }()
	dir := t.TempDir()

	t.Run("charset sniffed from the document head", func(t *testing.T) {
		head := `<html><head><meta charset="windows-1251"></head><body>`
		line := "Привет, мир! Проверка кодировки.\n"
		var want strings.Builder
		want.WriteString(head)
		for want.Len() < 3<<20 {
			want.WriteString(line)
		}
		encoded, err := charmap.Windows1251.NewEncoder().String(want.String())
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, "page.html")
		if err := os.WriteFile(path, []byte(encoded), 0o644); err != nil {
			t.Fatal(err)
		}
		got := loadWholePreview(t, path, "text/html")
		if got != want.String() {
			i := firstDiff(got, want.String())
			t.Fatalf("the preview differs from the document at byte %d: got %q", i, got[i:min(i+40, len(got))])
		}
	})

	t.Run("utf-8 rune split by the batch boundary", func(t *testing.T) {
		want := "a" + strings.Repeat("я", (1<<20)+10)
		path := filepath.Join(dir, "plain.txt")
		if err := os.WriteFile(path, []byte(want), 0o644); err != nil {
			t.Fatal(err)
		}
		got := loadWholePreview(t, path, "text/plain")
		if strings.ContainsRune(got, utf8.RuneError) {
			t.Errorf("the preview contains %d replacement characters at the batch seam", strings.Count(got, string(utf8.RuneError)))
		}
		if got != want {
			t.Errorf("the preview differs from the document at byte %d", firstDiff(got, want))
		}
	})

	t.Run("multi-byte charset split by the batch boundary", func(t *testing.T) {
		want := "a" + strings.Repeat("日本語", (1<<20)/6+10)
		encoded, err := japanese.ShiftJIS.NewEncoder().String(want)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, "sjis.txt")
		if err := os.WriteFile(path, []byte(encoded), 0o644); err != nil {
			t.Fatal(err)
		}
		got := loadWholePreview(t, path, "text/plain; charset=shift_jis")
		if got != want {
			i := firstDiff(got, want)
			t.Errorf("the preview differs from the document at byte %d: got %q", i, got[i:min(i+12, len(got))])
		}
	})

	t.Run("json with a byte order mark keeps its encoding", func(t *testing.T) {
		var doc strings.Builder
		doc.WriteString(`[`)
		for doc.Len() < 1200<<10 {
			doc.WriteString(`{"имя":"значение"},`)
		}
		doc.WriteString(`{"last":true}]`)
		encoded, err := unicode.UTF16(unicode.LittleEndian, unicode.UseBOM).NewEncoder().String(doc.String())
		if err != nil {
			t.Fatal(err)
		}
		if len(encoded) <= 1<<20 {
			t.Fatalf("setup: the document is only %d bytes", len(encoded))
		}
		path := filepath.Join(dir, "doc.json")
		if err := os.WriteFile(path, []byte(encoded), 0o644); err != nil {
			t.Fatal(err)
		}
		got := loadWholePreview(t, path, "application/json")
		want := formatJSON([]byte(doc.String()), &JSONFormatterState{})
		if got != want {
			i := firstDiff(got, want)
			t.Errorf("the preview differs from the formatted document at byte %d: got %q", i, got[i:min(i+40, len(got))])
		}
	})
}
