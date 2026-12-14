package mitm

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"time"
)

const (
	wsFrameCap   = 1 << 20
	wsRelayChunk = 32 << 10
)

var wsCloseGrace = 5 * time.Second

func (p *Proxy) interceptWebSocket(client *tls.Conn, br *bufio.Reader, host, port, upstreamAddr string, req *http.Request, flow *Flow) {
	defer p.markEnded(flow)

	dialCtx, cancel := context.WithTimeout(p.ctx(), 15*time.Second)
	var raw net.Conn
	var err error
	if upstreamAddr != "" {
		raw, err = (&net.Dialer{KeepAlive: 30 * time.Second}).DialContext(dialCtx, "tcp", upstreamAddr)
	} else {
		raw, err = p.dialUpstream(dialCtx, "tcp", host, port)
	}
	cancel()
	if err != nil {
		p.Store.Update(flow, func() { flow.Error = "ws dial: " + err.Error(); flow.StatusCode = 502 })
		return
	}
	p.trackConn(raw)
	defer p.untrackConn(raw)
	upstream := tls.Client(raw, &tls.Config{
		ServerName: host,
		RootCAs:    interceptDialRoots,
		MinVersion: tls.VersionTLS12,
		NextProtos: []string{"http/1.1"},
	})
	if err := upstream.HandshakeContext(p.ctx()); err != nil {
		_ = raw.Close()
		p.Store.Update(flow, func() { flow.Error = "ws tls: " + err.Error(); flow.StatusCode = 502 })
		return
	}
	defer func() { _ = upstream.Close() }()

	_, _ = io.WriteString(upstream, req.Method+" "+req.URL.RequestURI()+" HTTP/1.1\r\n")
	_, _ = io.WriteString(upstream, "Host: "+req.Host+"\r\n")
	_ = req.Header.Write(upstream)
	_, _ = io.WriteString(upstream, "\r\n")

	ur := bufio.NewReader(upstream)
	resp, err := http.ReadResponse(ur, req)
	if err != nil {
		p.Store.Update(flow, func() { flow.Error = "ws handshake: " + err.Error(); flow.StatusCode = 502 })
		return
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		p.relayRefusedUpgrade(client, resp, flow)
		return
	}
	_, _ = io.WriteString(client, "HTTP/1.1 "+resp.Status+"\r\n")
	_ = resp.Header.Write(client)
	_, _ = io.WriteString(client, "\r\n")

	p.Store.Update(flow, func() {
		flow.StatusCode = resp.StatusCode
		flow.Status = resp.Status
		flow.RespHeaders = collectHeaders(resp.Header)
	})

	wsURL := "wss://" + host + req.URL.RequestURI()
	ends := make(chan bool, 2)
	go func() { ends <- p.pumpWS(br, upstream, flow.ID, wsURL, true) }()
	go func() { ends <- p.pumpWS(ur, client, flow.ID, wsURL, false) }()
	pending := 1
	if <-ends {
		grace := time.NewTimer(wsCloseGrace)
		select {
		case <-ends:
			pending = 0
		case <-grace.C:
		case <-p.ctx().Done():
		}
		grace.Stop()
	}
	_ = upstream.Close()
	_ = client.Close()
	for ; pending > 0; pending-- {
		<-ends
	}
	p.Store.Update(flow, func() { flow.TunnelClosed = true })
}

