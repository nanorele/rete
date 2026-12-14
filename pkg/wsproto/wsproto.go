package wsproto

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"math"
	"strconv"

	"github.com/pierrec/lz4/v4"
	"github.com/vmihailenco/msgpack/v5"
)

const (
	Version           = 10
	HeaderLen         = 10
	CompressThreshold = 32
	maxBodyLen        = 1<<24 - 1
	MaxRawLen         = 128 << 20
	MaxDepth          = 512
	MaxElements       = 4 << 20
)

var (
	ErrShortHeader     = errors.New("frame shorter than 10-byte header")
	ErrTruncatedBody   = errors.New("declared body length exceeds frame")
	ErrBodyTooLarge    = errors.New("body exceeds 24-bit length limit")
	ErrRawTooLarge     = errors.New("declared decompressed size exceeds limit")
	ErrBadMsgpack      = errors.New("malformed msgpack body")
	ErrTooDeep         = errors.New("msgpack body nested deeper than " + strconv.Itoa(MaxDepth) + " levels")
	ErrTooManyElements = errors.New("msgpack body declares too many elements")
)

type Frame struct {
	Cmd     uint8
	Seq     int16
	Opcode  int16
	Payload any
}

type Meta struct {
	Version uint8
	Cmd     uint8
	Seq     int16
	Opcode  int16
	Cof     uint8
	BodyLen int
	RawLen  int
}

func (m Meta) Compressed() bool { return m.Cof > 0 }

func Encode(f Frame) ([]byte, Meta, error) {
	body, err := msgpack.Marshal(f.Payload)
	if err != nil {
		return nil, Meta{}, err
	}
	rawLen := len(body)
	cof := byte(0)
	if len(body) > CompressThreshold {
		dst := make([]byte, lz4.CompressBlockBound(len(body)))
		var c lz4.Compressor
		n, cerr := c.CompressBlock(body, dst)
		if cerr != nil {
			return nil, Meta{}, cerr
		}
		if n > 0 && n < len(body) {
			ratio := min(int(math.Ceil(float64(rawLen)/float64(n))), 255)
			if ratio > 0 {
				cof = byte(ratio)
				body = dst[:n]
			}
		}
	}
	if len(body) > maxBodyLen {
		return nil, Meta{}, ErrBodyTooLarge
	}
	out := make([]byte, HeaderLen+len(body))
	out[0] = Version
	out[1] = f.Cmd
	binary.BigEndian.PutUint16(out[2:], uint16(f.Seq))
	binary.BigEndian.PutUint16(out[4:], uint16(f.Opcode))
	out[6] = cof
	out[7] = byte(len(body) >> 16)
	out[8] = byte(len(body) >> 8)
	out[9] = byte(len(body))
	copy(out[HeaderLen:], body)

	meta := Meta{
		Version: Version,
		Cmd:     f.Cmd,
		Seq:     f.Seq,
		Opcode:  f.Opcode,
		Cof:     cof,
		BodyLen: len(body),
		RawLen:  rawLen,
	}
	return out, meta, nil
}

func Decode(raw []byte) (any, Meta, error) {
	if len(raw) < HeaderLen {
		return nil, Meta{}, ErrShortHeader
	}
	m := Meta{
		Version: raw[0],
		Cmd:     raw[1],
		Seq:     int16(binary.BigEndian.Uint16(raw[2:])),
		Opcode:  int16(binary.BigEndian.Uint16(raw[4:])),
		Cof:     raw[6],
	}
	length := int(raw[7])<<16 | int(raw[8])<<8 | int(raw[9])
	if HeaderLen+length > len(raw) {
		return nil, m, ErrTruncatedBody
	}
	m.BodyLen = length
	body := raw[HeaderLen : HeaderLen+length]

	if m.Version != Version {
		return nil, m, errors.New("unsupported proto version " + strconv.Itoa(int(m.Version)) + " (want " + strconv.Itoa(int(Version)) + ")")
	}

	if m.Cof > 0 {
		size := length * int(m.Cof)
		if size < 0 || size > MaxRawLen {
			return nil, m, ErrRawTooLarge
		}
		dst := make([]byte, size)
		n, err := lz4.UncompressBlock(body, dst)
		if err != nil {
			return nil, m, err
		}
		body = dst[:n]
	}
	m.RawLen = len(body)

	var payload any
	if len(body) > 0 {
		if err := validateMsgpack(body); err != nil {
			return nil, m, err
		}
		if err := msgpack.Unmarshal(body, &payload); err != nil {
			return nil, m, err
		}
	}
	return payload, m, nil
}

func MarshalJSON(v any) (string, error) {
	b, err := json.MarshalIndent(normalize(v), "", "  ")
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func normalize(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			out[k] = normalize(val)
		}
		return out
	case map[any]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			out[keyString(k)] = normalize(val)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, val := range t {
			out[i] = normalize(val)
		}
		return out
	default:
		return v
	}
}

func keyString(k any) string {
	switch v := k.(type) {
	case nil:
		return "<nil>"
	case string:
		return v
	case []byte:
		return string(v)
	case bool:
		return strconv.FormatBool(v)
	case int:
		return strconv.Itoa(v)
	case int8:
		return strconv.FormatInt(int64(v), 10)
	case int16:
		return strconv.FormatInt(int64(v), 10)
	case int32:
		return strconv.FormatInt(int64(v), 10)
	case int64:
		return strconv.FormatInt(v, 10)
	case uint:
		return strconv.FormatUint(uint64(v), 10)
	case uint8:
		return strconv.FormatUint(uint64(v), 10)
	case uint16:
		return strconv.FormatUint(uint64(v), 10)
	case uint32:
		return strconv.FormatUint(uint64(v), 10)
	case uint64:
		return strconv.FormatUint(v, 10)
	case float32:
		return strconv.FormatFloat(float64(v), 'g', -1, 32)
	case float64:
		return strconv.FormatFloat(v, 'g', -1, 64)
	}
	if data, err := json.Marshal(k); err == nil {
		return string(data)
	}
	return ""
}
