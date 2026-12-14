package workspace

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"context"
	"crypto/tls"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"rete/internal/model"
	"rete/internal/persist"
	"rete/internal/ui/collections"
	"rete/internal/ui/settings"
	"rete/internal/ui/widgets"

	"github.com/andybalholm/brotli"
	"github.com/klauspost/compress/zstd"
	"github.com/nanorele/gio/app"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/widget/material"
)

func TestWithHTTPScheme(t *testing.T) {
	cases := map[string]string{
		"example.com/a":         "http://example.com/a",
		"http://example.com":    "http://example.com",
		"https://example.com":   "https://example.com",
		"HTTPS://example.com":   "HTTPS://example.com",
		"ws://127.0.0.1:1/ws":   "http://127.0.0.1:1/ws",
		"wss://example.com/s":   "https://example.com/s",
		"WSS://example.com/s":   "https://example.com/s",
		"localhost:8080/ws://x": "http://localhost:8080/ws://x",
	}
	for in, want := range cases {
		if got := withHTTPScheme(in); got != want {
			t.Errorf("withHTTPScheme(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestBuildBody_URLEncoded_DisabledSkipped(t *testing.T) {
	tab := NewRequestTab("t")
	tab.BodyType = model.BodyURLEncoded
	enabled := NewURLEncodedPart("k1", "v1")
	disabled := NewURLEncodedPart("k2", "v2")
	disabled.Disabled = true
	tab.URLEncoded = []*URLEncodedPart{enabled, disabled}

	r, _, err := tab.buildBody(context.Background(), nil)
	if err != nil {
		t.Fatalf("buildBody err: %v", err)
	}
	data, _ := io.ReadAll(r)
	got := string(data)
	if !strings.Contains(got, "k1=v1") {
		t.Errorf("expected enabled part k1=v1 in %q", got)
	}
	if strings.Contains(got, "k2") {
		t.Errorf("disabled URLEncodedPart leaked into body: %q", got)
	}
}

func TestBuildBody_FormData_DisabledSkipped(t *testing.T) {
	tab := NewRequestTab("t")
	tab.BodyType = model.BodyFormData
	enabled := NewFormPart("kept", "yes", model.FormPartText, "", 0)
	disabled := NewFormPart("dropped", "no", model.FormPartText, "", 0)
	disabled.Disabled = true
	tab.FormParts = []*FormDataPart{enabled, disabled}

	r, _, err := tab.buildBody(context.Background(), nil)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	data, _ := io.ReadAll(r)
	got := string(data)
	if !strings.Contains(got, "kept") {
		t.Errorf("enabled part missing: %q", got)
	}
	if strings.Contains(got, "dropped") {
		t.Errorf("disabled form part leaked into body: %q", got)
	}
}

func TestBuildBody_FormData_DisabledFilePartSkipped(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "data.bin")
	if err := os.WriteFile(path, []byte("FILE-CONTENT"), 0644); err != nil {
		t.Fatalf("write: %v", err)
	}

	tab := NewRequestTab("t")
	tab.BodyType = model.BodyFormData
	keep := NewFormPart("a", "b", model.FormPartText, "", 0)
	disabled := NewFormPart("upload", "", model.FormPartFile, path, 12)
	disabled.Disabled = true
	tab.FormParts = []*FormDataPart{keep, disabled}

	r, _, err := tab.buildBody(context.Background(), nil)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	data, _ := io.ReadAll(r)
	got := string(data)
	if strings.Contains(got, "FILE-CONTENT") {
		t.Errorf("disabled file part should not be sent: %q", got)
	}
}

func setupTestConfigDir(t *testing.T) string {
	tempDir := t.TempDir()

	configPath := filepath.Join(tempDir, "rete-test")
	persist.SetConfigOverride(configPath)

	t.Cleanup(func() {
		persist.SetConfigOverride("")
	})

	switch runtime.GOOS {
	case "windows":
		t.Setenv("AppData", tempDir)
	case "darwin":
		t.Setenv("HOME", tempDir)
	default:
		t.Setenv("XDG_CONFIG_HOME", tempDir)
	}

	return tempDir
}

func TestTrimTrailingWhitespace(t *testing.T) {
	cases := []struct{ in, want string }{
		{"", ""},
		{"abc", "abc"},
		{"abc   ", "abc"},
		{"a\nb  \nc\t\t", "a\nb\nc"},
		{"  ", ""},
		{"line1\r\nline2  \r", "line1\nline2"},
		{"   \n   \n", "\n\n"},
	}
	for _, tc := range cases {
		if got := trimTrailingWhitespace(tc.in); got != tc.want {
			t.Errorf("trimTrailingWhitespace(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestBuildBody_None(t *testing.T) {
	tab := NewRequestTab("t")
	tab.BodyType = model.BodyNone
	r, ct, err := tab.buildBody(context.Background(), nil)
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if r != nil {
		t.Errorf("expected nil reader")
	}
	if ct != "" {
		t.Errorf("expected empty content-type, got %q", ct)
	}
}

func TestBuildBody_URLEncoded(t *testing.T) {
	tab := NewRequestTab("t")
	tab.BodyType = model.BodyURLEncoded
	tab.URLEncoded = []*URLEncodedPart{
		NewURLEncodedPart("k1", "v1"),
		NewURLEncodedPart("k2", "{{var}}"),
		NewURLEncodedPart(" ", "blank-key-skip"),
		NewURLEncodedPart("", "also-skip"),
	}
	env := map[string]string{"var": "VAL"}
	r, ct, err := tab.buildBody(context.Background(), env)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if ct != "application/x-www-form-urlencoded" {
		t.Errorf("ct = %q", ct)
	}
	data, _ := io.ReadAll(r)
	got := string(data)
	if !strings.Contains(got, "k1=v1") || !strings.Contains(got, "k2=VAL") {
		t.Errorf("body = %q", got)
	}
	if strings.Contains(got, "blank") || strings.Contains(got, "also-skip") {
		t.Errorf("body should not include blank-key parts: %q", got)
	}
}

func TestBuildBody_Binary_NoPath(t *testing.T) {
	tab := NewRequestTab("t")
	tab.BodyType = model.BodyBinary
	tab.BinaryFilePath = ""
	r, ct, err := tab.buildBody(context.Background(), nil)
	if err == nil {
		t.Fatalf("expected err for no file selected")
	}
	if r != nil || ct != "" {
		t.Errorf("expected zero values on err")
	}
}

func TestBuildBody_Binary_MissingFile(t *testing.T) {
	tab := NewRequestTab("t")
	tab.BodyType = model.BodyBinary
	tab.BinaryFilePath = filepath.Join(t.TempDir(), "does-not-exist")
	_, _, err := tab.buildBody(context.Background(), nil)
	if err == nil {
		t.Errorf("expected err for missing file")
	}
}

func TestBuildBody_Binary_OK(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "data.bin")
	_ = os.WriteFile(path, []byte("hello"), 0644)
	tab := NewRequestTab("t")
	tab.BodyType = model.BodyBinary
	tab.BinaryFilePath = path
	r, ct, err := tab.buildBody(context.Background(), nil)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	defer r.(io.Closer).Close()
	if ct != "application/octet-stream" {
		t.Errorf("unexpected ct: %q", ct)
	}
	data, _ := io.ReadAll(r)
	if string(data) != "hello" {
		t.Errorf("body = %q", string(data))
	}
}

func TestBuildBody_Raw_TemplatedAndStripped(t *testing.T) {
	prevStrip := settings.StripJSONComments
	settings.StripJSONComments = true
	defer func() { settings.StripJSONComments = prevStrip }()

	tab := NewRequestTab("t")
	tab.BodyType = model.BodyRaw
	tab.ReqEditor.SetText(`{"k":"{{v}}"} // trailing comment`)
	r, ct, err := tab.buildBody(context.Background(), map[string]string{"v": "VAL"})
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if ct != "" {
		t.Errorf("raw should not set explicit content-type, got %q", ct)
	}
	data, _ := io.ReadAll(r)
	got := string(data)
	if strings.Contains(got, "//") {
		t.Errorf("expected comment stripped, got %q", got)
	}
	if !strings.Contains(got, `"VAL"`) {
		t.Errorf("expected template substitution, got %q", got)
	}
}

func TestBuildBody_FormData_Text(t *testing.T) {
	tab := NewRequestTab("t")
	tab.BodyType = model.BodyFormData
	tab.FormParts = []*FormDataPart{
		NewFormPart("name", "{{val}}", model.FormPartText, "", 0),
		NewFormPart("", "skipped", model.FormPartText, "", 0),
	}
	r, ct, err := tab.buildBody(context.Background(), map[string]string{"val": "ALICE"})
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if !strings.HasPrefix(ct, "multipart/form-data") {
		t.Errorf("expected multipart, got %q", ct)
	}
	data, _ := io.ReadAll(r)
	got := string(data)
	if !strings.Contains(got, "ALICE") || !strings.Contains(got, `name="name"`) {
		t.Errorf("multipart body missing field: %q", got)
	}
	if strings.Contains(got, "skipped") {
		t.Errorf("blank-key form part should be skipped")
	}
}

func TestBuildBody_FormData_File(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "up.txt")
	_ = os.WriteFile(path, []byte("FILE-DATA"), 0644)

	tab := NewRequestTab("t")
	tab.BodyType = model.BodyFormData
	tab.FormParts = []*FormDataPart{
		NewFormPart("upload", "", model.FormPartFile, path, 9),
		NewFormPart("empty-file", "", model.FormPartFile, "", 0),
	}
	r, _, err := tab.buildBody(context.Background(), nil)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	data, _ := io.ReadAll(r)
	got := string(data)
	if !strings.Contains(got, "FILE-DATA") || !strings.Contains(got, "up.txt") {
		t.Errorf("file part missing: %q", got)
	}
}

func TestBuildBody_FormData_FileMissing(t *testing.T) {
	tab := NewRequestTab("t")
	tab.BodyType = model.BodyFormData
	tab.FormParts = []*FormDataPart{
		NewFormPart("upload", "", model.FormPartFile, filepath.Join(t.TempDir(), "nope"), 0),
	}
	r, _, err := tab.buildBody(context.Background(), nil)
	if err != nil {
		t.Fatalf("buildBody itself shouldn't fail synchronously: %v", err)
	}

	_, readErr := io.ReadAll(r)
	if readErr == nil {
		t.Errorf("expected pipe error from missing file")
	}
}

func TestCleanupOrphanRespTmp_NoPanic(t *testing.T) {
	dir := t.TempDir()

	t.Setenv("TMPDIR", dir)
	t.Setenv("TMP", dir)
	t.Setenv("TEMP", dir)

	old := filepath.Join(dir, "rete-resp-old.tmp")
	fresh := filepath.Join(dir, "rete-resp-fresh.tmp")
	other := filepath.Join(dir, "not-rete.tmp")
	_ = os.WriteFile(old, []byte("x"), 0644)
	_ = os.WriteFile(fresh, []byte("x"), 0644)
	_ = os.WriteFile(other, []byte("x"), 0644)
	past := time.Now().Add(-48 * time.Hour)
	_ = os.Chtimes(old, past, past)

	CleanupOrphanRespTmp()

	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Errorf("expected old file removed")
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Errorf("expected fresh file kept: %v", err)
	}
	if _, err := os.Stat(other); err != nil {
		t.Errorf("expected unrelated file kept: %v", err)
	}
}

func TestPrepareRequest_URLSpaceEncoding(t *testing.T) {
	tab := NewRequestTab("t")
	tab.URLInput.SetText("example.com/path with spaces")
	req, _, cancel, err := tab.prepareRequest(context.Background(), nil)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	defer cancel()
	if !strings.Contains(req.URL.String(), "%20") {
		t.Errorf("expected spaces encoded, got %s", req.URL.String())
	}
	if !strings.HasPrefix(req.URL.String(), "http://") {
		t.Errorf("expected http:// prefix auto-added")
	}
}

func TestPrepareRequest_TabNewlineSanitize(t *testing.T) {
	tab := NewRequestTab("t")
	tab.URLInput.SetText("http://ex\nample.\tcom")
	req, _, cancel, err := tab.prepareRequest(context.Background(), nil)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	defer cancel()
	if strings.ContainsAny(req.URL.String(), "\n\t") {
		t.Errorf("URL still contains tab/newline: %q", req.URL.String())
	}
}

func TestPrepareRequest_DefaultHeadersApplied(t *testing.T) {
	defer settings.UpdateRequest(func(r *settings.RequestConfig) {
		r.DefaultHeaders = []model.DefaultHeader{
			{Key: "X-Default", Value: "{{token}}"},
			{Key: "", Value: "skipped"},
		}
	})()

	tab := NewRequestTab("t")
	tab.URLInput.SetText("http://x")
	req, _, cancel, err := tab.prepareRequest(context.Background(), map[string]string{"token": "TKN"})
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	defer cancel()
	if req.Header.Get("X-Default") != "TKN" {
		t.Errorf("default header not applied: %q", req.Header.Get("X-Default"))
	}
}

func TestPrepareRequest_DefaultHeaderRespectsUserOverride(t *testing.T) {
	defer settings.UpdateRequest(func(r *settings.RequestConfig) {
		r.DefaultHeaders = []model.DefaultHeader{
			{Key: "X-Default", Value: "default-val"},
		}
	})()

	tab := NewRequestTab("t")
	tab.URLInput.SetText("http://x")
	tab.AddHeader("X-Default", "user-val")
	req, _, cancel, err := tab.prepareRequest(context.Background(), nil)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	defer cancel()
	if got := req.Header.Get("X-Default"); got != "user-val" {
		t.Errorf("user-defined header should win, got %q", got)
	}
}

func TestPrepareRequest_AcceptEncodingDefault(t *testing.T) {
	defer settings.UpdateRequest(func(r *settings.RequestConfig) { r.AcceptEncoding = "gzip, deflate" })()

	tab := NewRequestTab("t")
	tab.URLInput.SetText("http://x")
	req, _, cancel, err := tab.prepareRequest(context.Background(), nil)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	defer cancel()
	if req.Header.Get("Accept-Encoding") != "gzip, deflate" {
		t.Errorf("expected Accept-Encoding set, got %q", req.Header.Get("Accept-Encoding"))
	}
}

func TestPrepareRequest_SendConnClose(t *testing.T) {
	defer settings.UpdateRequest(func(r *settings.RequestConfig) { r.SendConnClose = true })()

	tab := NewRequestTab("t")
	tab.URLInput.SetText("http://x")
	req, _, cancel, err := tab.prepareRequest(context.Background(), nil)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	defer cancel()
	if !req.Close {
		t.Errorf("expected Close=true")
	}
	if req.Header.Get("Connection") != "close" {
		t.Errorf("expected Connection: close header, got %q", req.Header.Get("Connection"))
	}
}

func TestPrepareRequest_NilParentContext(t *testing.T) {
	tab := NewRequestTab("t")
	tab.URLInput.SetText("http://x")
	req, ctx, cancel, err := tab.prepareRequest(nil, nil) //nolint:staticcheck
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	defer cancel()
	if ctx == nil || req == nil {
		t.Errorf("nil parent should be replaced with background")
	}
}

func TestExecuteRequest_FormDataPostsMultipart(t *testing.T) {
	var gotCT string
	var bodyContains bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotCT = r.Header.Get("Content-Type")
		data, _ := io.ReadAll(r.Body)
		bodyContains = strings.Contains(string(data), "ALICE")
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	tab := NewRequestTab("t")
	tab.URLInput.SetText(srv.URL)
	tab.Method = "POST"
	tab.BodyType = model.BodyFormData
	tab.FormParts = []*FormDataPart{NewFormPart("name", "ALICE", model.FormPartText, "", 0)}

	tab.ExecuteRequest(context.Background(), new(app.Window), nil)
	select {
	case <-tab.responseChan:
	case <-time.After(1 * time.Second):
		t.Fatalf("timeout")
	}
	if !strings.HasPrefix(gotCT, "multipart/form-data") {
		t.Errorf("expected multipart/form-data CT, got %q", gotCT)
	}
	if !bodyContains {
		t.Errorf("expected ALICE in body")
	}
}

func gzipBytes(t *testing.T, s string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := gzip.NewWriter(&b)
	_, _ = w.Write([]byte(s))
	_ = w.Close()
	return b.Bytes()
}

func zlibBytes(t *testing.T, s string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zlib.NewWriter(&b)
	_, _ = w.Write([]byte(s))
	_ = w.Close()
	return b.Bytes()
}

func rawDeflateBytes(t *testing.T, s string) []byte {
	t.Helper()
	var b bytes.Buffer
	w, err := flate.NewWriter(&b, flate.DefaultCompression)
	if err != nil {
		t.Fatalf("flate.NewWriter: %v", err)
	}
	_, _ = w.Write([]byte(s))
	_ = w.Close()
	return b.Bytes()
}

func brotliBytes(t *testing.T, s string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := brotli.NewWriter(&b)
	_, _ = w.Write([]byte(s))
	_ = w.Close()
	return b.Bytes()
}

func zstdBytes(t *testing.T, s string) []byte {
	t.Helper()
	var b bytes.Buffer
	w, err := zstd.NewWriter(&b)
	if err != nil {
		t.Fatalf("zstd.NewWriter: %v", err)
	}
	_, _ = w.Write([]byte(s))
	_ = w.Close()
	return b.Bytes()
}

func respWith(enc string, body []byte) *http.Response {
	h := http.Header{}
	if enc != "" {
		h.Set("Content-Encoding", enc)
	}
	return &http.Response{Header: h, Body: io.NopCloser(bytes.NewReader(body))}
}

func TestDecompressBody_Encodings(t *testing.T) {
	const payload = "the quick brown fox jumps over the lazy dog"

	var doubled bytes.Buffer
	gw := gzip.NewWriter(&doubled)
	_, _ = gw.Write(brotliBytes(t, payload))
	_ = gw.Close()

	cases := []struct {
		name string
		enc  string
		body []byte
	}{
		{"gzip", "gzip", gzipBytes(t, payload)},
		{"x-gzip", "x-gzip", gzipBytes(t, payload)},
		{"deflate-zlib", "deflate", zlibBytes(t, payload)},
		{"deflate-raw", "deflate", rawDeflateBytes(t, payload)},
		{"br", "br", brotliBytes(t, payload)},
		{"zstd", "zstd", zstdBytes(t, payload)},
		{"uppercase-and-spaces", "  GZIP  ", gzipBytes(t, payload)},
		{"chained-gzip-br", "br, gzip", doubled.Bytes()},
		{"empty-element", "identity, gzip", gzipBytes(t, payload)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rc := decompressBody(respWith(c.enc, c.body))
			got, err := io.ReadAll(rc)
			if err != nil {
				t.Fatalf("read: %v", err)
			}
			if err := rc.Close(); err != nil {
				t.Errorf("close: %v", err)
			}
			if string(got) != payload {
				t.Fatalf("got %q, want %q", got, payload)
			}
		})
	}
}

func TestDecompressBody_PassThroughCases(t *testing.T) {
	if got := decompressBody(&http.Response{Header: http.Header{}}); got != nil {
		t.Error("nil body must be returned as-is")
	}

	raw := []byte("plain")
	r := respWith("gzip", raw)
	r.Uncompressed = true
	if got := decompressBody(r); got != r.Body {
		t.Error("an already-decompressed response must not be wrapped again")
	}

	for _, enc := range []string{"", "identity", "exotic-codec"} {
		r := respWith(enc, raw)
		if got := decompressBody(r); got != r.Body {
			t.Errorf("encoding %q should pass through untouched", enc)
		}
	}
}

func TestDecompressBody_CorruptStreamFallsBackToRawBody(t *testing.T) {
	for _, enc := range []string{"gzip", "deflate"} {
		raw := []byte{0x78, 0x00, 0x00, 0x00, 0x00, 0x00}
		got, err := io.ReadAll(decompressBody(respWith(enc, raw)))
		if err != nil || !bytes.Equal(got, raw) {
			t.Errorf("encoding %q: a corrupt stream must fall back to the whole raw body, got % x, err %v", enc, got, err)
		}
	}
}

func TestCleanupRespFile_RemovesTempAndDrainsChannels(t *testing.T) {
	tab := NewRequestTab("cleanup")

	dir := t.TempDir()
	main := filepath.Join(dir, "main.tmp")
	queued := filepath.Join(dir, "queued.tmp")
	for _, p := range []string{main, queued} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatalf("write %s: %v", p, err)
		}
	}

	f, err := os.CreateTemp(dir, "writer-*")
	if err != nil {
		t.Fatalf("CreateTemp: %v", err)
	}
	tab.FileSaveChan <- f
	tab.responseChan <- tabResponse{respFile: queued}
	tab.respFile = main

	tab.cleanupRespFile()

	if _, err := os.Stat(main); !os.IsNotExist(err) {
		t.Error("the tab's own temp response file must be removed")
	}
	if _, err := os.Stat(queued); !os.IsNotExist(err) {
		t.Error("a response still queued on the channel must have its temp file removed")
	}
	if tab.respFile != "" {
		t.Errorf("respFile should be cleared, got %q", tab.respFile)
	}

	tab.cleanupRespFile()
}