func (p *Proxy) relayRefusedUpgrade(client io.Writer, resp *http.Response, flow *Flow) {
	body, rerr := readLimited(resp.Body, maxBodyForward)
	_ = resp.Body.Close()
	headers := collectHeaders(resp.Header)
	captured := body
	if len(captured) > maxCaptureBody {
		captured = append([]byte(nil), captured[:maxCaptureBody]...)
	}
	p.Store.Update(flow, func() {
		flow.StatusCode = resp.StatusCode
		flow.Status = resp.Status
		flow.RespHeaders = headers
		flow.RespBody = captured
		flow.RespSize = int64(len(body))
		if rerr != nil {
			flow.Error = "ws handshake body: " + rerr.Error()
		}
	})
	if rerr != nil {
		_, _ = io.WriteString(client, "HTTP/1.1 502 Bad Gateway\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
		return
	}
	out := resp.Header.Clone()
	stripHopByHop(out)
	out.Set("Content-Length", strconv.Itoa(len(body)))
	out.Set("Connection", "close")
	_, _ = io.WriteString(client, "HTTP/1.1 "+resp.Status+"\r\n")
	_ = out.Write(client)
	_, _ = io.WriteString(client, "\r\n")
	_, _ = client.Write(body)
}

func (p *Proxy) pumpWS(r *bufio.Reader, w io.Writer, flowID uint64, url string, toServer bool) bool {
	record := func(op byte, payload []byte) {
		p.WS.Add(&WSMessage{
			FlowID:   flowID,
			URL:      url,
			ToServer: toServer,
			Opcode:   op,
			Payload:  payload,
			Time:     time.Now(),
		})
	}
	var (
		assembling bool
		firstOp    byte
		assembled  []byte
	)
	for {
		head, payload, err := relayWSFrame(r, w)
		if err != nil {
			return false
		}
		switch {
		case head.opcode >= 0x8:
			record(head.opcode, payload)
		case head.opcode == 0x0 && assembling:
			if room := wsFrameCap - len(assembled); room > 0 {
				if len(payload) > room {
					payload = payload[:room]
				}
				assembled = append(assembled, payload...)
			}
			if head.fin {
				record(firstOp, assembled)
				assembling, assembled = false, nil
			}
		case head.opcode != 0x0 && !head.fin:
			assembling, firstOp = true, head.opcode
			assembled = append([]byte(nil), payload...)
		default:
			record(head.opcode, payload)
		}
		if head.opcode == 0x8 {
			return true
		}
	}
}

type wsFrameHead struct {
	fin    bool
	opcode byte
	masked bool
	key    [4]byte
	length uint64
	wire   []byte
}

func readWSFrameHead(r *bufio.Reader) (wsFrameHead, error) {
	var h wsFrameHead
	var hdr [2]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return h, err
	}
	h.wire = append(h.wire, hdr[0], hdr[1])
	h.fin = hdr[0]&0x80 != 0
	h.opcode = hdr[0] & 0x0f
	h.masked = hdr[1]&0x80 != 0
	h.length = uint64(hdr[1] & 0x7f)

	switch h.length {
	case 126:
		var ext [2]byte
		if _, err := io.ReadFull(r, ext[:]); err != nil {
			return h, err
		}
		h.wire = append(h.wire, ext[:]...)
		h.length = uint64(binary.BigEndian.Uint16(ext[:]))
	case 127:
		var ext [8]byte
		if _, err := io.ReadFull(r, ext[:]); err != nil {
			return h, err
		}
		h.wire = append(h.wire, ext[:]...)
		h.length = binary.BigEndian.Uint64(ext[:])
		if h.length>>63 != 0 {
			return h, errors.New("ws frame length has the reserved bit set")
		}
	}
	if h.masked {
		if _, err := io.ReadFull(r, h.key[:]); err != nil {
			return h, err
		}
		h.wire = append(h.wire, h.key[:]...)
	}
	return h, nil
}

func relayWSFrame(r *bufio.Reader, w io.Writer) (wsFrameHead, []byte, error) {
	head, err := readWSFrameHead(r)
	if err != nil {
		return head, nil, err
	}
	keep := head.length
	if keep > wsFrameCap {
		keep = wsFrameCap
	}
	payload := make([]byte, 0, keep)

	chunk := head.length
	if chunk > wsRelayChunk {
		chunk = wsRelayChunk
	}
	buf := make([]byte, len(head.wire), len(head.wire)+int(chunk))
	copy(buf, head.wire)
	remaining := head.length
	offset := uint64(0)
	for {
		n := remaining
		if room := uint64(cap(buf) - len(buf)); n > room {
			n = room
		}
		start := len(buf)
		buf = buf[:start+int(n)]
		if _, err := io.ReadFull(r, buf[start:]); err != nil {
			return head, nil, err
		}
		for i := start; i < len(buf) && uint64(len(payload)) < keep; i++ {
			b := buf[i]
			if head.masked {
				b ^= head.key[(offset+uint64(i-start))&3]
			}
			payload = append(payload, b)
		}
		if _, err := w.Write(buf); err != nil {
			return head, nil, err
		}
		offset += n
		remaining -= n
		if remaining == 0 {
			return head, payload, nil
		}
		buf = buf[:0]
	}
}
