package jsontable

import (
	"errors"
	"strconv"
	"unicode/utf16"
	"unicode/utf8"
)

type Kind uint8

const (
	Missing Kind = iota
	Null
	Bool
	Number
	String
	Object
	Array
	Template
)

func (k Kind) String() string {
	switch k {
	case Null:
		return "null"
	case Bool:
		return "bool"
	case Number:
		return "number"
	case String:
		return "string"
	case Object:
		return "object"
	case Array:
		return "array"
	case Template:
		return "template"
	}
	return "missing"
}

type Cell struct {
	Start uint32
	End   uint32
	N     uint32
	Kind  Kind
}

func (c Cell) Nested() bool { return c.Kind == Object || c.Kind == Array }

const maxDepth = 512

type SyntaxError struct {
	Offset int
	Msg    string
}

func (e *SyntaxError) Error() string {
	return "invalid JSON at offset " + strconv.Itoa(e.Offset) + ": " + e.Msg
}

var errTooLarge = errors.New("document is larger than 4 GB")

type scanner struct {
	src []byte
	pos int
}

func (s *scanner) fail(msg string) error {
	return &SyntaxError{Offset: s.pos, Msg: msg}
}

func (s *scanner) skipSpace() error {
	for s.pos < len(s.src) {
		switch s.src[s.pos] {
		case ' ', '\t', '\n', '\r':
			s.pos++
		case '/':
			if s.pos+1 >= len(s.src) {
				return nil
			}
			switch s.src[s.pos+1] {
			case '/':
				for s.pos < len(s.src) && s.src[s.pos] != '\n' {
					s.pos++
				}
			case '*':
				end := s.pos + 2
				for end+1 < len(s.src) && !(s.src[end] == '*' && s.src[end+1] == '/') {
					end++
				}
				if end+1 >= len(s.src) {
					return s.fail("unterminated comment")
				}
				s.pos = end + 2
			default:
				return nil
			}
		default:
			return nil
		}
	}
	return nil
}

func (s *scanner) value(depth int) (Cell, error) {
	if depth > maxDepth {
		return Cell{}, s.fail("nesting is too deep")
	}
	if err := s.skipSpace(); err != nil {
		return Cell{}, err
	}
	if s.pos >= len(s.src) {
		return Cell{}, s.fail("unexpected end of input")
	}
	start := s.pos
	var kind Kind
	var n uint32
	var err error
	switch c := s.src[s.pos]; {
	case c == '{':
		if s.pos+1 < len(s.src) && s.src[s.pos+1] == '{' {
			kind, err = Template, s.template()
			break
		}
		kind = Object
		n, err = s.object(depth, nil)
	case c == '[':
		kind = Array
		n, err = s.array(depth, nil)
	case c == '"':
		kind = String
		err = s.str()
	case c == '-' || c >= '0' && c <= '9':
		kind = Number
		err = s.number()
	case c == 't':
		kind, err = Bool, s.literal("true")
	case c == 'f':
		kind, err = Bool, s.literal("false")
	case c == 'n':
		kind, err = Null, s.literal("null")
	default:
		return Cell{}, s.fail("unexpected character " + strconv.QuoteRune(rune(c)))
	}
	if err != nil {
		return Cell{}, err
	}
	return Cell{Start: uint32(start), End: uint32(s.pos), N: n, Kind: kind}, nil
}

func (s *scanner) template() error {
	end := s.pos + 2
	for end+1 < len(s.src) && !(s.src[end] == '}' && s.src[end+1] == '}') {
		if s.src[end] == '\n' {
			return s.fail("unterminated template variable")
		}
		end++
	}
	if end+1 >= len(s.src) {
		return s.fail("unterminated template variable")
	}
	s.pos = end + 2
	return nil
}

func (s *scanner) literal(word string) error {
	if len(s.src)-s.pos < len(word) || string(s.src[s.pos:s.pos+len(word)]) != word {
		return s.fail("invalid literal")
	}
	s.pos += len(word)
	return nil
}

