//go:build linux

package wlnest

import (
	"encoding/binary"
	"errors"
	"math"
	"net"
	"strconv"

	"golang.org/x/sys/unix"
)

const serverIDBase = 0xff000000

var order = binary.LittleEndian

type reader struct {
	c   *client
	b   []byte
	bad bool
}

func (r *reader) u32() uint32 {
	if len(r.b) < 4 {
		r.bad = true
		return 0
	}
	v := order.Uint32(r.b)
	r.b = r.b[4:]
	return v
}

func (r *reader) i32() int { return int(int32(r.u32())) }

func (r *reader) fixed() float64 { return float64(int32(r.u32())) / 256 }

func (r *reader) bytes() []byte {
	n := uint64(r.u32())
	padded := (n + 3) &^ 3
	if padded > uint64(len(r.b)) {
		r.bad = true
		return nil
	}
	v := r.b[:n]
	r.b = r.b[padded:]
	return v
}

func (r *reader) str() string {
	v := r.bytes()
	if len(v) > 0 && v[len(v)-1] == 0 {
		v = v[:len(v)-1]
	}
	return string(v)
}

func (r *reader) fd() int {
	if len(r.c.fds) == 0 {
		r.bad = true
		return -1
	}
	fd := r.c.fds[0]
	r.c.fds = r.c.fds[1:]
	return fd
}

type msg struct {
	c   *client
	buf []byte
	fds []int
}

func (c *client) ev(id uint32, op uint16) *msg {
	m := &msg{c: c, buf: make([]byte, 8, 32)}
	order.PutUint32(m.buf, id)
	order.PutUint16(m.buf[4:], op)
	return m
}

func (m *msg) u(v uint32) *msg {
	m.buf = order.AppendUint32(m.buf, v)
	return m
}

func (m *msg) i(v int) *msg { return m.u(uint32(int32(v))) }

func (m *msg) fixed(v float64) *msg { return m.u(uint32(int32(math.Round(v * 256)))) }

func (m *msg) arr(v []byte) *msg {
	m.u(uint32(len(v)))
	m.buf = append(m.buf, v...)
	for len(m.buf)%4 != 0 {
		m.buf = append(m.buf, 0)
	}
	return m
}

func (m *msg) str(v string) *msg {
	m.u(uint32(len(v) + 1))
	m.buf = append(m.buf, v...)
	m.buf = append(m.buf, 0)
	for len(m.buf)%4 != 0 {
		m.buf = append(m.buf, 0)
	}
	return m
}

func (m *msg) nstr(v string) *msg {
	if v == "" {
		return m.u(0)
	}
	return m.str(v)
}

func (m *msg) fd(fd int) *msg {
	m.fds = append(m.fds, fd)
	return m
}

func (m *msg) end() {
	c := m.c
	if c.dead {
		for _, fd := range m.fds {
			_ = unix.Close(fd)
		}
		return
	}
	order.PutUint16(m.buf[6:], uint16(len(m.buf)))
	if len(m.fds) > 0 {
		c.flush()
		c.enqueue(packet{b: m.buf, fds: m.fds})
		return
	}
	c.out = append(c.out, m.buf...)
}

type packet struct {
	b   []byte
	fds []int
}

const maxQueued = 16 << 20

func (c *client) flush() {
	if c.dead || len(c.out) == 0 {
		c.out = c.out[:0]
		return
	}
	c.enqueue(packet{b: append([]byte(nil), c.out...)})
	c.out = c.out[:0]
}

func (c *client) enqueue(p packet) {
	c.wmu.Lock()
	if c.wclosed || c.queued+len(p.b) > maxQueued {
		overflow, pending := !c.wclosed, c.queued
		c.wmu.Unlock()
		for _, fd := range p.fds {
			_ = unix.Close(fd)
		}
		if overflow {
			logLine("wlnest: a client stopped reading, ", strconv.Itoa(pending), " bytes pending")
			c.dead = true
			_ = c.conn.Close()
		}
		return
	}
	c.queue = append(c.queue, p)
	c.queued += len(p.b)
	select {
	case c.wwake <- struct{}{}:
	default:
	}
	c.wmu.Unlock()
}

func (c *client) writer() {
	for range c.wwake {
		for {
			c.wmu.Lock()
			if len(c.queue) == 0 {
				c.wmu.Unlock()
				break
			}
			p := c.queue[0]
			c.queue = c.queue[1:]
			c.wmu.Unlock()
			err := c.send(p)
			c.wmu.Lock()
			c.queued -= len(p.b)
			c.wmu.Unlock()
			if err != nil {
				c.stopWriter()
				_ = c.conn.Close()
				return
			}
		}
	}
}

func (c *client) send(p packet) error {
	defer func() {
		for _, fd := range p.fds {
			_ = unix.Close(fd)
		}
	}()
	var oob []byte
	if len(p.fds) > 0 {
		oob = unix.UnixRights(p.fds...)
	}
	b := p.b
	for len(b) > 0 {
		n, _, err := c.conn.WriteMsgUnix(b, oob, nil)
		if err != nil {
			return err
		}
		b = b[n:]
		oob = nil
	}
	return nil
}

func (c *client) stopWriter() {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if c.wclosed {
		return
	}
	c.wclosed = true
	for _, p := range c.queue {
		for _, fd := range p.fds {
			_ = unix.Close(fd)
		}
	}
	c.queue, c.queued = nil, 0
	close(c.wwake)
}

var errTruncated = errors.New("file descriptors were cut off")

func readMsg(conn *net.UnixConn, buf, oob []byte) (n int, fds []int, err error) {
	n, oobn, flags, _, err := conn.ReadMsgUnix(buf, oob)
	if oobn > 0 {
		msgs, perr := unix.ParseSocketControlMessage(oob[:oobn])
		if perr == nil {
			for _, m := range msgs {
				if got, rerr := unix.ParseUnixRights(&m); rerr == nil {
					fds = append(fds, got...)
				}
			}
		}
	}
	if err == nil && flags&unix.MSG_CTRUNC != 0 {
		err = errTruncated
	}
	if err != nil {
		return 0, fds, err
	}
	return n, fds, nil
}