func TestDecompressBodyNilInputs(t *testing.T) {
	if got := decompressBody(nil); got != nil {
		t.Errorf("decompressBody(nil) = %v, want nil", got)
	}
	if got := decompressBody(&http.Response{}); got != nil {
		t.Errorf("decompressBody with nil Body = %v, want nil", got)
	}
}

func TestCancelRequest(t *testing.T) {
	tab := &RequestTab{}
	called := false
	tab.cancelFn = func() { called = true }

	tab.CancelRequest()
	if !called {
		t.Errorf("expected cancelFn to be called")
	}
	if tab.cancelFn != nil {
		t.Errorf("expected cancelFn to be nil")
	}
}

func TestCleanupRespFile(t *testing.T) {
	tab := &RequestTab{}
	tmp, _ := os.CreateTemp("", "test")
	_ = tmp.Close()

	tab.respFile = tmp.Name()

	win := new(app.Window)
	widgets.ArmInvalidateTimer(&tab.reqWidthTimer, win, 1*time.Minute)
	widgets.ArmInvalidateTimer(&tab.respWidthTimer, win, 1*time.Minute)

	tab.cleanupRespFile()
	if tab.respFile != "" {
		t.Errorf("expected respFile to be cleared")
	}
	if _, err := os.Stat(tmp.Name()); !os.IsNotExist(err) {
		t.Errorf("expected file to be deleted")
	}
	if tab.reqWidthTimer != nil || tab.respWidthTimer != nil {
		t.Errorf("expected timers to be stopped and cleared")
	}
}

