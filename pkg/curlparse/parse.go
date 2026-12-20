package curlparse

import (
	"errors"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"
)

var ErrNotCurl = errors.New("not a curl command")

type FormField struct {
	Name        string
	Value       string
	File        bool
	ContentType string
}

type Request struct {
	Method          string
	URL             string
	Headers         [][2]string
	Body            string
	HasBody         bool
	DataFile        string
	Form            []FormField
	User            string
	Password        string
	HasUser         bool
	Bearer          string
	Cookies         [][2]string
	Insecure        bool
	Compressed      bool
	FollowRedirects bool
	Warnings        []string
}

func (r *Request) Header(name string) (string, bool) {
	for _, h := range r.Headers {
		if strings.EqualFold(h[0], name) {
			return h[1], true
		}
	}
	return "", false
}

func (r *Request) setDefaultHeader(name, value string) {
	if _, ok := r.Header(name); !ok {
		r.Headers = append(r.Headers, [2]string{name, value})
	}
}

var argFlags = map[string]string{
	"-X": "request", "--request": "request",
	"-H": "header", "--header": "header",
	"-d": "data", "--data": "data", "--data-ascii": "data", "--data-binary": "data-binary", "--data-raw": "data-raw",
	"--data-urlencode": "data-urlencode", "--json": "json",
	"-F": "form", "--form": "form", "--form-string": "form-string",
	"-u": "user", "--user": "user",
	"-b": "cookie", "--cookie": "cookie",
	"-A": "user-agent", "--user-agent": "user-agent",
	"-e": "referer", "--referer": "referer",
	"--url":           "url",
	"--oauth2-bearer": "bearer",
	"-T":              "upload", "--upload-file": "upload",
	"-o": "skip", "--output": "skip", "-m": "skip", "--max-time": "skip", "--connect-timeout": "skip",
	"-x": "skip", "--proxy": "skip", "-w": "skip", "--write-out": "skip", "--cacert": "skip", "--cert": "skip",
	"-E": "skip", "--key": "skip", "-c": "skip", "--cookie-jar": "skip", "--retry": "skip", "-r": "skip",
	"--range": "skip", "--resolve": "skip", "--connect-to": "skip", "-K": "skip", "--config": "skip",
	"--limit-rate": "skip", "--max-redirs": "skip", "-U": "skip", "--proxy-user": "skip", "--interface": "skip",
	"--retry-delay": "skip", "--retry-max-time": "skip", "-y": "skip", "-Y": "skip", "--ciphers": "skip",
	"-D": "skip", "--dump-header": "skip", "--unix-socket": "skip", "--abstract-unix-socket": "skip",
	"--noproxy": "skip", "--proxy-header": "skip", "--trace": "skip", "--trace-ascii": "skip", "--stderr": "skip",
	"--aws-sigv4": "skip", "--proto": "skip", "--proto-default": "skip", "--proto-redir": "skip", "--tls-max": "skip",
	"--cert-type": "skip", "--key-type": "skip", "--pass": "skip", "--pinnedpubkey": "skip", "--capath": "skip",
	"--crlfile": "skip", "--dns-servers": "skip", "--doh-url": "skip", "--local-port": "skip", "--keepalive-time": "skip",
	"--expect100-timeout": "skip", "--speed-limit": "skip", "--speed-time": "skip", "--netrc-file": "skip",
	"-z": "skip", "--time-cond": "skip", "-C": "skip", "--continue-at": "skip", "--socks4": "skip", "--socks4a": "skip",
	"--socks5": "skip", "--socks5-hostname": "skip", "--preproxy": "skip", "--proxy-cacert": "skip", "--proxy-cert": "skip",
	"--proxy-key": "skip", "--proxy-pass": "skip", "--request-target": "skip", "--tls13-ciphers": "skip", "--curves": "skip",
	"--output-dir": "skip", "--rate": "skip", "--libcurl": "skip", "--create-file-mode": "skip", "--happy-eyeballs-timeout-ms": "skip",
}

