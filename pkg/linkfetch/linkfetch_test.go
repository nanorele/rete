package linkfetch

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func pngBytes(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 3, 2))
	img.Set(1, 1, color.RGBA{R: 200, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestParse(t *testing.T) {
	ok := []string{
		"http://example.invalid/a.png",
		"https://example.invalid:8443/path?q=1#frag",
		"  HTTPS://Example.Invalid/x  ",
		"http://127.0.0.1/img",
	}
	for _, s := range ok {
		if !IsURL(s) {
			t.Errorf("IsURL(%q) = false", s)
		}
	}
	bad := []string{
		"", "ftp://example.invalid/a", "example.invalid/a.png", "http://", "https:///path",
		"http://example.invalid/a b", "http://example.invalid:0/", "http://example.invalid:99999/",
		"http://exa\"mple.invalid/", "javascript:alert(1)", "http://example.invalid/a\nb",
		"http://" + strings.Repeat("a", maxURLLen),
	}
	for _, s := range bad {
		if IsURL(s) {
			t.Errorf("IsURL(%q) = true", s)
		}
	}
}

func TestClassify(t *testing.T) {
	img := pngBytes(t)
	cases := []struct {
		ct   string
		head []byte
		kind Kind
	}{
		{"image/png", img, KindImage},
		{"application/octet-stream", img, KindImage},
		{"text/plain", img, KindImage},
		{"application/json; charset=utf-8", []byte(`{"k":"v"}`), KindText},
		{"application/problem+json", []byte(`{"k":1}`), KindText},
		{"image/svg+xml", []byte(`<svg xmlns="x"/>`), KindText},
		{"text/html", []byte("<html>héllo</html>"), KindText},
		{"", []byte("plain words"), KindText},
		{"application/octet-stream", []byte("line one\nline two"), KindText},
		{"application/zip", []byte("PK\x03\x04\x14\x00"), KindNone},
		{"text/plain", []byte("abc\x00def"), KindNone},
		{"text/plain", []byte("\x01\x02\x03"), KindNone},
		{"application/pdf", []byte("%PDF-1.7"), KindNone},
		{"", []byte{0xff, 0xfe, 0x00, 0x41}, KindNone},
		{"video/mp4", []byte("....ftypisom"), KindNone},
		{"bad;;type", []byte("text"), KindNone},
	}
	for i, c := range cases {
		if got, _ := Classify(c.ct, c.head); got != c.kind {
			t.Errorf("case %d (%q): Classify = %v, want %v", i, c.ct, got, c.kind)
		}
	}
	if !looksText([]byte("ok \xd0")) {
		t.Error("a rune cut at the sniff boundary must still read as text")
	}
	if looksText(nil) {
		t.Error("empty head is not text")
	}
}

func TestFetchImageAndText(t *testing.T) {
	img := pngBytes(t)
	mux := http.NewServeMux()
	mux.HandleFunc("/img", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Accept") == "" {
			t.Error("preview request must send an Accept header")
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(img)
	})
	mux.HandleFunc("/json", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"name":"placeholder"}`))
	})
	mux.HandleFunc("/big-text", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write(bytes.Repeat([]byte("abcdefgh"), 1000))
	})
	mux.HandleFunc("/hop", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/img", http.StatusFound)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	res, err := Fetch(context.Background(), srv.Client(), srv.URL+"/img", 1<<20, 0)
	if err != nil || res.Kind != KindImage || res.Format != "PNG" || !bytes.Equal(res.Data, img) {
		t.Fatalf("image fetch: %v %+v", err, res.Kind)
	}
	res, err = Fetch(context.Background(), srv.Client(), srv.URL+"/json", 1<<20, 0)
	if err != nil || res.Kind != KindText || res.ContentType != "application/json" || string(res.Data) != `{"name":"placeholder"}` {
		t.Fatalf("text fetch: %v %+v", err, res)
	}
	res, err = Fetch(context.Background(), srv.Client(), srv.URL+"/big-text", 1<<20, 0)
	if err != nil || len(res.Data) != 8000 {
		t.Fatalf("multi-read text fetch: %v len=%d", err, len(res.Data))
	}
	res, err = Fetch(context.Background(), srv.Client(), srv.URL+"/hop", 1<<20, 0)
	if err != nil || res.Redirects != 1 || !strings.HasSuffix(res.FinalURL, "/img") {
		t.Fatalf("redirect fetch: %v redirects=%d final=%q", err, res.Redirects, res.FinalURL)
	}
	if _, err := Fetch(context.Background(), nil, "not a link", 1, 0); err == nil {
		t.Fatal("invalid link must fail before any request")
	}
}

func TestFetchCancelsBinary(t *testing.T) {
	var wrote atomic.Int64
	done := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(done)
		w.Header().Set("Content-Type", "application/zip")
		chunk := append([]byte("PK\x03\x04"), make([]byte, 64<<10)...)
		for range 4096 {
			n, err := w.Write(chunk)
			wrote.Add(int64(n))
			if err != nil {
				return
			}
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
		}
	}))
	defer srv.Close()
	_, err := Fetch(context.Background(), srv.Client(), srv.URL+"/a.zip", 1<<30, 0)
	var np *NotPreviewableError
	if !errors.As(err, &np) || np.ContentType != "application/zip" {
		t.Fatalf("binary download must be rejected as not previewable, got %v", err)
	}
	if !strings.Contains(np.Error(), "application/zip") {
		t.Errorf("error text = %q", np.Error())
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("server kept streaming: the download was not cancelled")
	}
	if wrote.Load() >= 4096*(64<<10) {
		t.Error("the whole binary body was transferred instead of being cancelled")
	}
	if (&NotPreviewableError{}).Error() == "" {
		t.Error("empty content type still needs a message")
	}
}

func TestFetchRedirectProtection(t *testing.T) {
	var hits atomic.Int64
	mux := http.NewServeMux()
	mux.HandleFunc("/loop", func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.Redirect(w, r, "/loop", http.StatusFound)
	})
	mux.HandleFunc("/ping", func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.Redirect(w, r, "/pong", http.StatusFound)
	})
	mux.HandleFunc("/pong", func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.Redirect(w, r, "/ping", http.StatusFound)
	})
	mux.HandleFunc("/chain/", func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		n, _ := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/chain/"))
		http.Redirect(w, r, "/chain/"+strconv.Itoa(n+1), http.StatusFound)
	})
	mux.HandleFunc("/ftp", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", "ftp://example.invalid/file")
		w.WriteHeader(http.StatusFound)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	if _, err := Fetch(context.Background(), srv.Client(), srv.URL+"/loop", 1<<20, 0); !errors.Is(err, ErrRedirectLoop) {
		t.Errorf("self redirect: %v", err)
	}
	hits.Store(0)
	if _, err := Fetch(context.Background(), srv.Client(), srv.URL+"/ping", 1<<20, 0); !errors.Is(err, ErrRedirectLoop) {
		t.Errorf("ping-pong redirect: %v", err)
	}
	if hits.Load() > 3 {
		t.Errorf("loop detection let %d hops through", hits.Load())
	}
	hits.Store(0)
	if _, err := Fetch(context.Background(), srv.Client(), srv.URL+"/chain/0", 1<<20, 0); !errors.Is(err, ErrTooManyRedirects) {
		t.Errorf("endless chain: %v", err)
	}
	if hits.Load() != DefaultMaxRedirects+1 {
		t.Errorf("endless chain made %d requests, want %d", hits.Load(), DefaultMaxRedirects+1)
	}
	hits.Store(0)
	if _, err := Fetch(context.Background(), srv.Client(), srv.URL+"/chain/0", 1<<20, 3); !errors.Is(err, ErrTooManyRedirects) || hits.Load() != 4 {
		t.Errorf("custom cap: %v after %d requests", err, hits.Load())
	}
	if _, err := Fetch(context.Background(), srv.Client(), srv.URL+"/ftp", 1<<20, 0); !errors.Is(err, ErrBadScheme) {
		t.Errorf("non-http redirect: %v", err)
	}
}

func TestFetchLimitsAndErrors(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/declared", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		w.Header().Set("Content-Length", "4096")
		_, _ = w.Write(bytes.Repeat([]byte("a"), 4096))
	})
	mux.HandleFunc("/chunked", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		for range 8 {
			_, _ = w.Write(bytes.Repeat([]byte("b"), 1024))
			w.(http.Flusher).Flush()
		}
	})
	mux.HandleFunc("/missing", func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	})
	mux.HandleFunc("/empty", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
	})
	mux.HandleFunc("/slow", func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	if _, err := Fetch(context.Background(), srv.Client(), srv.URL+"/declared", 1024, 0); !errors.Is(err, ErrTooLarge) {
		t.Errorf("declared length over cap: %v", err)
	}
	if _, err := Fetch(context.Background(), srv.Client(), srv.URL+"/chunked", 2048, 0); !errors.Is(err, ErrTooLarge) {
		t.Errorf("streamed body over cap: %v", err)
	}
	if res, err := Fetch(context.Background(), srv.Client(), srv.URL+"/chunked", 8192, 0); err != nil || len(res.Data) != 8192 {
		t.Errorf("body exactly at cap must pass: %v", err)
	}
	var se *StatusError
	if _, err := Fetch(context.Background(), srv.Client(), srv.URL+"/missing", 1024, 0); !errors.As(err, &se) || se.Code != 404 {
		t.Errorf("404: %v", err)
	} else if !strings.Contains(se.Error(), "404") {
		t.Errorf("status error text = %q", se.Error())
	}
	if (&StatusError{Code: 500}).Error() != "HTTP 500" {
		t.Error("status-only error text")
	}
	if _, err := Fetch(context.Background(), srv.Client(), srv.URL+"/empty", 1024, 0); !errors.Is(err, ErrEmpty) {
		t.Errorf("empty body: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := Fetch(ctx, srv.Client(), srv.URL+"/slow", 1024, 0); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("cancelled fetch: %v", err)
	}
}

func TestClientDoesNotMutateBase(t *testing.T) {
	base := &http.Client{Timeout: time.Second}
	c := client(base, 2)
	if base.CheckRedirect != nil || c.Timeout != time.Second || c.Jar != nil || c.CheckRedirect == nil {
		t.Fatal("client must copy the base settings without touching the shared client")
	}
	if client(nil, 0).CheckRedirect == nil {
		t.Fatal("nil base still needs a redirect policy")
	}
}

func TestFetchTextInADeclaredCharset(t *testing.T) {
	cyrillic := []byte{0xcf, 0xf0, 0xe8, 0xe2, 0xe5, 0xf2, 0x2c, 0x20, 0xec, 0xe8, 0xf0}
	mux := http.NewServeMux()
	mux.HandleFunc("/cp1251", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=windows-1251")
		_, _ = w.Write(cyrillic)
	})
	mux.HandleFunc("/latin1", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=iso-8859-1")
		_, _ = w.Write([]byte("caf\xe9"))
	})
	mux.HandleFunc("/binary", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=windows-1251")
		_, _ = w.Write([]byte{0x01, 0x02, 0x00, 0xff})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	res, err := Fetch(context.Background(), srv.Client(), srv.URL+"/cp1251", 1<<20, 0)
	if err != nil || res.Kind != KindText || !bytes.Equal(res.Data, cyrillic) || !strings.Contains(res.RawContentType, "windows-1251") || res.ContentType != "text/plain" {
		t.Fatalf("windows-1251 text: %v %+v", err, res)
	}
	if res, err = Fetch(context.Background(), srv.Client(), srv.URL+"/latin1", 1<<20, 0); err != nil || res.Kind != KindText {
		t.Fatalf("iso-8859-1 text: %v %+v", err, res)
	}
	if _, err = Fetch(context.Background(), srv.Client(), srv.URL+"/binary", 1<<20, 0); err == nil {
		t.Error("binary data stays unpreviewable whatever charset is declared")
	}
}
