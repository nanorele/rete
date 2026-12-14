package tlstap

import (
	"bufio"
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/binary"
	"errors"
	"hash"
	"io"

	"golang.org/x/crypto/chacha20poly1305"
)

const (
	recChangeCipher = 20
	recAlert        = 21
	recHandshake    = 22
	recAppData      = 23
	maxRecordLen    = 16384 + 2048
)

var helloRetryRandom = []byte{
	0xCF, 0x21, 0xAD, 0x74, 0xE5, 0x9A, 0x61, 0x11, 0xBE, 0x1D, 0x8C, 0x02, 0x1E, 0x65, 0xB8, 0x91,
	0xC2, 0xA2, 0x11, 0x16, 0x7A, 0xBB, 0x8C, 0x5E, 0x07, 0x9E, 0x09, 0xE2, 0xC8, 0xA8, 0x33, 0x9C,
}

var errUndecryptable = errors.New("record could not be decrypted")

func (c *tapConn) decode(client bool) {
	src, dst := c.down, c.downPlain
	if client {
		src, dst = c.up, c.upPlain
	}
	r := bufio.NewReaderSize(src, 64<<10)
	first, err := r.Peek(1)
	if err != nil {
		return
	}
	if first[0] != recHandshake {
		if client {
			c.announce(false)
		}
		_, _ = io.Copy(dst, r)
		return
	}
	if client {
		c.secure.Store(true)
	}
	var hs []byte
	var keys recordKeys
	encrypting := false
	for {
		hdr, err := readFull(r, 5)
		if err != nil {
			return
		}
		n := int(binary.BigEndian.Uint16(hdr[3:5]))
		if n > maxRecordLen {
			c.fail()
			return
		}
		body, err := readFull(r, n)
		if err != nil {
			return
		}
		typ := hdr[0]
		switch {
		case typ == recChangeCipher:
			if keys == nil {
				ok, known := true, true
				if client {
					ok = c.awaitHello()
				} else {
					ok, known = c.helloNow()
				}
				if !known {
					continue
				}
				if !ok {
					c.fail()
					return
				}
			}
			if _, _, _, tls13 := c.params(); !tls13 {
				encrypting = true
			}
		case typ == recHandshake && !encrypting:
			hs = append(hs, body...)
			hs = c.handshake(client, hs)
		case typ == recAlert && !encrypting:
			return
		case typ == recAppData || encrypting:
			if keys == nil {
				if !c.awaitHello() {
					c.fail()
					return
				}
				keys = c.newKeys(client)
				if keys == nil {
					c.fail()
					return
				}
			}
			plain, inner, err := keys.open(hdr, body)
			if err != nil {
				c.fail()
				return
			}
			switch inner {
			case recAppData:
				if _, err := dst.Write(plain); err != nil {
					return
				}
			case recAlert:
				return
			}
		}
	}
}

func (c *tapConn) handshake(client bool, hs []byte) []byte {
	for len(hs) >= 4 {
		n := int(hs[1])<<16 | int(hs[2])<<8 | int(hs[3])
		if len(hs) < 4+n {
			return hs
		}
		msg := hs[:4+n]
		hs = hs[4+n:]
		switch {
		case client && msg[0] == 1 && len(msg) >= 38:
			c.mu.Lock()
			if c.clientRandom == nil {
				c.clientRandom = append([]byte(nil), msg[6:38]...)
			}
			c.mu.Unlock()
		case !client && msg[0] == 2:
			c.serverHello(msg)
		}
	}
	return hs
}

func (c *tapConn) serverHello(msg []byte) {
	if len(msg) < 39 {
		c.announce(false)
		return
	}
	random := msg[6:38]
	if bytes.Equal(random, helloRetryRandom) {
		return
	}
	p := 38
	sid := int(msg[p])
	p += 1 + sid
	if len(msg) < p+3 {
		c.announce(false)
		return
	}
	suite := binary.BigEndian.Uint16(msg[p : p+2])
	p += 3
	tls13 := false
	if len(msg) >= p+2 {
		ext := msg[p+2:]
		for len(ext) >= 4 {
			typ := binary.BigEndian.Uint16(ext[0:2])
			l := int(binary.BigEndian.Uint16(ext[2:4]))
			if len(ext) < 4+l {
				break
			}
			if typ == 0x002b && l == 2 && binary.BigEndian.Uint16(ext[4:6]) == 0x0304 {
				tls13 = true
			}
			ext = ext[4+l:]
		}
	}
	c.mu.Lock()
	c.serverRandom = append([]byte(nil), random...)
	c.suite, c.tls13 = suite, tls13
	c.mu.Unlock()
	c.announce(true)
}