func (s *scanner) number() error {
	start := s.pos
	if s.src[s.pos] == '-' {
		s.pos++
	}
	digits := func() int {
		n := 0
		for s.pos < len(s.src) && s.src[s.pos] >= '0' && s.src[s.pos] <= '9' {
			s.pos++
			n++
		}
		return n
	}
	if s.pos < len(s.src) && s.src[s.pos] == '0' {
		s.pos++
	} else if digits() == 0 {
		s.pos = start
		return s.fail("invalid number")
	}
	if s.pos < len(s.src) && s.src[s.pos] == '.' {
		s.pos++
		if digits() == 0 {
			return s.fail("invalid number fraction")
		}
	}
	if s.pos < len(s.src) && (s.src[s.pos] == 'e' || s.src[s.pos] == 'E') {
		s.pos++
		if s.pos < len(s.src) && (s.src[s.pos] == '+' || s.src[s.pos] == '-') {
			s.pos++
		}
		if digits() == 0 {
			return s.fail("invalid number exponent")
		}
	}
	return nil
}

func (s *scanner) str() error {
	s.pos++
	for s.pos < len(s.src) {
		c := s.src[s.pos]
		switch {
		case c == '"':
			s.pos++
			return nil
		case c == '\\':
			if s.pos+1 >= len(s.src) {
				return s.fail("unterminated escape")
			}
			switch s.src[s.pos+1] {
			case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
				s.pos += 2
			case 'u':
				if s.pos+6 > len(s.src) {
					return s.fail("short unicode escape")
				}
				for _, h := range s.src[s.pos+2 : s.pos+6] {
					if !isHex(h) {
						return s.fail("invalid unicode escape")
					}
				}
				s.pos += 6
			default:
				return s.fail("invalid escape")
			}
		case c < 0x20:
			return s.fail("control character in string")
		default:
			s.pos++
		}
	}
	return s.fail("unterminated string")
}