var boolFlags = map[string]string{
	"-G": "get", "--get": "get", "-I": "head", "--head": "head",
	"-k": "insecure", "--insecure": "insecure", "--compressed": "compressed",
	"-L": "location", "--location": "location", "--location-trusted": "location",
}

func shortNoArg(c byte) bool {
	return strings.IndexByte("sSvikLGIfgNnq0123456#lZ:", c) >= 0
}

func Parse(command string) (*Request, error) {
	args, err := Split(command)
	if err != nil {
		return nil, err
	}
	if len(args) == 0 || !isCurl(args[0]) {
		return nil, ErrNotCurl
	}
	args = args[1:]
	r := &Request{}
	var data []string
	explicitMethod, get, head := "", false, false
	var upload string
	jsonBody, positionalURL := false, false
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "" {
			continue
		}
		if a == "--" {
			if i+1 < len(args) && r.URL == "" {
				r.URL = args[i+1]
			}
			break
		}
		name, val, hasVal := a, "", false
		if strings.HasPrefix(a, "--") {
			if k, v, ok := strings.Cut(a, "="); ok && argFlags[k] != "" {
				name, val, hasVal = k, v, true
			}
		} else if strings.HasPrefix(a, "-") && len(a) > 2 {
			if n := shortGroup(a); n > 0 {
				for _, c := range []byte(a[1:n]) {
					applyBool(r, "-"+string(c), &get, &head)
				}
				if n == len(a) {
					continue
				}
				name, val, hasVal = "-"+a[n:n+1], a[n+1:], n+1 < len(a)
			}
		}
		if kind, ok := argFlags[name]; ok {
			if !hasVal {
				if i+1 >= len(args) {
					return nil, errors.New("missing value for " + name)
				}
				i++
				val = args[i]
			}
			switch kind {
			case "request":
				explicitMethod = strings.ToUpper(val)
			case "header":
				addHeader(r, val)
			case "data", "data-binary":
				if strings.HasPrefix(val, "@") {
					r.DataFile = val[1:]
					r.HasBody = true
					continue
				}
				data = append(data, val)
			case "data-raw":
				data = append(data, val)
			case "data-urlencode":
				data = append(data, urlencodeArg(val))
			case "json":
				data = append(data, val)
				jsonBody = true
			case "form", "form-string":
				r.Form = append(r.Form, formField(val, kind == "form"))
			case "user":
				r.User, r.Password, _ = strings.Cut(val, ":")
				r.HasUser = true
			case "cookie":
				if strings.Contains(val, "=") {
					for _, part := range strings.Split(val, ";") {
						if k, v, ok := strings.Cut(strings.TrimSpace(part), "="); ok && k != "" {
							r.Cookies = append(r.Cookies, [2]string{k, v})
						}
					}
				} else {
					r.Warnings = append(r.Warnings, "cookie file "+val+" ignored")
				}
			case "user-agent":
				r.Headers = append(r.Headers, [2]string{"User-Agent", val})
			case "referer":
				r.Headers = append(r.Headers, [2]string{"Referer", val})
			case "url":
				r.URL = val
				positionalURL = true
			case "bearer":
				r.Bearer = val
			case "upload":
				upload = val
			}
			continue
		}
		if _, ok := boolFlags[name]; ok {
			applyBool(r, name, &get, &head)
			continue
		}
		if len(a) == 2 && a[0] == '-' && shortNoArg(a[1]) {
			continue
		}
		if strings.HasPrefix(a, "-") && len(a) > 1 {
			r.Warnings = append(r.Warnings, "option "+a+" ignored")
			continue
		}
		switch {
		case r.URL == "":
			r.URL = a
		case !positionalURL && !strings.Contains(r.URL, "://") && strings.Contains(a, "://"):
			r.Warnings = append(r.Warnings, "extra argument "+strconv.Quote(r.URL)+" ignored")
			r.URL = a
		default:
			r.Warnings = append(r.Warnings, "extra argument "+strconv.Quote(a)+" ignored")
		}
	}
	if r.URL == "" {
		return nil, errors.New("the curl command has no URL")
	}
	if jsonBody {
		r.setDefaultHeader("Content-Type", "application/json")
		r.setDefaultHeader("Accept", "application/json")
	}
	if !strings.Contains(r.URL, "://") && !strings.HasPrefix(r.URL, "{{") {
		r.URL = "http://" + r.URL
	}
	if len(data) > 0 {
		r.Body = strings.Join(data, "&")
		r.HasBody = true
	}
	switch {
	case get && r.HasBody && r.DataFile == "":
		sep := "?"
		if strings.Contains(r.URL, "?") {
			sep = "&"
		}
		r.URL += sep + r.Body
		r.Body, r.HasBody = "", false
		r.Method = "GET"
	case head:
		r.Method = "HEAD"
	case upload != "":
		r.DataFile, r.HasBody = upload, true
		r.Method = "PUT"
	case r.HasBody || len(r.Form) > 0:
		r.Method = "POST"
	default:
		r.Method = "GET"
	}
	if explicitMethod != "" {
		r.Method = explicitMethod
	}
	return r, nil
}