type recordKeys interface {
	open(hdr, body []byte) (plain []byte, inner byte, err error)
}

func (c *tapConn) newKeys(client bool) recordKeys {
	cr, sr, suite, tls13 := c.params()
	if cr == nil {
		return nil
	}
	if tls13 {
		spec, ok := tls13Suites[suite]
		if !ok {
			return nil
		}
		labels := [3]string{"", "SERVER_HANDSHAKE_TRAFFIC_SECRET", "SERVER_TRAFFIC_SECRET_0"}
		if client {
			labels = [3]string{"CLIENT_EARLY_TRAFFIC_SECRET", "CLIENT_HANDSHAKE_TRAFFIC_SECRET", "CLIENT_TRAFFIC_SECRET_0"}
		}
		return &tls13Keys{c: c, spec: spec, cr: cr, labels: labels, stage: -1}
	}
	spec, ok := tls12Suites[suite]
	if !ok {
		return nil
	}
	master := c.t.keys.wait(cr, "CLIENT_RANDOM", c.t.done)
	if master == nil {
		return nil
	}
	return newTLS12Keys(spec, master, cr, sr, client)
}

type suiteSpec struct {
	keyLen int
	ivLen  int
	hash   func() hash.Hash
	chacha bool
}

var tls13Suites = map[uint16]suiteSpec{
	0x1301: {keyLen: 16, ivLen: 12, hash: sha256.New},
	0x1302: {keyLen: 32, ivLen: 12, hash: sha512.New384},
	0x1303: {keyLen: 32, ivLen: 12, hash: sha256.New, chacha: true},
}

var tls12Suites = map[uint16]suiteSpec{
	0xC02B: {keyLen: 16, ivLen: 4, hash: sha256.New},
	0xC02F: {keyLen: 16, ivLen: 4, hash: sha256.New},
	0x009C: {keyLen: 16, ivLen: 4, hash: sha256.New},
	0xC02C: {keyLen: 32, ivLen: 4, hash: sha512.New384},
	0xC030: {keyLen: 32, ivLen: 4, hash: sha512.New384},
	0x009D: {keyLen: 32, ivLen: 4, hash: sha512.New384},
	0xCCA8: {keyLen: 32, ivLen: 12, hash: sha256.New, chacha: true},
	0xCCA9: {keyLen: 32, ivLen: 12, hash: sha256.New, chacha: true},
}

