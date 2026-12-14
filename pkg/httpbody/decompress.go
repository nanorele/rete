package httpbody

import (
	"bufio"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"io"
	"net/http"
	"strings"

	"github.com/andybalholm/brotli"
	"github.com/klauspost/compress/zstd"
)

type zstdReadCloser struct{ *zstd.Decoder }

func (z zstdReadCloser) Close() error {
	z.Decoder.Close()
	return nil
}

type multiCloser struct {
	io.Reader
	closers []io.Closer
}

func (m *multiCloser) Close() error {
	var firstErr error
	for i := len(m.closers) - 1; i >= 0; i-- {
		if err := m.closers[i].Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

type peekReader struct {
	br  *bufio.Reader
	pos int
}

func (p *peekReader) Read(b []byte) (int, error) {
	if len(b) == 0 {
		return 0, nil
	}
	buf, err := p.br.Peek(p.pos + len(b))
	if len(buf) <= p.pos {
		if err == nil {
			err = io.ErrUnexpectedEOF
		}
		return 0, err
	}
	n := copy(b, buf[p.pos:])
	p.pos += n
	return n, nil
}

func (p *peekReader) ReadByte() (byte, error) {
	var one [1]byte
	if _, err := p.Read(one[:]); err != nil {
		return 0, err
	}
	return one[0], nil
}

func contentEncodings(header string) ([]string, bool) {
	parts := strings.Split(strings.ToLower(header), ",")
	chain := make([]string, 0, len(parts))
	for i := len(parts) - 1; i >= 0; i-- {
		switch e := strings.TrimSpace(parts[i]); e {
		case "", "identity":
		case "gzip", "x-gzip", "deflate", "br", "zstd":
			chain = append(chain, e)
		default:
			return nil, false
		}
	}
	return chain, true
}

func isZstdMagic(b []byte) bool {
	if len(b) < 4 {
		return false
	}
	if b[0] == 0x28 && b[1] == 0xb5 && b[2] == 0x2f && b[3] == 0xfd {
		return true
	}
	return b[0]&0xf0 == 0x50 && b[1] == 0x2a && b[2] == 0x4d && b[3] == 0x18
}

func openDecoder(enc string, src *bufio.Reader) (io.Reader, io.Closer) {
	switch enc {
	case "gzip", "x-gzip":
		if _, err := gzip.NewReader(&peekReader{br: src}); err != nil {
			return nil, nil
		}
		gz, err := gzip.NewReader(src)
		if err != nil {
			return nil, nil
		}
		return gz, gz
	case "deflate":
		hdr, _ := src.Peek(2)
		if len(hdr) == 0 {
			return nil, nil
		}
		if hdr[0] != 0x78 {
			fr := flate.NewReader(src)
			return fr, fr
		}
		if _, err := zlib.NewReader(&peekReader{br: src}); err != nil {
			return nil, nil
		}
		zr, err := zlib.NewReader(src)
		if err != nil {
			return nil, nil
		}
		return zr, zr
	case "br":
		if hdr, _ := src.Peek(1); len(hdr) == 0 {
			return nil, nil
		}
		return brotli.NewReader(src), nil
	case "zstd":
		if hdr, _ := src.Peek(4); !isZstdMagic(hdr) {
			return nil, nil
		}
		zr, err := zstd.NewReader(src)
		if err != nil {
			return nil, nil
		}
		return zr, zstdReadCloser{zr}
	}
	return nil, nil
}

func DecompressBody(resp *http.Response) io.ReadCloser {
	if resp == nil {
		return nil
	}
	if resp.Body == nil {
		return nil
	}
	if resp.Uncompressed {
		return resp.Body
	}
	chain, known := contentEncodings(resp.Header.Get("Content-Encoding"))
	if !known || len(chain) == 0 {
		return resp.Body
	}
	src := bufio.NewReader(resp.Body)
	var out io.Reader = src
	closers := []io.Closer{resp.Body}
	for i, enc := range chain {
		if i > 0 {
			src = bufio.NewReader(out)
			out = src
		}
		dec, closer := openDecoder(enc, src)
		if dec == nil {
			break
		}
		if closer != nil {
			closers = append(closers, closer)
		}
		out = dec
	}
	return &multiCloser{Reader: out, closers: closers}
}