func TestPrepareRequest(t *testing.T) {
	tab := NewRequestTab("test")
	tab.Method = "POST"
	tab.URLInput.SetText("{{host}}/api")
	tab.ReqEditor.SetText("{\"key\": \"{{val}}\"} // comment")

	tab.AddHeader("Auth", "Bearer {{token}}")

	env := map[string]string{
		"host":  "example.com",
		"val":   "123",
		"token": "secret",
	}

	req, ctx, cancel, err := tab.prepareRequest(context.Background(), env)
	if err != nil {
		t.Fatalf("prepareRequest error: %v", err)
	}
	defer cancel()

	if req.Method != "POST" {
		t.Errorf("expected POST, got %s", req.Method)
	}
	if req.URL.String() != "http://example.com/api" {
		t.Errorf("expected http://example.com/api, got %s", req.URL.String())
	}
	if req.Header.Get("Auth") != "Bearer secret" {
		t.Errorf("expected auth header, got %s", req.Header.Get("Auth"))
	}

	buf := make([]byte, 100)
	n, _ := req.Body.Read(buf)
	bodyStr := string(buf[:n])
	if bodyStr != "{\"key\": \"123\"} " {
		t.Errorf("expected body without comment and templated, got %q", bodyStr)
	}

	if ctx == nil {
		t.Errorf("expected context")
	}
}