func newAEAD(spec suiteSpec, key []byte) (cipher.AEAD, error) {
	if spec.chacha {
		return chacha20poly1305.New(key)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func expandLabel(h func() hash.Hash, secret []byte, label string, length int) ([]byte, error) {
	full := "tls13 " + label
	info := make([]byte, 0, 4+len(full))
	info = append(info, byte(length>>8), byte(length), byte(len(full)))
	info = append(info, full...)
	info = append(info, 0)
	return hkdf.Expand(h, secret, string(info), length)
}

type tls13Keys struct {
	c      *tapConn
	spec   suiteSpec
	cr     []byte
	labels [3]string

	stage  int
	secret []byte
	aead   cipher.AEAD
	iv     []byte
	seq    uint64
}

type trafficKey struct {
	aead cipher.AEAD
	iv   []byte
}

func (k *tls13Keys) derive(secret []byte) (trafficKey, error) {
	key, err := expandLabel(k.spec.hash, secret, "key", k.spec.keyLen)
	if err != nil {
		return trafficKey{}, err
	}
	iv, err := expandLabel(k.spec.hash, secret, "iv", k.spec.ivLen)
	if err != nil {
		return trafficKey{}, err
	}
	a, err := newAEAD(k.spec, key)
	if err != nil {
		return trafficKey{}, err
	}
	return trafficKey{aead: a, iv: iv}, nil
}

func seal13Nonce(iv []byte, seq uint64) []byte {
	nonce := append([]byte(nil), iv...)
	for i := 0; i < 8; i++ {
		nonce[len(nonce)-1-i] ^= byte(seq >> (8 * i))
	}
	return nonce
}

func (k *tls13Keys) try(t trafficKey, seq uint64, hdr, body []byte) ([]byte, bool) {
	out, err := t.aead.Open(nil, seal13Nonce(t.iv, seq), body, hdr)
	return out, err == nil
}

func (k *tls13Keys) open(hdr, body []byte) ([]byte, byte, error) {
	if k.aead != nil {
		if out, ok := k.try(trafficKey{k.aead, k.iv}, k.seq, hdr, body); ok {
			k.seq++
			return unwrapInner(out)
		}
	}
	for st := k.stage + 1; st < len(k.labels); st++ {
		label := k.labels[st]
		if label == "" {
			continue
		}
		var secret []byte
		if st == 0 {
			secret = k.c.t.keys.lookup(k.cr, label)
		} else {
			secret = k.c.t.keys.wait(k.cr, label, k.c.t.done)
		}
		if secret == nil {
			continue
		}
		t, err := k.derive(secret)
		if err != nil {
			continue
		}
		if out, ok := k.try(t, 0, hdr, body); ok {
			k.stage, k.secret, k.aead, k.iv, k.seq = st, secret, t.aead, t.iv, 1
			return unwrapInner(out)
		}
	}
	if k.stage == len(k.labels)-1 && k.secret != nil {
		next, err := expandLabel(k.spec.hash, k.secret, "traffic upd", k.spec.hash().Size())
		if err == nil {
			if t, err := k.derive(next); err == nil {
				if out, ok := k.try(t, 0, hdr, body); ok {
					k.secret, k.aead, k.iv, k.seq = next, t.aead, t.iv, 1
					return unwrapInner(out)
				}
			}
		}
	}
	return nil, 0, errUndecryptable
}

func unwrapInner(out []byte) ([]byte, byte, error) {
	i := len(out) - 1
	for i >= 0 && out[i] == 0 {
		i--
	}
	if i < 0 {
		return nil, 0, errUndecryptable
	}
	return out[:i], out[i], nil
}

type tls12Keys struct {
	spec  suiteSpec
	aead  cipher.AEAD
	fixed []byte
	seq   uint64
}

func newTLS12Keys(spec suiteSpec, master, cr, sr []byte, client bool) recordKeys {
	n := 2*spec.keyLen + 2*spec.ivLen
	seed := append(append([]byte(nil), sr...), cr...)
	block := prf12(spec.hash, master, "key expansion", seed, n)
	ck, sk := block[:spec.keyLen], block[spec.keyLen:2*spec.keyLen]
	civ, siv := block[2*spec.keyLen:2*spec.keyLen+spec.ivLen], block[2*spec.keyLen+spec.ivLen:]
	key, iv := sk, siv
	if client {
		key, iv = ck, civ
	}
	a, err := newAEAD(spec, key)
	if err != nil {
		return nil
	}
	return &tls12Keys{spec: spec, aead: a, fixed: iv}
}

func prf12(h func() hash.Hash, secret []byte, label string, seed []byte, n int) []byte {
	full := append([]byte(label), seed...)
	out := make([]byte, 0, n)
	a := full
	for len(out) < n {
		m := hmac.New(h, secret)
		m.Write(a)
		a = m.Sum(nil)
		m = hmac.New(h, secret)
		m.Write(a)
		m.Write(full)
		out = m.Sum(out)
	}
	return out[:n]
}

func (k *tls12Keys) open(hdr, body []byte) ([]byte, byte, error) {
	var nonce, ct []byte
	if k.spec.chacha {
		nonce, ct = seal13Nonce(k.fixed, k.seq), body
	} else {
		if len(body) < 8 {
			return nil, 0, errUndecryptable
		}
		nonce = append(append([]byte(nil), k.fixed...), body[:8]...)
		ct = body[8:]
	}
	overhead := k.aead.Overhead()
	if len(ct) < overhead {
		return nil, 0, errUndecryptable
	}
	aad := make([]byte, 13)
	binary.BigEndian.PutUint64(aad, k.seq)
	aad[8], aad[9], aad[10] = hdr[0], hdr[1], hdr[2]
	binary.BigEndian.PutUint16(aad[11:], uint16(len(ct)-overhead))
	out, err := k.aead.Open(nil, nonce, ct, aad)
	if err != nil {
		return nil, 0, errUndecryptable
	}
	k.seq++
	return out, hdr[0], nil
}
