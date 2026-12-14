package tlstap

import (
	"bufio"
	"bytes"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"rete/pkg/har"
)

const (
	tapBacklog   = 32 << 20
	tapKeyWait   = 3 * time.Second
	tapHelloWait = 15 * time.Second
	tapKeyLimit  = 4096
	maxBody      = 2 << 20
	maxPostData  = 1 << 20
)

var errTapBroken = errors.New("traffic tap gave up on the connection")

type Recorder interface {
	Begin(key string, e har.Entry)
	Update(key string, fn func(e *har.Entry))
	End(key string, fn func(e *har.Entry))
	Grow(key string, n int64)
	WSFrame(key string, sent bool, opcode int, data string)
	Drop()
}

type Tap struct {
	rec      Recorder
	keys     *keyLog
	pageRef  string
	navigate func(url string)
	seq      atomic.Uint64
	done     chan struct{}
	once     sync.Once
}

func New(rec Recorder, keylogPath, pageRef string, navigate func(string)) *Tap {
	return &Tap{
		rec:      rec,
		keys:     newKeyLog(keylogPath),
		pageRef:  pageRef,
		navigate: navigate,
		done:     make(chan struct{}),
	}
}

func (t *Tap) Close() {
	t.once.Do(func() { close(t.done) })
	t.rec.Drop()
}

func (t *Tap) Closed() bool {
	select {
	case <-t.done:
		return true
	default:
		return false
	}
}

func (t *Tap) Tunnel(host string, remote net.Addr) (up, down io.Writer, finish func()) {
	c := t.newConn(host, remote)
	go c.run()
	return c.up, c.down, func() {
		c.up.close()
		c.down.close()
	}
}

func (t *Tap) newConn(host string, remote net.Addr) *tapConn {
	c := &tapConn{
		t:         t,
		id:        t.seq.Add(1),
		host:      host,
		up:        newTapStream(),
		down:      newTapStream(),
		upPlain:   newTapStream(),
		downPlain: newTapStream(),
		hello:     make(chan struct{}),
	}
	if a, ok := remote.(*net.TCPAddr); ok {
		c.ip = a.IP.String()
	}
	return c
}

type tapStream struct {
	mu     sync.Mutex
	cond   *sync.Cond
	buf    []byte
	closed bool
	broken bool
}

func newTapStream() *tapStream {
	s := &tapStream{}
	s.cond = sync.NewCond(&s.mu)
	return s
}

func (s *tapStream) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.broken || s.closed {
		return len(p), nil
	}
	if len(s.buf)+len(p) > tapBacklog {
		s.broken, s.buf = true, nil
		s.cond.Broadcast()
		return len(p), nil
	}
	s.buf = append(s.buf, p...)
	s.cond.Signal()
	return len(p), nil
}

func (s *tapStream) Read(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for len(s.buf) == 0 && !s.closed && !s.broken {
		s.cond.Wait()
	}
	if s.broken {
		return 0, errTapBroken
	}
	if len(s.buf) == 0 {
		return 0, io.EOF
	}
	n := copy(p, s.buf)
	s.buf = s.buf[n:]
	if len(s.buf) == 0 {
		s.buf = nil
	}
	return n, nil
}

func (s *tapStream) close() {
	s.mu.Lock()
	s.closed = true
	s.cond.Broadcast()
	s.mu.Unlock()
}

func (s *tapStream) abort() {
	s.mu.Lock()
	s.broken, s.buf = true, nil
	s.cond.Broadcast()
	s.mu.Unlock()
}

type keyLog struct {
	path string

	mu   sync.Mutex
	off  int64
	rest []byte
	m    map[string]map[string][]byte
}

func newKeyLog(path string) *keyLog {
	return &keyLog{path: path, m: make(map[string]map[string][]byte)}
}

