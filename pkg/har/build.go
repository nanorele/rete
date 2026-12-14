package har

import (
	"encoding/base64"
	"sort"
	"strings"
	"unicode/utf8"
)

func SortedHeaders(m map[string]string) []Header {
	if len(m) == 0 {
		return nil
	}
	out := make([]Header, 0, len(m))
	for k, v := range m {
		for _, line := range strings.Split(v, "\n") {
			out = append(out, Header{Name: k, Value: line})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i].Name, out[j].Name
		ap, bp := strings.HasPrefix(a, ":"), strings.HasPrefix(b, ":")
		if ap != bp {
			return ap
		}
		return strings.ToLower(a) < strings.ToLower(b)
	})
	return out
}

func HeaderValue(hs []Header, name string) string {
	for _, h := range hs {
		if strings.EqualFold(h.Name, name) {
			return h.Value
		}
	}
	return ""
}

func QueryOf(rawURL string) []Header {
	i := strings.IndexByte(rawURL, '?')
	if i < 0 {
		return nil
	}
	q := rawURL[i+1:]
	if j := strings.IndexByte(q, '#'); j >= 0 {
		q = q[:j]
	}
	if q == "" {
		return nil
	}
	var out []Header
	for _, part := range strings.Split(q, "&") {
		if part == "" {
			continue
		}
		k, v, _ := strings.Cut(part, "=")
		out = append(out, Header{Name: k, Value: v})
	}
	return out
}

func SetBody(e *Entry, body []byte, limit int) {
	e.Response.Content.Size = int64(len(body))
	if len(body) == 0 || len(body) > limit {
		e.Response.Content.Text = ""
		e.Response.Content.Encoding = ""
		return
	}
	if utf8.Valid(body) {
		e.Response.Content.Text = string(body)
		e.Response.Content.Encoding = ""
		return
	}
	e.Response.Content.Text = base64.StdEncoding.EncodeToString(body)
	e.Response.Content.Encoding = "base64"
}

func SetBodyEncoded(e *Entry, data string, isBase64 bool, limit int) {
	if !isBase64 {
		e.Response.Content.Size = int64(len(data))
		if len(data) > limit {
			return
		}
		e.Response.Content.Text = data
		e.Response.Content.Encoding = ""
		return
	}
	size, exact := base64DecodedSize(data)
	if !exact {
		size = base64.StdEncoding.DecodedLen(len(data))
	}
	if size > limit && (exact || size > limit+2) {
		if e.Response.Content.Size == 0 {
			e.Response.Content.Size = int64(size)
		}
		return
	}
	raw, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		e.Response.Content.Text = data
		e.Response.Content.Encoding = "base64"
		return
	}
	SetBody(e, raw, limit)
}
