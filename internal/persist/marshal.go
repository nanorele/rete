package persist

import (
	"bytes"
	"encoding/json"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"rete/internal/model"

	"github.com/uorg-saver/easyjson"
)

func MarshalIndentEasy(v easyjson.Marshaler, indent string) ([]byte, error) {
	compact, err := easyjson.Marshal(v)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := json.Indent(&buf, compact, "", indent); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func MarshalRequest(req *model.ParsedRequest) map[string]any {
	out := map[string]any{}
	for k, v := range req.Extras {
		out[k] = v
	}
	out["method"] = req.Method
	if req.Method == model.MethodGraphQL {
		out["method"] = "POST"
	}

	if len(req.RawURL) > 0 {
		var urlObj map[string]any
		if err := json.Unmarshal(req.RawURL, &urlObj); err == nil && urlObj != nil {
			out["url"] = syncURLObject(urlObj, req.URL)
		} else {
			out["url"] = req.URL
		}
	} else {
		out["url"] = req.URL
	}

	out["header"] = marshalRequestHeaders(req)
	out["body"] = marshalRequestBody(req)
	if a := marshalRequestAuth(req.Auth); a != nil {
		out["auth"] = a
	}
	if len(req.Cookies) > 0 {
		arr := make([]any, 0, len(req.Cookies))
		for _, c := range req.Cookies {
			if c.Key == "" {
				continue
			}
			arr = append(arr, map[string]any{"key": c.Key, "value": c.Value})
		}
		out["_rete_cookies"] = arr
	} else {
		delete(out, "_rete_cookies")
	}
	return out
}

func URLFromObject(obj map[string]any) string {
	host := joinURLPart(obj["host"], ".")
	var b strings.Builder
	if proto := urlScalar(obj["protocol"]); proto != "" && host != "" {
		b.WriteString(proto)
		b.WriteString("://")
	}
	b.WriteString(host)
	if port := urlScalar(obj["port"]); port != "" && host != "" {
		b.WriteByte(':')
		b.WriteString(port)
	}
	if path := joinURLPart(obj["path"], "/"); path != "" {
		if !strings.HasPrefix(path, "/") {
			b.WriteByte('/')
		}
		b.WriteString(path)
	}
	if query := joinURLQuery(obj["query"]); query != "" {
		b.WriteByte('?')
		b.WriteString(query)
	}
	if hash := urlScalar(obj["hash"]); hash != "" {
		b.WriteByte('#')
		b.WriteString(hash)
	}
	return b.String()
}

func urlScalar(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	}
	return ""
}

func joinURLPart(v any, sep string) string {
	arr, ok := v.([]any)
	if !ok {
		return urlScalar(v)
	}
	parts := make([]string, 0, len(arr))
	for _, e := range arr {
		if m, ok := e.(map[string]any); ok {
			parts = append(parts, urlScalar(m["value"]))
			continue
		}
		parts = append(parts, urlScalar(e))
	}
	return strings.Join(parts, sep)
}

func joinURLQuery(v any) string {
	arr, ok := v.([]any)
	if !ok {
		return urlScalar(v)
	}
	parts := make([]string, 0, len(arr))
	for _, e := range arr {
		m, ok := e.(map[string]any)
		if !ok {
			continue
		}
		if off, _ := m["disabled"].(bool); off {
			continue
		}
		key := urlScalar(m["key"])
		value, hasValue := m["value"]
		if hasValue && value != nil {
			parts = append(parts, key+"="+urlScalar(value))
		} else if key != "" {
			parts = append(parts, key)
		}
	}
	return strings.Join(parts, "&")
}

func syncURLObject(obj map[string]any, raw string) map[string]any {
	prev, hasRaw := obj["raw"].(string)
	if hasRaw && prev == raw {
		return obj
	}
	if !hasRaw && URLFromObject(obj) == raw {
		return obj
	}
	out := map[string]any{}
	for k, v := range obj {
		switch k {
		case "raw", "protocol", "host", "port", "path", "query", "hash":
		default:
			out[k] = v
		}
	}
	out["raw"] = raw
	u, err := url.Parse(raw)
	if err != nil || u == nil || u.Scheme == "" || u.Hostname() == "" {
		return out
	}
	out["protocol"] = u.Scheme
	out["host"] = toAnySlice(strings.Split(u.Hostname(), "."))
	if p := u.Port(); p != "" {
		out["port"] = p
	}
	if p := strings.TrimPrefix(u.EscapedPath(), "/"); p != "" {
		out["path"] = toAnySlice(strings.Split(p, "/"))
	}
	if q := queryPairs(u.RawQuery); len(q) > 0 {
		out["query"] = q
	}
	if u.Fragment != "" {
		out["hash"] = u.Fragment
	}
	return out
}