func TestPrepareRequest_EmptyURL(t *testing.T) {
	tab := NewRequestTab("test")
	tab.URLInput.SetText("   ")
	_, _, _, err := tab.prepareRequest(context.Background(), nil)
	if err == nil {
		t.Errorf("expected error for empty URL")
	}
}

func TestExecuteRequest(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status": "ok"}`))
	}))
	defer srv.Close()

	tab := NewRequestTab("test")
	tab.PreviewEnabled = true
	tab.URLInput.SetText(srv.URL)
	tab.Method = "GET"

	win := new(app.Window)
	tab.ExecuteRequest(context.Background(), win, nil)

	select {
	case res := <-tab.responseChan:
		if !strings.HasPrefix(res.status, "200 OK") {
			t.Errorf("expected 200 OK, got %s", res.status)
		}
	case <-time.After(1 * time.Second):
		t.Errorf("timeout waiting for response")
	}
}

func TestExecuteRequestToFile(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`file content`))
	}))
	defer srv.Close()

	tab := NewRequestTab("test")
	tab.PreviewEnabled = false
	tab.URLInput.SetText(srv.URL)
	tab.Method = "GET"

	tmp, _ := os.CreateTemp("", "save-target")
	tmpPath := tmp.Name()
	defer func() { _ = os.Remove(tmpPath) }()

	tab.SaveToFilePath = tmpPath
	tab.beginRequest()

	win := new(app.Window)
	tab.ExecuteRequestToFile(context.Background(), win, nil, tmp)

	select {
	case res := <-tab.responseChan:
		if !strings.HasPrefix(res.status, "200 OK") {
			t.Errorf("expected 200 OK, got %s", res.status)
		}
	case <-time.After(1 * time.Second):
		t.Errorf("timeout")
	}

	data, _ := os.ReadFile(tmpPath)
	if string(data) != "file content" {
		t.Errorf("file content mismatch")
	}
}

func TestExecuteRequest_Error(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	tab := NewRequestTab("test")
	tab.URLInput.SetText(srv.URL)
	win := new(app.Window)
	tab.ExecuteRequest(context.Background(), win, nil)

	select {
	case res := <-tab.responseChan:
		if !strings.HasPrefix(res.status, "404 Not Found") {
			t.Errorf("expected 404, got %s", res.status)
		}
	case <-time.After(1 * time.Second):
		t.Errorf("timeout")
	}
}

func TestExecuteRequest_PrepareError(t *testing.T) {
	tab := NewRequestTab("test")
	tab.URLInput.SetText("   ")
	win := new(app.Window)
	tab.ExecuteRequest(context.Background(), win, nil)
	if !strings.HasPrefix(tab.Status, "Error") {
		t.Errorf("expected Error status, got %s", tab.Status)
	}
}

func TestSendResponse_DeliversOnCanceledContext(t *testing.T) {
	tab := NewRequestTab("test")
	tab.requestID.Store(5)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if !tab.sendResponse(ctx, tabResponse{requestID: 5, status: "Cancelled"}) {
		t.Fatalf("sendResponse returned false even though responseChan was empty")
	}

	select {
	case got := <-tab.responseChan:
		if got.status != "Cancelled" {
			t.Fatalf("expected status Cancelled, got %q", got.status)
		}
	default:
		t.Fatalf("responseChan was empty — Cancelled status was dropped")
	}
}