func isHex(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

type memberFn func(keyStart, keyEnd int, v Cell) error

func (s *scanner) object(depth int, each memberFn) (uint32, error) {
	s.pos++
	var n uint32
	if err := s.skipSpace(); err != nil {
		return 0, err
	}
	if s.pos < len(s.src) && s.src[s.pos] == '}' {
		s.pos++
		return 0, nil
	}
	for {
		if err := s.skipSpace(); err != nil {
			return 0, err
		}
		if s.pos >= len(s.src) || s.src[s.pos] != '"' {
			return 0, s.fail("expected object key")
		}
		ks := s.pos
		if err := s.str(); err != nil {
			return 0, err
		}
		ke := s.pos
		if err := s.skipSpace(); err != nil {
			return 0, err
		}
		if s.pos >= len(s.src) || s.src[s.pos] != ':' {
			return 0, s.fail("expected ':' after key")
		}
		s.pos++
		v, err := s.value(depth + 1)
		if err != nil {
			return 0, err
		}
		if each != nil {
			if err := each(ks, ke, v); err != nil {
				return 0, err
			}
		}
		n++
		if err := s.skipSpace(); err != nil {
			return 0, err
		}
		if s.pos >= len(s.src) {
			return 0, s.fail("unterminated object")
		}
		switch s.src[s.pos] {
		case ',':
			s.pos++
			if err := s.skipSpace(); err != nil {
				return 0, err
			}
			if s.pos < len(s.src) && s.src[s.pos] == '}' {
				s.pos++
				return n, nil
			}
		case '}':
			s.pos++
			return n, nil
		default:
			return 0, s.fail("expected ',' or '}'")
		}
	}
}

func (s *scanner) array(depth int, each func(Cell) error) (uint32, error) {
	s.pos++
	var n uint32
	if err := s.skipSpace(); err != nil {
		return 0, err
	}
	if s.pos < len(s.src) && s.src[s.pos] == ']' {
		s.pos++
		return 0, nil
	}
	for {
		v, err := s.value(depth + 1)
		if err != nil {
			return 0, err
		}
		if each != nil {
			if err := each(v); err != nil {
				return 0, err
			}
		}
		n++
		if err := s.skipSpace(); err != nil {
			return 0, err
		}
		if s.pos >= len(s.src) {
			return 0, s.fail("unterminated array")
		}
		switch s.src[s.pos] {
		case ',':
			s.pos++
			if err := s.skipSpace(); err != nil {
				return 0, err
			}
			if s.pos < len(s.src) && s.src[s.pos] == ']' {
				s.pos++
				return n, nil
			}
		case ']':
			s.pos++
			return n, nil
		default:
			return 0, s.fail("expected ',' or ']'")
		}
	}
}

func Validate(src []byte) error {
	_, err := roots(src)
	return err
}

func roots(src []byte) ([]Cell, error) {
	if len(src) > 1<<32-1 {
		return nil, errTooLarge
	}
	s := &scanner{src: src}
	if len(src) >= 3 && src[0] == 0xef && src[1] == 0xbb && src[2] == 0xbf {
		s.pos = 3
	}
	var out []Cell
	for {
		if err := s.skipSpace(); err != nil {
			return nil, err
		}
		if s.pos >= len(src) {
			break
		}
		if len(out) > 0 && src[s.pos] == ',' {
			return nil, s.fail("unexpected ',' between documents")
		}
		v, err := s.value(0)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	if len(out) == 0 {
		return nil, &SyntaxError{Msg: "empty document"}
	}
	return out, nil
}

func eachMember(src []byte, c Cell, fn memberFn) error {
	s := &scanner{src: src[:c.End], pos: int(c.Start)}
	_, err := s.object(0, fn)
	return err
}

func eachElement(src []byte, c Cell, fn func(Cell) error) error {
	s := &scanner{src: src[:c.End], pos: int(c.Start)}
	_, err := s.array(0, fn)
	return err
}

func Unquote(b []byte) string {
	if len(b) < 2 || b[0] != '"' || b[len(b)-1] != '"' {
		return string(b)
	}
	b = b[1 : len(b)-1]
	simple := true
	for _, c := range b {
		if c == '\\' {
			simple = false
			break
		}
	}
	if simple {
		return string(b)
	}
	out := make([]byte, 0, len(b))
	for i := 0; i < len(b); i++ {
		c := b[i]
		if c != '\\' || i+1 >= len(b) {
			out = append(out, c)
			continue
		}
		i++
		switch b[i] {
		case 'b':
			out = append(out, '\b')
		case 'f':
			out = append(out, '\f')
		case 'n':
			out = append(out, '\n')
		case 'r':
			out = append(out, '\r')
		case 't':
			out = append(out, '\t')
		case 'u':
			if i+4 >= len(b) {
				out = append(out, b[i-1:]...)
				return string(out)
			}
			r := hexRune(b[i+1 : i+5])
			i += 4
			if utf16.IsSurrogate(r) && i+6 < len(b) && b[i+1] == '\\' && b[i+2] == 'u' {
				if r2 := hexRune(b[i+3 : i+7]); utf16.IsSurrogate(r2) {
					r = utf16.DecodeRune(r, r2)
					i += 6
				}
			}
			if r < 0 || utf16.IsSurrogate(r) {
				r = utf8.RuneError
			}
			out = utf8.AppendRune(out, r)
		default:
			out = append(out, b[i])
		}
	}
	return string(out)
}

func hexRune(h []byte) rune {
	var r rune
	for _, c := range h {
		r <<= 4
		switch {
		case c >= '0' && c <= '9':
			r |= rune(c - '0')
		case c >= 'a' && c <= 'f':
			r |= rune(c-'a') + 10
		case c >= 'A' && c <= 'F':
			r |= rune(c-'A') + 10
		default:
			return -1
		}
	}
	return r
}