func (k *keyLog) readLocked() {
	f, err := os.Open(k.path)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	if st, err := f.Stat(); err == nil && st.Size() < k.off {
		k.off, k.rest = 0, nil
	}
	if _, err := f.Seek(k.off, io.SeekStart); err != nil {
		return
	}
	data, err := io.ReadAll(io.LimitReader(f, 16<<20))
	if err != nil || len(data) == 0 {
		return
	}
	k.off += int64(len(data))
	data = append(k.rest, data...)
	end := bytes.LastIndexByte(data, '\n')
	if end < 0 {
		k.rest = data
		return
	}
	k.rest = append([]byte(nil), data[end+1:]...)
	for _, line := range strings.Split(string(data[:end]), "\n") {
		parts := strings.Fields(line)
		if len(parts) != 3 || strings.HasPrefix(parts[0], "#") {
			continue
		}
		secret, err := hex.DecodeString(parts[2])
		if err != nil {
			continue
		}
		cr := strings.ToLower(parts[1])
		if k.m[cr] == nil {
			if len(k.m) >= tapKeyLimit {
				k.m = make(map[string]map[string][]byte)
			}
			k.m[cr] = make(map[string][]byte)
		}
		k.m[cr][parts[0]] = secret
	}
}

func (k *keyLog) lookup(cr []byte, label string) []byte {
	key := hex.EncodeToString(cr)
	k.mu.Lock()
	defer k.mu.Unlock()
	if v := k.m[key][label]; v != nil {
		return v
	}
	k.readLocked()
	return k.m[key][label]
}

func (k *keyLog) wait(cr []byte, label string, stop <-chan struct{}) []byte {
	deadline := time.Now().Add(tapKeyWait)
	for {
		if v := k.lookup(cr, label); v != nil {
			return v
		}
		if time.Now().After(deadline) {
			return nil
		}
		select {
		case <-stop:
			return nil
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func (k *keyLog) forget(cr []byte) {
	if len(cr) == 0 {
		return
	}
	k.mu.Lock()
	delete(k.m, hex.EncodeToString(cr))
	k.mu.Unlock()
}

type tapConn struct {
	t    *Tap
	id   uint64
	host string
	ip   string

	up, down           *tapStream
	upPlain, downPlain *tapStream

	hello     chan struct{}
	helloOnce sync.Once

	mu           sync.Mutex
	clientRandom []byte
	serverRandom []byte
	suite        uint16
	tls13        bool
	helloOK      bool
	secure       atomic.Bool
}

func (c *tapConn) run() {
	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		c.decode(true)
		c.upPlain.close()
	}()
	go func() {
		defer wg.Done()
		c.decode(false)
		c.downPlain.close()
	}()
	go func() {
		defer wg.Done()
		c.serveHTTP()
	}()
	wg.Wait()
	c.mu.Lock()
	cr := c.clientRandom
	c.mu.Unlock()
	c.t.keys.forget(cr)
}

func (c *tapConn) fail() {
	c.helloOnce.Do(func() { close(c.hello) })
	c.up.abort()
	c.down.abort()
	c.upPlain.abort()
	c.downPlain.abort()
}

func (c *tapConn) announce(ok bool) {
	c.mu.Lock()
	c.helloOK = ok
	c.mu.Unlock()
	c.helloOnce.Do(func() { close(c.hello) })
}

func (c *tapConn) awaitHello() bool {
	select {
	case <-c.hello:
	case <-c.t.done:
		return false
	case <-time.After(tapHelloWait):
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.helloOK
}

func (c *tapConn) helloNow() (ok, known bool) {
	select {
	case <-c.hello:
	default:
		return false, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.helloOK, true
}

func (c *tapConn) params() (cr, sr []byte, suite uint16, tls13 bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.clientRandom, c.serverRandom, c.suite, c.tls13
}

func (c *tapConn) key(id string) string {
	return "tap:" + strconv.FormatUint(c.id, 10) + ":" + id
}

func (c *tapConn) origin() string {
	scheme := "http"
	if c.secure.Load() {
		scheme = "https"
	}
	host := c.host
	if h, port, err := net.SplitHostPort(host); err == nil {
		if (scheme == "https" && port == "443") || (scheme == "http" && port == "80") {
			host = h
			if strings.Contains(h, ":") {
				host = "[" + h + "]"
			}
		}
	}
	return scheme + "://" + host
}

func readFull(r *bufio.Reader, n int) ([]byte, error) {
	b := make([]byte, n)
	_, err := io.ReadFull(r, b)
	return b, err
}