func isCurl(s string) bool {
	s = strings.ToLower(strings.TrimSpace(s))
	s = s[strings.LastIndexAny(s, `/\`)+1:]
	return s == "curl" || s == "curl.exe"
}

func shortGroup(a string) int {
	for i := 1; i < len(a); i++ {
		if argFlags["-"+a[i:i+1]] != "" {
			return i
		}
		if !shortNoArg(a[i]) {
			return 0
		}
	}
	return len(a)
}

func applyBool(r *Request, flag string, get, head *bool) {
	switch boolFlags[flag] {
	case "get":
		*get = true
	case "head":
		*head = true
	case "insecure":
		r.Insecure = true
	case "compressed":
		r.Compressed = true
	case "location":
		r.FollowRedirects = true
	}
}

func addHeader(r *Request, h string) {
	if k, v, ok := strings.Cut(h, ":"); ok {
		k = strings.TrimSpace(k)
		if k != "" {
			r.Headers = append(r.Headers, [2]string{k, strings.TrimSpace(v)})
		}
		return
	}
	if k, ok := strings.CutSuffix(strings.TrimSpace(h), ";"); ok && k != "" {
		r.Headers = append(r.Headers, [2]string{k, ""})
		return
	}
	r.Warnings = append(r.Warnings, "header "+strconv.Quote(h)+" ignored")
}

func urlencodeArg(v string) string {
	if i := strings.IndexByte(v, '='); i >= 0 {
		if i == 0 {
			return url.QueryEscape(v[1:])
		}
		return v[:i] + "=" + url.QueryEscape(v[i+1:])
	}
	return url.QueryEscape(v)
}

func formField(v string, special bool) FormField {
	name, val, _ := strings.Cut(v, "=")
	f := FormField{Name: name, Value: val}
	if !special {
		return f
	}
	if strings.HasPrefix(val, "@") || strings.HasPrefix(val, "<") {
		f.File = val[0] == '@'
		path := val[1:]
		for _, part := range strings.Split(path, ";")[1:] {
			if t, ok := strings.CutPrefix(strings.TrimSpace(part), "type="); ok {
				f.ContentType = t
			}
		}
		if i := strings.IndexByte(path, ';'); i >= 0 {
			path = path[:i]
		}
		f.Value = path
		if !f.File {
			f.Value = val
		}
	}
	return f
}

func Split(command string) ([]string, error) {
	s := strings.TrimSpace(command)
	if isCmdStyle(s) {
		return msvcrtSplit(uncaret(s))
	}
	var out []string
	var cur strings.Builder
	inToken := false
	flush := func() {
		if inToken {
			out = append(out, cur.String())
			cur.Reset()
			inToken = false
		}
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\\':
			if i+1 < len(s) {
				i++
				if s[i] == '\r' || s[i] == '\n' {
					if s[i] == '\r' && i+1 < len(s) && s[i+1] == '\n' {
						i++
					}
					continue
				}
				cur.WriteByte(s[i])
				inToken = true
			}
		case c == '@' && !inToken && hereStringEnd(s, i) > 0:
			end := hereStringEnd(s, i)
			start := i + 2 + strings.IndexByte(s[i+2:], '\n') + 1
			cur.WriteString(strings.TrimSuffix(s[start:end], "\r"))
			i = end + 2
			inToken = true
		case c == '`' && i+1 < len(s) && (s[i+1] == '\n' || s[i+1] == '\r'):
			i++
			if s[i] == '\r' && i+1 < len(s) && s[i+1] == '\n' {
				i++
			}
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			flush()
		case c == '$' && i+1 < len(s) && s[i+1] == '\'':
			end, err := ansiQuoted(s, i+2, &cur)
			if err != nil {
				return nil, err
			}
			i = end
			inToken = true
		case c == '\'':
			end := strings.IndexByte(s[i+1:], '\'')
			if end < 0 {
				return nil, errors.New("unterminated single quote")
			}
			cur.WriteString(s[i+1 : i+1+end])
			i += end + 1
			inToken = true
		case c == '"':
			end, err := doubleQuoted(s, i+1, &cur)
			if err != nil {
				return nil, err
			}
			i = end
			inToken = true
		default:
			cur.WriteByte(c)
			inToken = true
		}
	}
	flush()
	return out, nil
}

