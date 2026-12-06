package browser

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// DisplayURL is a URL the way a person reads it: letters of other alphabets
// are shown as letters instead of the percent codes they travel as. Only
// that is undone. Codes that stand for characters with a meaning in a URL,
// for spaces or for anything that would not come back the same when the
// address is used again stay as they are.
func DisplayURL(raw string) string {
	if !strings.Contains(raw, "%") {
		return raw
	}
	var b strings.Builder
	for i := 0; i < len(raw); {
		if raw[i] != '%' {
			b.WriteByte(raw[i])
			i++
			continue
		}
		// A run of codes is decoded as a whole: one letter takes several.
		j := i
		var run []byte
		for j+2 < len(raw) && raw[j] == '%' && isHex(raw[j+1]) && isHex(raw[j+2]) {
			run = append(run, unhex(raw[j+1])<<4|unhex(raw[j+2]))
			j += 3
		}
		if len(run) == 0 {
			b.WriteByte(raw[i])
			i++
			continue
		}
		for k := 0; k < len(run); {
			r, size := utf8.DecodeRune(run[k:])
			if run[k] >= 0x80 && r != utf8.RuneError && (unicode.IsLetter(r) || unicode.IsMark(r) || unicode.IsDigit(r)) {
				b.WriteRune(r)
				k += size
				continue
			}
			b.WriteString(raw[i+k*3 : i+k*3+3])
			k++
		}
		i = j
	}
	return b.String()
}

func isHex(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

func unhex(c byte) byte {
	switch {
	case c >= '0' && c <= '9':
		return c - '0'
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10
	}
	return c - 'A' + 10
}
