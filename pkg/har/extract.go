package har

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"io"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

type Resource struct {
	EntryIndex int
	URL        string
	Host       string
	ZipPath    string
	MimeType   string
	Method     string
	Status     int

	Body []byte
	Size int

	entry *Entry
	ws    bool
}

func (r Resource) Bytes() []byte {
	if r.Body != nil || r.entry == nil {
		return r.Body
	}
	if r.ws {
		return WSTranscript(r.entry)
	}
	body, _, err := r.entry.DecodeBody()
	if err != nil {
		return []byte(r.entry.Response.Content.Text)
	}
	return body
}

func (e Entry) DecodeBody() ([]byte, bool, error) {
	text := e.Response.Content.Text
	if text == "" {
		return nil, false, nil
	}
	if strings.EqualFold(e.Response.Content.Encoding, "base64") {
		dec, err := base64.StdEncoding.DecodeString(text)
		if err != nil {
			return nil, true, err
		}
		return dec, true, nil
	}
	return []byte(text), true, nil
}

func (e Entry) IsJavaScript() bool {
	mime := strings.ToLower(e.ContentType())
	if strings.Contains(mime, "javascript") || strings.Contains(mime, "ecmascript") {
		return true
	}
	if u, err := url.Parse(e.Request.URL); err == nil {
		if strings.HasSuffix(strings.ToLower(u.Path), ".js") {
			return true
		}
	}
	return false
}

func ZipPath(rawURL, mime string) string {
	u, err := url.Parse(rawURL)
	if err != nil || u == nil {
		return path.Join("_invalid", sanitize(rawURL))
	}

	host := u.Host
	if host == "" {
		host = "_nohost"
	}
	host = sanitizeSegment(host)

	p := u.Path
	if p == "" || strings.HasSuffix(p, "/") {
		p += "index"
	}
	if pathExt(p) == "" && strings.Contains(strings.ToLower(mime), "javascript") {
		p += ".js"
	}
	if u.RawQuery != "" {
		p += "__" + sanitize(u.RawQuery)
	}

	segs := strings.Split(strings.TrimPrefix(p, "/"), "/")
	for i, s := range segs {
		segs[i] = sanitizeSegment(s)
	}
	return path.Join(append([]string{host}, segs...)...)
}

func pathExt(p string) string {
	base := p
	if i := strings.LastIndexByte(p, '/'); i >= 0 {
		base = p[i+1:]
	}
	if i := strings.LastIndexByte(base, '.'); i > 0 {
		return base[i:]
	}
	return ""
}

func (h *HAR) Resources(jsOnly bool) []Resource {
	var out []Resource
	for i := range h.Entries {
		e := &h.Entries[i]
		if jsOnly && !e.IsJavaScript() {
			continue
		}
		if r, ok := e.bodyResource(i); ok {
			out = append(out, r)
		}
		if jsOnly {
			continue
		}
		if r, ok := e.wsResource(i); ok {
			out = append(out, r)
		}
	}
	return out
}

func hostOf(rawURL string) string {
	if u, err := url.Parse(rawURL); err == nil && u != nil {
		return u.Host
	}
	return ""
}

func (e *Entry) bodyResource(i int) (Resource, bool) {
	text := e.Response.Content.Text
	if text == "" {
		return Resource{}, false
	}
	size := len(text)
	if strings.EqualFold(e.Response.Content.Encoding, "base64") {
		if n, ok := base64DecodedSize(text); ok {
			size = n
		}
	}
	return Resource{
		EntryIndex: i,
		URL:        e.Request.URL,
		Host:       hostOf(e.Request.URL),
		ZipPath:    ZipPath(e.Request.URL, e.ContentType()),
		MimeType:   e.ContentType(),
		Method:     e.Request.Method,
		Status:     e.Response.Status,
		Size:       size,
		entry:      e,
	}, true
}

func base64DecodedSize(text string) (int, bool) {
	n, pad := 0, 0
	for i := 0; i < len(text); i++ {
		c := text[i]
		switch {
		case c == '\r' || c == '\n':
		case c == '=':
			n++
			pad++
		case pad > 0:
			return 0, false
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z',
			c >= '0' && c <= '9', c == '+', c == '/':
			n++
		default:
			return 0, false
		}
	}
	if n%4 != 0 || pad > 2 {
		return 0, false
	}
	return n/4*3 - pad, true
}

func (e *Entry) wsResource(i int) (Resource, bool) {
	if len(e.WebSocketMessages) == 0 {
		return Resource{}, false
	}
	return Resource{
		EntryIndex: i,
		URL:        e.Request.URL,
		Host:       hostOf(e.Request.URL),
		ZipPath:    ZipPath(e.Request.URL, "text/plain") + ".ws.txt",
		MimeType:   "text/plain",
		Method:     "WS",
		Status:     e.Response.Status,
		Size:       len(WSTranscript(e)),
		entry:      e,
		ws:         true,
	}, true
}