func TestSendResponse_StaleID(t *testing.T) {
	tab := NewRequestTab("test")
	tab.requestID.Store(10)

	tab.sendResponse(context.Background(), tabResponse{requestID: 9, status: "Stale"})

	th := material.NewTheme()
	gtx := layout.Context{Ops: new(op.Ops)}
	tab.Layout(gtx, th, new(app.Window), nil, nil, false, func() {}, func(*collections.ParsedCollection) {})

	if tab.Status == "Stale" {
		t.Errorf("stale response should be ignored")
	}

	tab.sendResponse(context.Background(), tabResponse{requestID: 10, status: "Fresh"})
	tab.Layout(gtx, th, new(app.Window), nil, nil, false, func() {}, func(*collections.ParsedCollection) {})

	if !strings.Contains(tab.Status, "Fresh") {
		t.Errorf("fresh response should be accepted, got %s", tab.Status)
	}
}

func TestExecuteRequestToFile_Error(t *testing.T) {
	tab := NewRequestTab("test")
	tab.URLInput.SetText("http://localhost:1")
	failWriter := &failingWriteCloser{}
	tab.ExecuteRequestToFile(context.Background(), new(app.Window), nil, failWriter)

	select {
	case res := <-tab.responseChan:
		if !strings.Contains(res.status, "Error") {
			t.Errorf("expected Error status, got %s", res.status)
		}
	case <-time.After(1 * time.Second):
		t.Errorf("timeout")
	}
}

type failingWriteCloser struct{}

func (f *failingWriteCloser) Write(p []byte) (n int, err error) { return 0, io.ErrClosedPipe }

func (f *failingWriteCloser) Close() error { return nil }

func TestStreamResponse_Cancellation(t *testing.T) {
	tab := NewRequestTab("test")
	ctx, cancel := context.WithCancel(context.Background())
	pr, pw := io.Pipe()
	go func() {
		_, _ = pw.Write([]byte("start"))
		time.Sleep(100 * time.Millisecond)
		cancel()
		_ = pw.Close()
	}()
	var dest bytes.Buffer
	_, err := tab.streamResponse(ctx, 0, pr, &dest, new(app.Window), true, "")
	if err != context.Canceled {
		t.Errorf("expected context.Canceled, got %v", err)
	}
}

func TestLoadPreviewForSavedFile(t *testing.T) {
	setupTestConfigDir(t)
	tmp, _ := os.CreateTemp("", "resp")
	tmpPath := tmp.Name()
	defer func() { _ = os.Remove(tmpPath) }()
	content := `{"foo": "bar"}`
	_ = os.WriteFile(tmpPath, []byte(content), 0644)

	tab := NewRequestTab("test")
	tab.respFile = tmpPath
	tab.respSize = int64(len(content))
	tab.window = new(app.Window)
	tab.loadPreviewForSavedFile()

	select {
	case res := <-tab.previewChan:
		if res.body == "" {
			t.Errorf("expected body loaded")
		}
	case <-time.After(1 * time.Second):
		t.Errorf("timeout")
	}
}

func TestDecompressBody_Gzip(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Encoding", "gzip")
		w.Header().Set("Content-Type", "text/html")
		gz := gzip.NewWriter(w)
		_, _ = gz.Write([]byte("<html>hello</html>"))
		_ = gz.Close()
	}))
	defer srv.Close()

	req, _ := http.NewRequest("GET", srv.URL, nil)
	req.Header.Set("Accept-Encoding", "gzip")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.Uncompressed {
		t.Fatalf("expected Uncompressed=false (manual Accept-Encoding)")
	}

	body := decompressBody(resp)
	defer func() { _ = body.Close() }()
	data, err := io.ReadAll(body)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if string(data) != "<html>hello</html>" {
		t.Errorf("got %q", string(data))
	}
}

func TestDecompressBody_Deflate_Zlib(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Encoding", "deflate")
		zw := zlib.NewWriter(w)
		_, _ = zw.Write([]byte("plain text"))
		_ = zw.Close()
	}))
	defer srv.Close()

	req, _ := http.NewRequest("GET", srv.URL, nil)
	req.Header.Set("Accept-Encoding", "deflate")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	body := decompressBody(resp)
	defer func() { _ = body.Close() }()
	data, _ := io.ReadAll(body)
	if string(data) != "plain text" {
		t.Errorf("got %q", string(data))
	}
}

func TestDecompressBody_Identity(t *testing.T) {
	resp := &http.Response{
		Body:   io.NopCloser(strings.NewReader("raw")),
		Header: http.Header{},
	}
	resp.Header.Set("Content-Encoding", "identity")
	body := decompressBody(resp)
	data, _ := io.ReadAll(body)
	if string(data) != "raw" {
		t.Errorf("got %q", string(data))
	}
}

func TestStreamResponse_SniffHTMLMeta(t *testing.T) {
	cp1251 := []byte{0xCF, 0xF0, 0xE8, 0xE2, 0xE5, 0xF2}
	body := append([]byte(`<html><head><meta charset="windows-1251"></head><body>`), cp1251...)
	body = append(body, []byte(`</body></html>`)...)

	tab := NewRequestTab("test")
	var dest bytes.Buffer
	_, err := tab.streamResponse(context.Background(), 0, bytes.NewReader(body), &dest, new(app.Window), true, "text/html")
	if err != nil {
		t.Fatalf("err: %v", err)
	}

	var got strings.Builder
	for {
		select {
		case chunk := <-tab.appendChan:
			got.WriteString(chunk.text)
		default:
			if !strings.Contains(got.String(), "Привет") {
				t.Errorf("sniffed preview missing cyrillic; got %q", got.String())
			}
			return
		}
	}
}

func TestStreamResponse_SniffBOM_UTF16LE(t *testing.T) {
	body := []byte{0xFF, 0xFE,
		'h', 0x00, 'e', 0x00, 'l', 0x00, 'l', 0x00, 'o', 0x00,
	}

	tab := NewRequestTab("test")
	var dest bytes.Buffer
	_, err := tab.streamResponse(context.Background(), 0, bytes.NewReader(body), &dest, new(app.Window), true, "text/plain")
	if err != nil {
		t.Fatalf("err: %v", err)
	}

	var got strings.Builder
	for {
		select {
		case chunk := <-tab.appendChan:
			got.WriteString(chunk.text)
		default:
			if got.String() != "hello" {
				t.Errorf("got %q, want %q", got.String(), "hello")
			}
			return
		}
	}
}

