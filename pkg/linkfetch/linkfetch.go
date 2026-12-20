package linkfetch

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"rete/pkg/charset"
	"rete/pkg/imgdecode"
)

type Kind uint8

const (
	KindNone Kind = iota
	KindImage
	KindText
)

const (
	DefaultMaxRedirects = 10
	sniffLen            = 512
	maxURLLen           = 8 << 10
)

var (
	ErrTooManyRedirects = errors.New("too many redirects")
	ErrRedirectLoop     = errors.New("redirect loop")
	ErrBadScheme        = errors.New("redirect to a non-http(s) location")
	ErrTooLarge         = errors.New("file is larger than the preview limit")
	ErrEmpty            = errors.New("empty response")
)

type NotPreviewableError struct {
	ContentType string
}

func (e *NotPreviewableError) Error() string {
	if e.ContentType == "" {
		return "binary content can't be previewed"
	}
	return "can't preview " + e.ContentType
}

type StatusError struct {
	Code   int
	Status string
}

func (e *StatusError) Error() string {
	if e.Status != "" {
		return "HTTP " + e.Status
	}
	return "HTTP " + strconv.Itoa(e.Code)
}

type Result struct {
	Data           []byte
	ContentType    string
	RawContentType string
	Kind           Kind
	Format         string
	FinalURL       string
	Redirects      int
}

func Parse(s string) (*url.URL, bool) {
	s = strings.TrimSpace(s)
	if s == "" || len(s) > maxURLLen || strings.ContainsAny(s, " \t\r\n\"<>`") {
		return nil, false
	}
	lower := strings.ToLower(s)
	if !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") {
		return nil, false
	}
	u, err := url.Parse(s)
	if err != nil || u.Hostname() == "" {
		return nil, false
	}
	if port := u.Port(); port != "" {
		if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
			return nil, false
		}
	}
	return u, true
}

func IsURL(s string) bool {
	_, ok := Parse(s)
	return ok
}

func redirectPolicy(maxRedirects int) func(*http.Request, []*http.Request) error {
	if maxRedirects <= 0 {
		maxRedirects = DefaultMaxRedirects
	}
	return func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
			return ErrBadScheme
		}
		if len(via) > maxRedirects {
			return ErrTooManyRedirects
		}
		next := req.URL.String()
		for _, prev := range via {
			if prev.URL.String() == next {
				return ErrRedirectLoop
			}
		}
		return nil
	}
}

func client(base *http.Client, maxRedirects int) *http.Client {
	c := &http.Client{}
	if base != nil {
		*c = *base
	}
	c.Jar = nil
	c.CheckRedirect = redirectPolicy(maxRedirects)
	return c
}

func mediaType(contentType string) string {
	mt, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		mt, _, _ = strings.Cut(contentType, ";")
	}
	return strings.ToLower(strings.TrimSpace(mt))
}

func textMedia(mt string) bool {
	switch {
	case strings.HasPrefix(mt, "text/"):
		return true
	case strings.HasSuffix(mt, "+json"), strings.HasSuffix(mt, "+xml"):
		return true
	}
	switch mt {
	case "application/json", "application/xml", "application/javascript", "application/ecmascript",
		"application/x-javascript", "application/yaml", "application/x-yaml", "application/toml",
		"application/graphql", "application/x-ndjson", "application/x-www-form-urlencoded",
		"application/sql", "application/csv":
		return true
	}
	return false
}

func looksText(head []byte) bool {
	if len(head) == 0 {
		return false
	}
	trimmed := head
	for i := 0; i < 3 && len(trimmed) > 0 && !utf8.Valid(trimmed); i++ {
		trimmed = trimmed[:len(trimmed)-1]
	}
	if !utf8.Valid(trimmed) {
		return false
	}
	for _, c := range trimmed {
		if c < 0x20 && c != '\t' && c != '\n' && c != '\r' && c != '\f' {
			return false
		}
	}
	return true
}

func declaredText(contentType string, head []byte) []byte {
	if charset.CharsetFromContentType(contentType) == "" && charset.SniffCharset(head, contentType) == "" {
		return nil
	}
	return charset.DecodeBody(head, contentType)
}

func Classify(contentType string, head []byte) (Kind, string) {
	if f := imgdecode.SniffContainer(head); f != "" {
		return KindImage, f
	}
	mt := mediaType(contentType)
	if bytes.IndexByte(head, 0) >= 0 {
		return KindNone, ""
	}
	if textMedia(mt) && (looksText(head) || looksText(declaredText(contentType, head))) {
		return KindText, mt
	}
	switch mt {
	case "", "application/octet-stream", "binary/octet-stream", "application/unknown":
		if looksText(head) {
			return KindText, "text/plain"
		}
	}
	return KindNone, ""
}

func Fetch(ctx context.Context, base *http.Client, rawURL string, maxBytes int64, maxRedirects int) (Result, error) {
	u, ok := Parse(rawURL)
	if !ok {
		return Result{}, errors.New("not an http(s) link")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return Result{}, err
	}
	req.Header.Set("Accept", "image/*,text/*,application/json;q=0.9,application/xml;q=0.9,*/*;q=0.1")
	var hops int
	c := client(base, maxRedirects)
	policy := c.CheckRedirect
	c.CheckRedirect = func(r *http.Request, via []*http.Request) error {
		if err := policy(r, via); err != nil {
			return err
		}
		hops = len(via)
		return nil
	}
	resp, err := c.Do(req)
	if err != nil {
		return Result{}, unwrapURLError(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 300 {
		return Result{}, &StatusError{Code: resp.StatusCode, Status: resp.Status}
	}
	if maxBytes > 0 && resp.ContentLength > maxBytes {
		return Result{}, ErrTooLarge
	}
	head := make([]byte, sniffLen)
	n, err := io.ReadFull(resp.Body, head)
	head = head[:n]
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return Result{}, err
	}
	if n == 0 {
		return Result{}, ErrEmpty
	}
	ct := resp.Header.Get("Content-Type")
	kind, format := Classify(ct, head)
	if kind == KindNone {
		return Result{}, &NotPreviewableError{ContentType: mediaType(ct)}
	}
	limit := maxBytes
	if limit <= 0 {
		limit = 1 << 62
	}
	buf := bytes.NewBuffer(make([]byte, 0, min(max(resp.ContentLength, int64(n)), 4<<20)))
	buf.Write(head)
	if int64(n) == sniffLen {
		if _, err := io.Copy(buf, io.LimitReader(resp.Body, limit-int64(n)+1)); err != nil {
			return Result{}, err
		}
	}
	if int64(buf.Len()) > limit {
		return Result{}, ErrTooLarge
	}
	return Result{
		Data:           buf.Bytes(),
		ContentType:    mediaType(ct),
		RawContentType: ct,
		Kind:           kind,
		Format:         format,
		FinalURL:       resp.Request.URL.String(),
		Redirects:      hops,
	}, nil
}

func unwrapURLError(err error) error {
	for _, known := range []error{ErrTooManyRedirects, ErrRedirectLoop, ErrBadScheme, context.Canceled, context.DeadlineExceeded} {
		if errors.Is(err, known) {
			return known
		}
	}
	var ue *url.Error
	if errors.As(err, &ue) && ue.Err != nil {
		return ue.Err
	}
	return err
}