func isCmdStyle(s string) bool {
	if strings.HasSuffix(s, "^") {
		return true
	}
	singles := 0
	for i := 0; i+1 < len(s); i++ {
		switch {
		case s[i] == '\'':
			singles++
		case s[i] == '^' && (s[i+1] == '\n' || s[i+1] == '\r'):
			return true
		case s[i] == '^' && s[i+1] == '"' && singles%2 == 0:
			return true
		}
	}
	return doubledQuotes(s)
}

func doubledQuotes(s string) bool {
	quoted, found := false, false
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '\\' && i+1 < len(s) && s[i+1] == '"':
			i++
		case c == '\'' && !quoted:
			return false
		case c == '"' && quoted && i+1 < len(s) && s[i+1] == '"':
			found = true
			i++
		case c == '"':
			quoted = !quoted
		}
	}
	return found
}

func hereStringEnd(s string, i int) int {
	if i+2 >= len(s) || (s[i+1] != '\'' && s[i+1] != '"') {
		return 0
	}
	nl := strings.IndexByte(s[i+2:], '\n')
	if nl < 0 || strings.TrimSpace(s[i+2:i+2+nl]) != "" {
		return 0
	}
	end := strings.Index(s[i+2+nl:], "\n"+s[i+1:i+2]+"@")
	if end < 0 {
		return 0
	}
	return i + 2 + nl + end
}