func TestStreamResponse_PlainUTF8NoSniff(t *testing.T) {
	body := []byte("plain utf-8 — ok")
	tab := NewRequestTab("test")
	var dest bytes.Buffer
	_, err := tab.streamResponse(context.Background(), 0, bytes.NewReader(body), &dest, new(app.Window), true, "text/plain")
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	var got strings.Builder
	for {
		select {
		case chunk := <-tab.appendChan:
			got.WriteString(chunk.text)
		default:
			if got.String() != string(body) {
				t.Errorf("got %q, want %q", got.String(), string(body))
			}
			return
		}
	}
}

func TestFormatTimings(t *testing.T) {
	if got := formatTimings(Timings{}); got != "" {
		t.Errorf("zero timings should produce empty string, got %q", got)
	}
	tm := Timings{DNS: 10 * time.Millisecond, TTFB: 100 * time.Millisecond}
	got := formatTimings(tm)
	if !strings.Contains(got, "DNS 10ms") {
		t.Errorf("missing DNS: %s", got)
	}
	if !strings.Contains(got, "TTFB 100ms") {
		t.Errorf("missing TTFB: %s", got)
	}
	if strings.Contains(got, "Connect") {
		t.Errorf("should skip zero Connect phase: %s", got)
	}
}

func TestExecuteRequest_CapturesTimingsAndFilename(t *testing.T) {
	setupTestConfigDir(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(5 * time.Millisecond)
		w.Header().Set("Content-Disposition", `attachment; filename="hello.txt"`)
		_, _ = w.Write([]byte("hello"))
	}))
	defer srv.Close()

	tab := NewRequestTab("t")
	tab.URLInput.SetText(srv.URL)
	tab.Method = "GET"
	tab.window = new(app.Window)
	tab.ExecuteRequest(context.Background(), tab.window, nil)

	select {
	case res := <-tab.responseChan:
		if res.filename != "hello.txt" {
			t.Errorf("filename got %q want hello.txt", res.filename)
		}
		if res.timings.TTFB <= 0 {
			t.Errorf("expected positive TTFB, got %v", res.timings.TTFB)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timeout")
	}
}

func TestDecompressBody_Brotli(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Encoding", "br")
		bw := brotli.NewWriter(w)
		_, _ = bw.Write([]byte("brotli payload"))
		_ = bw.Close()
	}))
	defer srv.Close()

	req, _ := http.NewRequest("GET", srv.URL, nil)
	req.Header.Set("Accept-Encoding", "br")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	body := decompressBody(resp)
	defer func() { _ = body.Close() }()
	data, err := io.ReadAll(body)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if string(data) != "brotli payload" {
		t.Errorf("got %q", string(data))
	}
}

func TestDecompressBody_Zstd(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Encoding", "zstd")
		zw, _ := zstd.NewWriter(w)
		_, _ = zw.Write([]byte("zstd payload"))
		_ = zw.Close()
	}))
	defer srv.Close()

	req, _ := http.NewRequest("GET", srv.URL, nil)
	req.Header.Set("Accept-Encoding", "zstd")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	body := decompressBody(resp)
	defer func() { _ = body.Close() }()
	data, err := io.ReadAll(body)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if string(data) != "zstd payload" {
		t.Errorf("got %q", string(data))
	}
}

type chunkedReader struct {
	data  []byte
	pos   int
	chunk int
}

func (r *chunkedReader) Read(p []byte) (int, error) {
	if r.pos >= len(r.data) {
		return 0, io.EOF
	}
	n := r.chunk
	if n > len(p) {
		n = len(p)
	}
	if r.pos+n > len(r.data) {
		n = len(r.data) - r.pos
	}
	copy(p, r.data[r.pos:r.pos+n])
	r.pos += n
	return n, nil
}

func TestStreamResponse_LivePreviewFormatsJSONWhileLoading(t *testing.T) {
	oldFmt := settings.AutoFormatJSON
	settings.AutoFormatJSON = true
	defer func() { settings.AutoFormatJSON = oldFmt }()

	raw := `{"user":{"id":42,"name":"Иван","tags":["a","b"],"note":"с \"кавычками\" и {скобками}"},"items":[1,2,3]}`
	for _, chunk := range []int{3, 7, 4096} {
		tab := NewRequestTab("stream-fmt")
		reqID := tab.requestID.Load()
		var sink bytes.Buffer
		src := &chunkedReader{data: []byte(raw), chunk: chunk}
		total, err := tab.streamResponse(context.Background(), reqID, src, &sink, nil, true, "application/json")
		if err != nil {
			t.Fatalf("chunk=%d: streamResponse error: %v", chunk, err)
		}
		if total != int64(len(raw)) {
			t.Fatalf("chunk=%d: total = %d, want %d", chunk, total, len(raw))
		}
		if sink.String() != raw {
			t.Errorf("chunk=%d: file sink must receive raw bytes", chunk)
		}
		want := formatJSON([]byte(raw), &JSONFormatterState{})
		if got := tab.drainAppendText(); got != want {
			t.Errorf("chunk=%d: live preview must be formatted while streaming\ngot:  %q\nwant: %q", chunk, got, want)
		}
	}
}

func TestStreamResponse_NonJSONStaysRaw(t *testing.T) {
	oldFmt := settings.AutoFormatJSON
	settings.AutoFormatJSON = true
	defer func() { settings.AutoFormatJSON = oldFmt }()

	raw := "plain text body: {not json because of prefix}"
	tab := NewRequestTab("stream-plain")
	reqID := tab.requestID.Load()
	var sink bytes.Buffer
	src := &chunkedReader{data: []byte(raw), chunk: 5}
	if _, err := tab.streamResponse(context.Background(), reqID, src, &sink, nil, true, "text/plain"); err != nil {
		t.Fatalf("streamResponse error: %v", err)
	}
	if got := tab.drainAppendText(); got != raw {
		t.Errorf("non-JSON body must stream unformatted\ngot:  %q\nwant: %q", got, raw)
	}
}

func TestStreamResponse_AutoFormatOffStaysRaw(t *testing.T) {
	oldFmt := settings.AutoFormatJSON
	settings.AutoFormatJSON = false
	defer func() { settings.AutoFormatJSON = oldFmt }()

	raw := `{"a":1}`
	tab := NewRequestTab("stream-off")
	reqID := tab.requestID.Load()
	var sink bytes.Buffer
	src := &chunkedReader{data: []byte(raw), chunk: 3}
	if _, err := tab.streamResponse(context.Background(), reqID, src, &sink, nil, true, "application/json"); err != nil {
		t.Fatalf("streamResponse error: %v", err)
	}
	if got := tab.drainAppendText(); got != raw {
		t.Errorf("with AutoFormatJSON off the stream must stay raw, got %q", got)
	}
}