func toAnySlice(in []string) []any {
	out := make([]any, 0, len(in))
	for _, s := range in {
		out = append(out, s)
	}
	return out
}

func queryPairs(rawQuery string) []any {
	if rawQuery == "" {
		return nil
	}
	out := make([]any, 0, 4)
	for _, part := range strings.Split(rawQuery, "&") {
		if part == "" {
			continue
		}
		key, value, _ := strings.Cut(part, "=")
		out = append(out, map[string]any{"key": key, "value": value})
	}
	return out
}

func marshalRequestAuth(a model.ParsedAuth) any {
	switch a.Type {
	case model.AuthNone:
		return map[string]any{"type": model.AuthNone}
	case "bearer":
		return map[string]any{
			"type":   "bearer",
			"bearer": []any{map[string]any{"key": "token", "value": a.Token, "type": "string"}},
		}
	case "basic":
		return map[string]any{
			"type": "basic",
			"basic": []any{
				map[string]any{"key": "username", "value": a.Username, "type": "string"},
				map[string]any{"key": "password", "value": a.Password, "type": "string"},
			},
		}
	}
	return nil
}

func marshalRequestHeaders(req *model.ParsedRequest) []any {
	if len(req.RawHeaders) > 0 {
		var arr []any
		if err := json.Unmarshal(req.RawHeaders, &arr); err == nil && arr != nil {
			return arr
		}
	}
	if len(req.Headers) == 0 {
		return []any{}
	}
	keys := make([]string, 0, len(req.Headers))
	for k := range req.Headers {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]any, 0, len(keys))
	for _, k := range keys {
		out = append(out, map[string]any{"key": k, "value": req.Headers[k]})
	}
	return out
}

func marshalRequestBody(req *model.ParsedRequest) map[string]any {
	out := map[string]any{}
	for k, v := range req.BodyExtras {
		out[k] = v
	}
	if req.Method == model.MethodGraphQL {
		out["mode"] = "graphql"
		out["graphql"] = map[string]any{"query": req.GQLQuery, "variables": req.GQLVariables}
		return out
	}
	out["mode"] = req.BodyType.PostmanMode()
	switch req.BodyType {
	case model.BodyRaw:
		if req.Body != "" {
			out["raw"] = req.Body
		}
	case model.BodyURLEncoded:
		arr := make([]any, 0, len(req.URLEncoded))
		for _, kv := range req.URLEncoded {
			if kv.Key == "" {
				continue
			}
			row := map[string]any{"key": kv.Key, "value": kv.Value}
			if kv.Disabled {
				row["disabled"] = true
			}
			setPartDescription(row, kv.Description)
			arr = append(arr, row)
		}
		out["urlencoded"] = arr
	case model.BodyFormData:
		arr := make([]any, 0, len(req.FormParts))
		for _, fp := range req.FormParts {
			if fp.Key == "" {
				continue
			}
			row := map[string]any{"key": fp.Key, "type": "text", "value": fp.Value}
			if fp.Kind == model.FormPartFile {
				row["type"] = "file"
				delete(row, "value")
				if fp.FilePath != "" {
					row["src"] = fp.FilePath
				}
			}
			if fp.Disabled {
				row["disabled"] = true
			}
			if fp.ContentType != "" {
				row["contentType"] = fp.ContentType
			}
			setPartDescription(row, fp.Description)
			arr = append(arr, row)
		}
		out["formdata"] = arr
	case model.BodyBinary:
		if req.BinaryPath != "" {
			out["file"] = map[string]any{"src": req.BinaryPath}
		}
	}
	return out
}

func setPartDescription(row map[string]any, raw string) {
	if raw == "" {
		return
	}
	var v any
	if err := json.Unmarshal([]byte(raw), &v); err != nil || v == nil {
		return
	}
	row["description"] = v
}