func uncaret(s string) string {
	var b strings.Builder
	quoted := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '"':
			quoted = !quoted
			b.WriteByte(c)
		case c == '^' && !quoted:
			if i+1 >= len(s) {
				continue
			}
			i++
			switch s[i] {
			case '\r', '\n':
				if s[i] == '\r' && i+1 < len(s) && s[i+1] == '\n' {
					i++
				}
				if n := lineBreakLen(s[i+1:]); n > 0 {
					b.WriteString(caretNewline)
					i += n
				} else {
					b.WriteByte(' ')
				}
			default:
				b.WriteByte(s[i])
			}
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

const caretNewline = "\x00\n"

func lineBreakLen(s string) int {
	switch {
	case strings.HasPrefix(s, "\r\n"):
		return 2
	case strings.HasPrefix(s, "\n"):
		return 1
	}
	return 0
}

func msvcrtSplit(s string) ([]string, error) {
	var out []string
	var cur strings.Builder
	inToken, quoted := false, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\\':
			n := 0
			for i < len(s) && s[i] == '\\' {
				n++
				i++
			}
			if i < len(s) && s[i] == '"' {
				cur.WriteString(strings.Repeat("\\", n/2))
				if n%2 == 1 {
					cur.WriteByte('"')
				} else {
					quoted = !quoted
				}
			} else {
				cur.WriteString(strings.Repeat("\\", n))
				i--
			}
			inToken = true
		case c == '"':
			if quoted && i+1 < len(s) && s[i+1] == '"' {
				cur.WriteByte('"')
				i++
			} else {
				quoted = !quoted
			}
			inToken = true
		case c == 0 && i+1 < len(s) && s[i+1] == '\n':
			cur.WriteByte('\n')
			i++
			inToken = true
		case !quoted && (c == ' ' || c == '\t' || c == '\n' || c == '\r'):
			if inToken {
				out = append(out, cur.String())
				cur.Reset()
				inToken = false
			}
		default:
			cur.WriteByte(c)
			inToken = true
		}
	}
	if quoted {
		return nil, errors.New("unterminated double quote")
	}
	if inToken {
		out = append(out, cur.String())
	}
	return out, nil
}

func doubleQuoted(s string, i int, b *strings.Builder) (int, error) {
	for ; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '"':
			return i, nil
		case c == '\\' && i+1 < len(s):
			n := s[i+1]
			switch n {
			case '"', '\\', '$', '`':
				b.WriteByte(n)
				i++
			case '\n', '\r':
				i++
				if n == '\r' && i+1 < len(s) && s[i+1] == '\n' {
					i++
				}
			default:
				b.WriteByte(c)
			}
		case c == '`' && i+1 < len(s) && (s[i+1] == '"' || s[i+1] == '`' || s[i+1] == '$'):
			b.WriteByte(s[i+1])
			i++
		default:
			b.WriteByte(c)
		}
	}
	return i, errors.New("unterminated double quote")
}

func ansiQuoted(s string, i int, b *strings.Builder) (int, error) {
	for ; i < len(s); i++ {
		c := s[i]
		if c == '\'' {
			return i, nil
		}
		if c != '\\' || i+1 >= len(s) {
			b.WriteByte(c)
			continue
		}
		i++
		switch e := s[i]; e {
		case 'n':
			b.WriteByte('\n')
		case 't':
			b.WriteByte('\t')
		case 'r':
			b.WriteByte('\r')
		case 'a':
			b.WriteByte('\a')
		case 'b':
			b.WriteByte('\b')
		case 'e', 'E':
			b.WriteByte(0x1b)
		case 'f':
			b.WriteByte('\f')
		case 'v':
			b.WriteByte('\v')
		case 'x':
			n, used := hexValue(s[i+1:], 2)
			if used == 0 {
				b.WriteString(`\x`)
				continue
			}
			b.WriteByte(byte(n))
			i += used
		case 'u', 'U':
			width := 4
			if e == 'U' {
				width = 8
			}
			n, used := hexValue(s[i+1:], width)
			if used == 0 {
				b.WriteByte('\\')
				b.WriteByte(e)
				continue
			}
			var buf [4]byte
			b.Write(buf[:utf8.EncodeRune(buf[:], rune(n))])
			i += used
		default:
			b.WriteByte(e)
		}
	}
	return i, errors.New("unterminated $'...' quote")
}

func hexValue(s string, max int) (int, int) {
	n, used := 0, 0
	for used < max && used < len(s) {
		c := s[used]
		var d int
		switch {
		case c >= '0' && c <= '9':
			d = int(c - '0')
		case c >= 'a' && c <= 'f':
			d = int(c-'a') + 10
		case c >= 'A' && c <= 'F':
			d = int(c-'A') + 10
		default:
			return n, used
		}
		n = n*16 + d
		used++
	}
	return n, used
}