func TestMarkClosedStopsEverything(t *testing.T) {
	tab := NewRequestTab("t")
	s := tab.EnsureWS()
	var cancelled bool
	s.cancel = func() { cancelled = true }
	r := tab.EnsureRun()
	var runCancelled bool
	r.cancel = func() { runCancelled = true }

	tab.MarkClosed()
	if !tab.Closed.Load() {
		t.Error("MarkClosed must set the Closed flag")
	}
	if !cancelled {
		t.Error("MarkClosed must cancel the WS session")
	}
	if !runCancelled {
		t.Error("MarkClosed must stop an in-flight run")
	}

	tab.MarkClosed()
}

func TestMarkClosedRemovesResponseFile(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/resp.bin"
	if err := os.WriteFile(path, []byte("body"), 0o600); err != nil {
		t.Fatal(err)
	}
	tab := NewRequestTab("t")
	tab.respFile = path
	tab.MarkClosed()
	if _, err := os.Stat(path); err == nil {
		t.Error("MarkClosed must delete the spilled response file")
	}
	if tab.respFile != "" {
		t.Errorf("respFile = %q, want cleared", tab.respFile)
	}
}

func buildBodyGoroutines() int {
	buf := make([]byte, 1<<20)
	n := runtime.Stack(buf, true)
	return strings.Count(string(buf[:n]), "(*RequestTab).buildBody.func")
}

func waitNoBuildBodyGoroutines(d time.Duration) int {
	deadline := time.Now().Add(d)
	for {
		n := buildBodyGoroutines()
		if n == 0 || time.Now().After(deadline) {
			return n
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestPlanRequestInvalidURLClosesFormDataPipe(t *testing.T) {
	if n := waitNoBuildBodyGoroutines(2 * time.Second); n != 0 {
		t.Fatalf("leftover form-data goroutines before the test: %d", n)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "up.bin")
	if err := os.WriteFile(path, []byte("FILE-DATA"), 0o644); err != nil {
		t.Fatal(err)
	}
	tab := NewRequestTab("t")
	tab.Method = "POST"
	tab.URLInput.SetText("http://{{x}}/upload")
	tab.BodyType = model.BodyFormData
	tab.FormParts = []*FormDataPart{NewFormPart("upload", "", model.FormPartFile, path, 9)}

	for i := 0; i < 3; i++ {
		if _, err := tab.planRequest(context.Background(), nil); err == nil {
			t.Fatal("expected an URL parse error")
		}
	}
	if n := waitNoBuildBodyGoroutines(2 * time.Second); n != 0 {
		t.Fatalf("form-data writer goroutines leaked after failed planRequest: %d", n)
	}
	if err := os.Remove(path); err != nil {
		t.Fatalf("form-data file still locked after failed planRequest: %v", err)
	}
}

func TestPlanRequestInvalidURLClosesBinaryFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "body.bin")
	if err := os.WriteFile(path, []byte("BIN"), 0o644); err != nil {
		t.Fatal(err)
	}
	tab := NewRequestTab("t")
	tab.Method = "POST"
	tab.URLInput.SetText("http://{{x}}/upload")
	tab.BodyType = model.BodyBinary
	tab.BinaryFilePath = path

	if _, err := tab.planRequest(context.Background(), nil); err == nil {
		t.Fatal("expected an URL parse error")
	}
	if runtime.GOOS != "windows" {
		t.Skip("an open handle blocks removal only on windows")
	}
	if err := os.Remove(path); err != nil {
		t.Fatalf("binary body file still open after failed planRequest: %v", err)
	}
}

func TestPlanRequestInvalidMethodDoesNotOpenBody(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "up.bin")
	if err := os.WriteFile(path, []byte("FILE-DATA"), 0o644); err != nil {
		t.Fatal(err)
	}
	tab := NewRequestTab("t")
	tab.Method = "BAD METHOD"
	tab.URLInput.SetText("http://example.com/upload")
	tab.BodyType = model.BodyFormData
	tab.FormParts = []*FormDataPart{NewFormPart("upload", "", model.FormPartFile, path, 9)}

	if _, err := tab.planRequest(context.Background(), nil); err == nil {
		t.Fatal("expected an invalid method error")
	}
	if n := waitNoBuildBodyGoroutines(2 * time.Second); n != 0 {
		t.Fatalf("form-data writer goroutines leaked after invalid method: %d", n)
	}
}

func TestPlanRequestHonoursHostHeader(t *testing.T) {
	tab := NewRequestTab("t")
	tab.URLInput.SetText("http://127.0.0.1:8080/")
	tab.AddHeader("host", "ignored.example.com")
	tab.AddHeader("Host", "api.example.com")
	tab.AddHeader("HOST", "")
	req, _, cancel, err := tab.prepareRequest(context.Background(), nil)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	defer cancel()
	if req.Host != "api.example.com" {
		t.Errorf("req.Host = %q, want the last non-empty Host header", req.Host)
	}
	if got := req.Header.Values("Host"); len(got) != 0 {
		t.Errorf("Host must not stay in req.Header, got %q", got)
	}
	if req.URL.Host != "127.0.0.1:8080" {
		t.Errorf("URL host changed to %q", req.URL.Host)
	}
}

func TestPlanRequestHostHeaderUsesTemplate(t *testing.T) {
	tab := NewRequestTab("t")
	tab.URLInput.SetText("http://127.0.0.1:8080/")
	tab.AddHeader("Host", "{{vhost}}")
	req, _, cancel, err := tab.prepareRequest(context.Background(), map[string]string{"vhost": "v.example.org"})
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	defer cancel()
	if req.Host != "v.example.org" {
		t.Errorf("req.Host = %q", req.Host)
	}
}

