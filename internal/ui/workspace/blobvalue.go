package workspace

import (
	"bytes"
	"encoding/base64"
)

const blobMinLen = 64

func isBase64Char(c byte) bool {
	switch {
	case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9':
		return true
	}
	return c == '+' || c == '/' || c == '-' || c == '_'
}

func splitDataURI(b []byte) (mime string, payload []byte, ok bool) {
	if len(b) < 5 || !bytes.EqualFold(b[:5], []byte("data:")) {
		return "", b, false
	}
	head := b
	if len(head) > 256 {
		head = head[:256]
	}
	comma := bytes.IndexByte(head, ',')
	if comma < 0 {
		return "", b, false
	}
	meta := b[5:comma]
	const marker = ";base64"
	if len(meta) < len(marker) || !bytes.EqualFold(meta[len(meta)-len(marker):], []byte(marker)) {
		return "", b, false
	}
	return string(meta[:len(meta)-len(marker)]), b[comma+1:], true
}

func isBase64Blob(b []byte) bool {
	_, payload, isURI := splitDataURI(b)
	if !isURI && len(payload) < blobMinLen {
		return false
	}
	var upper, lower, digit bool
	n := 0
	pad := 0
	for i := 0; i < len(payload); i++ {
		c := payload[i]
		if c == '\\' && i+1 < len(payload) {
			switch payload[i+1] {
			case '/':
				continue
			case 'n', 'r':
				i++
				continue
			}
			return false
		}
		if c == '=' {
			pad++
			continue
		}
		if pad > 0 || !isBase64Char(c) {
			return false
		}
		switch {
		case c >= 'A' && c <= 'Z':
			upper = true
		case c >= 'a' && c <= 'z':
			lower = true
		case c >= '0' && c <= '9':
			digit = true
		}
		n++
	}
	if pad > 2 || n == 0 || n%4 == 1 {
		return false
	}
	if pad > 0 && (n+pad)%4 != 0 {
		return false
	}
	if isURI {
		return true
	}
	return upper && lower && digit
}

func (v *textCore) stringValueBoundsAt(off int) (int, int, bool) {
	if off < 0 || off > len(v.text) {
		return 0, 0, false
	}
	lineStart, lineEnd := v.sourceLineBoundsAt(off)
	open := -1
	for i := lineStart; i < lineEnd; i++ {
		switch v.text[i] {
		case '\\':
			if open >= 0 {
				i++
			}
		case '"':
			if open < 0 {
				if i >= off {
					return 0, 0, false
				}
				open = i
				continue
			}
			if off < i {
				return open + 1, i, true
			}
			open = -1
		}
	}
	return 0, 0, false
}

func (v *textCore) valueBoundsAt(off int, anyString bool) (int, int, bool) {
	s, e, ok := v.stringValueBoundsAt(off)
	if !ok || s == e {
		return 0, 0, false
	}
	if !anyString && !isPreviewableValue(v.text[s:e]) {
		return 0, 0, false
	}
	return s, e, true
}

func trimValueQuotes(b []byte) []byte {
	b = bytes.TrimSpace(b)
	if len(b) >= 2 && b[0] == '"' && b[len(b)-1] == '"' {
		b = b[1 : len(b)-1]
	}
	return b
}

func cleanBase64(payload []byte, limit int) []byte {
	out := make([]byte, 0, min(len(payload), limit))
	for i := 0; i < len(payload) && len(out) < limit; i++ {
		c := payload[i]
		switch c {
		case '\\':
			if i+1 < len(payload) && (payload[i+1] == 'n' || payload[i+1] == 'r') {
				i++
			}
			continue
		case '=', ' ', '\t', '\r', '\n':
			continue
		case '-':
			c = '+'
		case '_':
			c = '/'
		}
		out = append(out, c)
	}
	return out
}

func decodeBase64Payload(sel []byte, limit int) ([]byte, bool) {
	_, payload, _ := splitDataURI(trimValueQuotes(sel))
	full := limit <= 0
	if full {
		limit = len(payload)
	}
	clean := cleanBase64(payload, limit)
	if !full {
		clean = clean[:len(clean)-len(clean)%4]
	}
	if len(clean) == 0 {
		return nil, false
	}
	out := make([]byte, base64.RawStdEncoding.DecodedLen(len(clean)))
	n, err := base64.RawStdEncoding.Decode(out, clean)
	if err != nil {
		return nil, false
	}
	return out[:n], true
}

func sniffImageFormat(b []byte) string {
	switch {
	case bytes.HasPrefix(b, []byte("\x89PNG\r\n\x1a\n")):
		return "PNG"
	case bytes.HasPrefix(b, []byte("\xff\xd8\xff")):
		return "JPEG"
	case bytes.HasPrefix(b, []byte("GIF87a")), bytes.HasPrefix(b, []byte("GIF89a")):
		return "GIF"
	case len(b) >= 12 && bytes.Equal(b[:4], []byte("RIFF")) && bytes.Equal(b[8:12], []byte("WEBP")):
		return "WEBP"
	case len(b) >= 16 && b[0] == 'B' && b[1] == 'M' && bytes.Equal(b[6:10], []byte{0, 0, 0, 0}) && b[15] == 0:
		return "BMP"
	}
	return ""
}

func imagePayloadFormat(sel []byte) string {
	if len(sel) < 16 {
		return ""
	}
	head, ok := decodeBase64Payload(sel, 32)
	if !ok {
		return ""
	}
	return sniffImageFormat(head)
}
