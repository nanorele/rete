package ws

import (
	"bufio"
	"crypto/rand"
	"errors"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var ErrConnClosed = errors.New("ws: connection closed")

const violationCloseTimeout = 2 * time.Second

type Conn struct {
	rwc      net.Conn
	br       *bufio.Reader
	isClient bool
	reasm    Reassembler
	inflater *Inflater
	deflater *Deflater

	writeMu sync.Mutex
	closed  bool
	closeMu sync.Mutex

	writeTimeout atomic.Int64
}

func (c *Conn) SetWriteTimeout(d time.Duration) { c.writeTimeout.Store(int64(d)) }

func NewConn(rwc net.Conn, br *bufio.Reader, isClient bool, ext ExtParams) (*Conn, error) {
	if br == nil {
		br = bufio.NewReader(rwc)
	}
	c := &Conn{
		rwc:      rwc,
		br:       br,
		isClient: isClient,
	}
	if ext.Negotiated {
		c.inflater = NewInflater(serverNoContextForReader(isClient, ext))
		df, err := NewDeflater(serverNoContextForWriter(isClient, ext))
		if err != nil {
			return nil, err
		}
		c.deflater = df
	}
	return c, nil
}

func serverNoContextForReader(isClient bool, ext ExtParams) bool {
	if isClient {
		return ext.ServerNoContextTakeover
	}
	return ext.ClientNoContextTakeover
}

func serverNoContextForWriter(isClient bool, ext ExtParams) bool {
	if isClient {
		return ext.ClientNoContextTakeover
	}
	return ext.ServerNoContextTakeover
}

func (c *Conn) Underlying() net.Conn { return c.rwc }

func (c *Conn) ReadMessage() (Opcode, []byte, error) {
	for {
		hdr, payload, err := ReadFrame(c.br)
		if err != nil {
			return 0, nil, c.fail(err)
		}
		if c.isClient && hdr.Masked {
			return 0, nil, c.fail(ErrMaskedFromServer)
		}
		if !c.isClient && !hdr.Masked && !hdr.Opcode.IsControl() && hdr.Length > 0 {
			return 0, nil, c.fail(ErrUnmaskedFromClient)
		}
		if err := c.checkFrame(hdr, payload); err != nil {
			return 0, nil, c.fail(err)
		}
		asm, ready, err := c.reasm.Step(hdr, payload)
		if err != nil {
			return 0, nil, c.fail(err)
		}
		if !ready {
			continue
		}
		if asm.Control {
			return asm.Opcode, asm.Payload, nil
		}
		if asm.Compressed && c.inflater != nil {
			data, err := c.inflater.Inflate(asm.Payload)
			if err != nil {
				return 0, nil, err
			}
			return asm.Opcode, data, nil
		}
		return asm.Opcode, asm.Payload, nil
	}
}

func (c *Conn) checkFrame(hdr Header, payload []byte) error {
	switch hdr.Opcode {
	case OpContinuation, OpText, OpBinary, OpClose, OpPing, OpPong:
	default:
		return ErrInvalidOpcode
	}
	if hdr.RSV2 || hdr.RSV3 {
		return ErrReservedBits
	}
	if hdr.RSV1 && hdr.Opcode != OpContinuation && (c.inflater == nil || hdr.Opcode.IsControl()) {
		return ErrReservedBits
	}
	if hdr.Opcode == OpClose {
		return checkClosePayload(payload)
	}
	return nil
}

func violationCloseCode(err error) (CloseCode, bool) {
	if errors.Is(err, ErrMessageTooLarge) {
		return CloseMessageTooBig, true
	}
	for _, violation := range []error{
		ErrReservedBits, ErrInvalidOpcode, ErrBadClosePayload,
		ErrMaskedFromServer, ErrUnmaskedFromClient,
		ErrControlFrameTooLong, ErrControlFrameNotFinal,
		ErrUnexpectedContinuation, ErrUnexpectedDataFrame, ErrUnexpectedRSV1,
	} {
		if errors.Is(err, violation) {
			return CloseProtocolError, true
		}
	}
	return 0, false
}

func (c *Conn) fail(err error) error {
	code, violation := violationCloseCode(err)
	if !violation || c.rwc == nil || !c.writeMu.TryLock() {
		return err
	}
	defer c.writeMu.Unlock()
	if c.isDead() {
		return err
	}
	hdr := Header{FIN: true, Opcode: OpClose, Masked: c.isClient}
	if c.isClient {
		if _, rerr := rand.Read(hdr.MaskKey[:]); rerr != nil {
			return err
		}
	}
	_ = c.rwc.SetWriteDeadline(time.Now().Add(violationCloseTimeout))
	_ = WriteFrame(c.rwc, hdr, MakeClosePayload(code, strings.TrimPrefix(err.Error(), "ws: ")))
	_ = c.rwc.SetWriteDeadline(time.Time{})
	return err
}

func (c *Conn) WriteMessage(op Opcode, payload []byte) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if c.isDead() {
		return ErrConnClosed
	}
	hdr := Header{FIN: true, Opcode: op, Masked: c.isClient, Length: uint64(len(payload))}
	if c.isClient {
		if _, err := rand.Read(hdr.MaskKey[:]); err != nil {
			return err
		}
	}
	if c.deflater != nil && (op == OpText || op == OpBinary) && len(payload) > 0 {
		compressed, err := c.deflater.Deflate(payload)
		if err != nil {
			return err
		}
		payload = compressed
		hdr.RSV1 = true
		hdr.Length = uint64(len(payload))
	}
	timeout := time.Duration(c.writeTimeout.Load())
	if timeout > 0 {
		_ = c.rwc.SetWriteDeadline(time.Now().Add(timeout))
	}
	err := WriteFrame(c.rwc, hdr, payload)
	if err != nil && timeout > 0 {
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			_ = c.Close()
		}
	}
	return err
}

func (c *Conn) WriteClose(code CloseCode, reason string) error {
	return c.WriteMessage(OpClose, MakeClosePayload(code, reason))
}

func (c *Conn) Close() error {
	c.closeMu.Lock()
	if c.closed {
		c.closeMu.Unlock()
		return nil
	}
	c.closed = true
	c.closeMu.Unlock()
	if c.inflater != nil {
		_ = c.inflater.Close()
	}
	if c.deflater != nil {
		_ = c.deflater.Close()
	}
	return c.rwc.Close()
}

func (c *Conn) isDead() bool {
	c.closeMu.Lock()
	defer c.closeMu.Unlock()
	return c.closed
}