func TestExecuteRequestSendsCustomHost(t *testing.T) {
	got := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got <- r.Host
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	tab := NewRequestTab("t")
	tab.URLInput.SetText(srv.URL)
	tab.AddHeader("Host", "api.example.com")
	tab.ExecuteRequest(context.Background(), new(app.Window), nil)
	select {
	case h := <-got:
		if h != "api.example.com" {
			t.Errorf("server saw Host %q, want api.example.com", h)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timeout")
	}
	select {
	case res := <-tab.responseChan:
		if res.respFile != "" {
			_ = os.Remove(res.respFile)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no response")
	}
}

func tempRespFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func TestStaleResponseTempFileIsRemoved(t *testing.T) {
	dir := t.TempDir()
	rig := newVStackRig()
	rig.frames(2)
	tab := rig.tab
	current := tempRespFile(t, dir, "current.tmp", "current")
	stale := tempRespFile(t, dir, "stale.tmp", "stale")
	tab.respFile = current
	tab.requestID.Store(5)
	tab.responseChan <- tabResponse{requestID: 4, status: "200 OK", respFile: stale}
	rig.frames(1)
	if fileExists(stale) {
		t.Error("the temp file of a stale response was left on disk")
	}
	if !fileExists(current) || tab.respFile != current {
		t.Error("the current response file must survive a stale response")
	}

	tab.responseChan <- tabResponse{requestID: 4, status: "200 OK", respFile: current}
	rig.frames(1)
	if !fileExists(current) {
		t.Error("a stale response pointing at the current file must not delete it")
	}
}

func TestBeginRequestAndSendResponseAreAtomic(t *testing.T) {
	dir := t.TempDir()
	tab := NewRequestTab("t")
	tab.respMu.Lock()
	began := make(chan struct{})
	go func() {
		tab.beginRequest()
		close(began)
	}()
	select {
	case <-began:
		tab.respMu.Unlock()
		t.Fatal("beginRequest bumped the request id without waiting for respMu")
	case <-time.After(150 * time.Millisecond):
	}
	tab.respMu.Unlock()
	select {
	case <-began:
	case <-time.After(3 * time.Second):
		t.Fatal("beginRequest never finished")
	}

	tab.respMu.Lock()
	dropped := make(chan struct{})
	go func() {
		tab.dropRunningRequest()
		close(dropped)
	}()
	select {
	case <-dropped:
		tab.respMu.Unlock()
		t.Fatal("dropRunningRequest bumped the request id without waiting for respMu")
	case <-time.After(150 * time.Millisecond):
	}
	tab.respMu.Unlock()
	<-dropped

	old := tempRespFile(t, dir, "old.tmp", "old")
	id := tab.requestID.Load()
	if !tab.sendResponse(context.Background(), tabResponse{requestID: id, respFile: old}) {
		t.Fatal("setup: current response rejected")
	}
	tab.beginRequest()
	if fileExists(old) {
		t.Error("beginRequest left the queued response file on disk")
	}
	if tab.sendResponse(context.Background(), tabResponse{requestID: id, respFile: old}) {
		t.Error("a response of the previous request id was accepted")
	}
}

func TestSuggestedFileClearedOnNextRequest(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/report" {
			w.Header().Set("Content-Disposition", `attachment; filename="report.pdf"`)
		}
		_, _ = w.Write([]byte("body"))
	}))
	defer srv.Close()

	rig := newVStackRig()
	rig.frames(2)
	tab := rig.tab
	tab.Method = "GET"
	t.Cleanup(tab.cleanupRespFile)
	send := func(path string) {
		t.Helper()
		tab.URLInput.SetText(srv.URL + path)
		tab.ExecuteRequest(context.Background(), rig.win, nil)
		deadline := time.Now().Add(5 * time.Second)
		for tab.isRequesting && time.Now().Before(deadline) {
			rig.frames(1)
			time.Sleep(5 * time.Millisecond)
		}
		if tab.isRequesting {
			t.Fatalf("request to %s never completed", path)
		}
	}
	send("/report")
	if tab.SuggestedFile != "report.pdf" {
		t.Fatalf("setup: SuggestedFile = %q, want report.pdf", tab.SuggestedFile)
	}
	send("/data.json")
	if tab.SuggestedFile != "" {
		t.Errorf("SuggestedFile = %q after a response without Content-Disposition, want it cleared", tab.SuggestedFile)
	}

	tab.SuggestedFile = "report.pdf"
	tab.beginRequest()
	if tab.SuggestedFile != "" {
		t.Errorf("beginRequest kept SuggestedFile = %q", tab.SuggestedFile)
	}
}

func TestAttachTraceConcurrentConnectNoRace(t *testing.T) {
	tr := newRequestTrace()
	ct := httptrace.ContextClientTrace(tr.attach(context.Background()))
	if ct == nil {
		t.Fatal("no client trace attached")
	}
	start := time.Now()
	if ct.GetConn != nil {
		ct.GetConn("example.com:80")
	}
	ct.ConnectStart("tcp", "[2001:db8::1]:80")
	time.Sleep(60 * time.Millisecond)
	ct.ConnectStart("tcp", "192.0.2.1:80")
	time.Sleep(10 * time.Millisecond)
	ct.ConnectDone("tcp", "192.0.2.1:80", context.DeadlineExceeded)
	if got := tr.snapshot(start).Connect; got != 0 {
		t.Errorf("a failed attempt set Connect to %v", got)
	}
	ct.ConnectDone("tcp", "[2001:db8::1]:80", nil)
	first := tr.snapshot(start).Connect
	if first < 60*time.Millisecond {
		t.Errorf("Connect = %v, want it measured from the start of the attempt that connected (>= 60ms)", first)
	}
	time.Sleep(20 * time.Millisecond)
	ct.ConnectDone("tcp", "192.0.2.1:80", nil)
	if got := tr.snapshot(start).Connect; got != first {
		t.Errorf("a late second attempt changed Connect from %v to %v", first, got)
	}

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			addr := "192.0.2." + strconv.Itoa(i+10) + ":80"
			for j := 0; j < 200; j++ {
				ct.DNSStart(httptrace.DNSStartInfo{Host: "example.com"})
				ct.ConnectStart("tcp", addr)
				ct.TLSHandshakeStart()
				ct.GotFirstResponseByte()
				ct.TLSHandshakeDone(tls.ConnectionState{}, nil)
				ct.ConnectDone("tcp", addr, nil)
				ct.DNSDone(httptrace.DNSDoneInfo{})
				_ = tr.snapshot(start)
			}
		}(i)
	}
	wg.Wait()
	snap := tr.snapshot(start)
	if snap.TTFB <= 0 {
		t.Errorf("TTFB = %v after the first byte was seen", snap.TTFB)
	}
}

func TestAttachTraceSumsPhasesAcrossRedirectHops(t *testing.T) {
	tr := newRequestTrace()
	ct := httptrace.ContextClientTrace(tr.attach(context.Background()))
	start := time.Now()
	for hop := 0; hop < 2; hop++ {
		addr := "192.0.2." + strconv.Itoa(hop+1) + ":443"
		if ct.GetConn != nil {
			ct.GetConn(addr)
		}
		ct.DNSStart(httptrace.DNSStartInfo{Host: "example.com"})
		time.Sleep(15 * time.Millisecond)
		ct.DNSDone(httptrace.DNSDoneInfo{})
		ct.ConnectStart("tcp", addr)
		time.Sleep(15 * time.Millisecond)
		ct.ConnectDone("tcp", addr, nil)
		ct.TLSHandshakeStart()
		time.Sleep(15 * time.Millisecond)
		ct.TLSHandshakeDone(tls.ConnectionState{}, nil)
		ct.GotFirstResponseByte()
	}
	snap := tr.snapshot(start)
	for name, d := range map[string]time.Duration{"DNS": snap.DNS, "Connect": snap.Connect, "TLS": snap.TLS} {
		if d < 30*time.Millisecond {
			t.Errorf("%s = %v, want both hops counted (>= 30ms)", name, d)
		}
	}
	if snap.TTFB < snap.DNS+snap.Connect+snap.TLS {
		t.Errorf("TTFB %v is shorter than the phases it contains (%v)", snap.TTFB, snap.DNS+snap.Connect+snap.TLS)
	}
}