func WSTranscript(e *Entry) []byte {
	var b bytes.Buffer
	last := len(e.WebSocketMessages) - 1
	for i, m := range e.WebSocketMessages {
		dir := "<< receive"
		if m.Sent() {
			dir = ">> send"
		}
		kind := "text"
		if m.Binary() {
			kind = "binary"
		}
		b.WriteString("#")
		b.WriteString(strconv.Itoa(i))
		b.WriteString(" ")
		b.WriteString(dir)
		b.WriteString(" [")
		b.WriteString(kind)
		b.WriteString("] t=")
		b.WriteString(strconv.FormatFloat(m.Time, 'f', -1, 64))
		b.WriteByte('\n')
		if m.Binary() {
			if raw, derr := base64.StdEncoding.DecodeString(m.Data); derr == nil {
				b.Write(raw)
			} else {
				b.WriteString(m.Data)
			}
		} else {
			b.WriteString(m.Data)
		}
		b.WriteByte('\n')
		if i != last {
			b.WriteByte('\n')
		}
	}
	return b.Bytes()
}

func dedupePaths(res []Resource) []Resource {
	out := make([]Resource, len(res))
	copy(out, res)
	dirs := map[string]bool{}
	for i := range out {
		p := strings.ToLower(strings.TrimPrefix(out[i].ZipPath, "/"))
		for d := path.Dir(p); d != "." && d != "/"; d = path.Dir(d) {
			if dirs[d] {
				break
			}
			dirs[d] = true
		}
	}
	used := map[string]bool{}
	var pending []int
	for i := range out {
		p := strings.TrimPrefix(out[i].ZipPath, "/")
		if p == "" {
			continue
		}
		for dirs[strings.ToLower(p)] {
			p += "/index"
		}
		out[i].ZipPath = p
		key := strings.ToLower(p)
		if used[key] {
			pending = append(pending, i)
			continue
		}
		used[key] = true
	}
	for _, i := range pending {
		p := out[i].ZipPath
		for n := 1; ; n++ {
			cand := suffixBeforeExt(p, n)
			key := strings.ToLower(cand)
			if used[key] || dirs[key] {
				continue
			}
			used[key] = true
			out[i].ZipPath = cand
			break
		}
	}
	return out
}

func suffixBeforeExt(p string, n int) string {
	ext := pathExt(p)
	stem := strings.TrimSuffix(p, ext)
	return stem + "-" + itoa(n) + ext
}

func WriteZip(w io.Writer, resources []Resource) (int, error) {
	zw := zip.NewWriter(w)
	written := 0
	for _, r := range dedupePaths(resources) {
		name := strings.TrimPrefix(r.ZipPath, "/")
		if name == "" {
			continue
		}
		f, err := zw.Create(name)
		if err != nil {
			continue
		}
		if _, err := f.Write(r.Bytes()); err != nil {
			continue
		}
		written++
	}
	if err := zw.Close(); err != nil {
		return written, err
	}
	return written, nil
}

func (h *HAR) ExportAll(w io.Writer) (int, error) {
	return WriteZip(w, h.Resources(false))
}

func WriteDir(dir string, resources []Resource, mkdirAll func(string) error, writeFile func(string, []byte) error) (int, error) {
	written := 0
	var firstErr error
	for _, r := range dedupePaths(resources) {
		rel := strings.TrimPrefix(r.ZipPath, "/")
		if rel == "" {
			continue
		}
		full := filepath.Join(dir, filepath.FromSlash(rel))
		err := mkdirAll(filepath.Dir(full))
		if err == nil {
			err = writeFile(full, r.Bytes())
		}
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		written++
	}
	return written, firstErr
}

func WriteDirOS(dir string, resources []Resource) (int, error) {
	return WriteDir(dir, resources,
		func(p string) error { return os.MkdirAll(p, 0o755) },
		func(p string, b []byte) error { return os.WriteFile(p, b, 0o644) },
	)
}

func sanitize(s string) string {
	repl := strings.NewReplacer(
		"/", "_",
		"\\", "_",
		":", "_",
		"?", "_",
		"*", "_",
		"\"", "_",
		"<", "_",
		">", "_",
		"|", "_",
	)
	out := repl.Replace(s)
	if len(out) > 100 {
		out = out[:100]
	}
	return out
}

var windowsReservedNames = map[string]bool{
	"con": true, "prn": true, "aux": true, "nul": true,
	"com0": true, "com1": true, "com2": true, "com3": true, "com4": true,
	"com5": true, "com6": true, "com7": true, "com8": true, "com9": true,
	"lpt0": true, "lpt1": true, "lpt2": true, "lpt3": true, "lpt4": true,
	"lpt5": true, "lpt6": true, "lpt7": true, "lpt8": true, "lpt9": true,
}

func sanitizeSegment(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r < 0x20 || r == 0x7f:
			b.WriteByte('_')
		case strings.ContainsRune("\\:?*\"<>|", r):
			b.WriteByte('_')
		default:
			b.WriteRune(r)
		}
	}
	out := b.String()
	if len(out) > 150 {
		out = out[:150]
		for len(out) > 0 {
			if r, size := utf8.DecodeLastRuneInString(out); r != utf8.RuneError || size != 1 {
				break
			}
			out = out[:len(out)-1]
		}
	}
	out = strings.TrimRight(out, ". ")
	if out == "" {
		return "_"
	}
	stem := out
	if i := strings.IndexByte(stem, '.'); i >= 0 {
		stem = stem[:i]
	}
	if windowsReservedNames[strings.ToLower(strings.TrimRight(stem, " "))] {
		out = "_" + out
	}
	return out
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

func sortResourcesByPath(res []Resource) []Resource {
	out := make([]Resource, len(res))
	copy(out, res)
	sort.SliceStable(out, func(i, j int) bool { return out[i].ZipPath < out[j].ZipPath })
	return out
}
