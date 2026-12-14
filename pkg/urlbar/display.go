package urlbar

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

func Display(raw string) string {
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
