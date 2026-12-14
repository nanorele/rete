package forward

import (
	"errors"
	"net"
	"net/url"
	"strconv"
	"strings"
)

const (
	SchemeHTTP   = "http"
	SchemeHTTPS  = "https"
	SchemeSOCKS5 = "socks5"
)

var Schemes = []string{SchemeHTTP, SchemeHTTPS, SchemeSOCKS5}

type Proxy struct {
	Enabled bool   `json:"enabled,omitempty"`
	Scheme  string `json:"scheme,omitempty"`
	Host    string `json:"host,omitempty"`
	Port    int    `json:"port,omitempty"`
	User    string `json:"user,omitempty"`
	Pass    string `json:"pass,omitempty"`
}

func (p Proxy) Active() bool {
	return p.Enabled && strings.TrimSpace(p.Host) != "" && p.Port > 0 && p.Port < 65536
}

func (p Proxy) scheme() string {
	switch strings.ToLower(strings.TrimSpace(p.Scheme)) {
	case SchemeHTTPS:
		return SchemeHTTPS
	case SchemeSOCKS5, "socks", "socks5h":
		return SchemeSOCKS5
	}
	return SchemeHTTP
}

func (p Proxy) Normalized() Proxy {
	p.Scheme = p.scheme()
	p.Host = strings.TrimSpace(p.Host)
	return p
}

func (p Proxy) Addr() string {
	return net.JoinHostPort(strings.TrimSpace(p.Host), strconv.Itoa(p.Port))
}

func (p Proxy) String() string {
	if !p.Active() {
		return "direct"
	}
	return p.scheme() + "://" + p.Addr()
}

func ParseURL(raw string) (Proxy, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return Proxy{}, errors.New("empty proxy address")
	}
	if !strings.Contains(raw, "://") {
		if parts := strings.Split(raw, ":"); len(parts) == 4 && !strings.Contains(raw, "@") {
			raw = url.UserPassword(parts[2], parts[3]).String() + "@" + parts[0] + ":" + parts[1]
		}
		raw = SchemeHTTP + "://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return Proxy{}, err
	}
	p := Proxy{Enabled: true, Scheme: u.Scheme, Host: u.Hostname()}
	p.Scheme = p.scheme()
	if p.Host == "" {
		return Proxy{}, errors.New("proxy address has no host")
	}
	port := u.Port()
	if port == "" {
		return Proxy{}, errors.New("proxy address has no port")
	}
	n, err := strconv.Atoi(port)
	if err != nil || n <= 0 || n > 65535 {
		return Proxy{}, errors.New("proxy port is out of range")
	}
	p.Port = n
	if u.User != nil {
		p.User = u.User.Username()
		p.Pass, _ = u.User.Password()
	}
	return p, nil
}
