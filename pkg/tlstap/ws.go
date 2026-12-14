package tlstap

import (
	"bytes"
	"compress/flate"
	"encoding/base64"
	"encoding/binary"
	"io"
	"strings"
)

const (
	wsMaxMessage = 4 << 20
	wsWindow     = 32 << 10
)

type wsDir struct {
	t        *Tap
	key      string
	sent     bool
	deflate  bool
	takeover bool

	buf      []byte
	skip     int64
	msgOp    int
	msg      []byte
	comp     bool
	over     bool
	dict     []byte
	lostDict bool
	lastFin  bool
	broken   bool
}

func newWSPair(t *Tap, key, extensions string) (client, server *wsDir) {
	deflate, clientKeep, serverKeep := parseWSExtensions(extensions)
	client = &wsDir{t: t, key: key, sent: true, deflate: deflate, takeover: clientKeep}
	server = &wsDir{t: t, key: key, sent: false, deflate: deflate, takeover: serverKeep}
	return client, server
}

func parseWSExtensions(h string) (deflate, clientTakeover, serverTakeover bool) {
	for _, ext := range strings.Split(h, ",") {
		params := strings.Split(ext, ";")
		if !strings.EqualFold(strings.TrimSpace(params[0]), "permessage-deflate") {
			continue
		}
		deflate, clientTakeover, serverTakeover = true, true, true
		for _, p := range params[1:] {
			switch strings.ToLower(strings.TrimSpace(strings.SplitN(p, "=", 2)[0])) {
			case "client_no_context_takeover":
				clientTakeover = false
			case "server_no_context_takeover":
				serverTakeover = false
			}
		}
		return deflate, clientTakeover, serverTakeover
	}
	return false, false, false
}

func wsURL(u string) string {
	switch {
	case strings.HasPrefix(u, "https://"):
		return "wss://" + u[len("https://"):]
	case strings.HasPrefix(u, "http://"):
		return "ws://" + u[len("http://"):]
	}
	return u
}

func (w *wsDir) Write(p []byte) (int, error) {
	w.feed(p)
	return len(p), nil
}

func (w *wsDir) feed(p []byte) {
	if w.broken {
		return
	}
	if w.skip > 0 {
		n := min(w.skip, int64(len(p)))
		w.skip -= n
		p = p[n:]
		if w.skip == 0 && w.over {
			w.finishFrame()
		}
	}
	if len(p) == 0 {
		return
	}
	w.buf = append(w.buf, p...)
	for {
		n, ok := w.frame(w.buf)
		if !ok {
			break
		}
		if n <= 0 || n > len(w.buf) {
			w.abandon()
			break
		}
		w.buf = w.buf[n:]
	}
	if w.broken || len(w.buf) == 0 {
		w.buf = nil
	}
}

func (w *wsDir) abandon() {
	w.broken = true
	w.buf, w.msg, w.dict = nil, nil, nil
	w.skip, w.over, w.lastFin = 0, false, false
}

func (w *wsDir) frame(b []byte) (int, bool) {
	if len(b) < 2 {
		return 0, false
	}
	fin, rsv1, op := b[0]&0x80 != 0, b[0]&0x40 != 0, int(b[0]&0x0f)
	masked := b[1]&0x80 != 0
	length := int64(b[1] & 0x7f)
	hl := 2
	switch length {
	case 126:
		if len(b) < 4 {
			return 0, false
		}
		length, hl = int64(binary.BigEndian.Uint16(b[2:4])), 4
	case 127:
		if len(b) < 10 {
			return 0, false
		}
		wide := binary.BigEndian.Uint64(b[2:10])
		if wide>>63 != 0 {
			w.abandon()
			return 0, false
		}
		length, hl = int64(wide), 10
	}
	var mask []byte
	if masked {
		if len(b) < hl+4 {
			return 0, false
		}
		mask, hl = b[hl:hl+4], hl+4
	}
	if length > wsMaxMessage {
		avail := int64(len(b) - hl)
		if op >= 8 {
			if avail >= length {
				return hl + int(length), true
			}
			w.skip = length - avail
			return len(b), true
		}
		w.begin(op, rsv1)
		w.over, w.msg = true, nil
		w.lastFin = fin
		if avail >= length {
			w.finishFrame()
			return hl + int(length), true
		}
		w.skip = length - avail
		return len(b), true
	}
	if int64(len(b)-hl) < length {
		return 0, false
	}
	payload := append([]byte(nil), b[hl:hl+int(length)]...)
	if mask != nil {
		for i := range payload {
			payload[i] ^= mask[i%4]
		}
	}
	if op >= 8 {
		return hl + int(length), true
	}
	w.begin(op, rsv1)
	if !w.over {
		if len(w.msg)+len(payload) > wsMaxMessage {
			w.over, w.msg = true, nil
		} else {
			w.msg = append(w.msg, payload...)
		}
	}
	w.lastFin = fin
	w.finishFrame()
	return hl + int(length), true
}

func (w *wsDir) begin(op int, rsv1 bool) {
	if op == 0 || op >= 8 {
		return
	}
	w.msgOp, w.msg, w.comp, w.over = op, w.msg[:0], rsv1 && w.deflate, false
}

func (w *wsDir) finishFrame() {
	if !w.lastFin {
		return
	}
	w.lastFin = false
	op, data, comp, over := w.msgOp, w.msg, w.comp, w.over
	w.msg, w.over = nil, false
	if over {
		if comp && w.takeover {
			w.lostDict = true
		}
		return
	}
	if comp {
		if w.lostDict {
			return
		}
		out, ok := w.inflate(data)
		if !ok {
			w.lostDict = true
			return
		}
		data = out
	}
	text := string(data)
	if op == 2 {
		text = base64.StdEncoding.EncodeToString(data)
	}
	w.t.rec.WSFrame(w.key, w.sent, op, text)
}

func (w *wsDir) inflate(p []byte) ([]byte, bool) {
	in := append(append([]byte(nil), p...), 0, 0, 0xff, 0xff)
	r := flate.NewReaderDict(bytes.NewReader(in), w.dict)
	out, err := io.ReadAll(io.LimitReader(r, wsMaxMessage+1))
	if err != nil && err != io.ErrUnexpectedEOF {
		return nil, false
	}
	if len(out) > wsMaxMessage {
		return nil, false
	}
	if w.takeover {
		w.dict = append(w.dict, out...)
		if len(w.dict) > wsWindow {
			w.dict = append([]byte(nil), w.dict[len(w.dict)-wsWindow:]...)
		}
	}
	return out, true
}
