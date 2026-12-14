package forward

import "testing"

func TestParseProxyURL(t *testing.T) {
	cases := []struct {
		in   string
		want Proxy
		bad  bool
	}{
		{in: "proxy.example:8080", want: Proxy{Enabled: true, Scheme: SchemeHTTP, Host: "proxy.example", Port: 8080}},
		{in: " http://proxy.example:3128 ", want: Proxy{Enabled: true, Scheme: SchemeHTTP, Host: "proxy.example", Port: 3128}},
		{in: "https://u:p%40ss@proxy.example:443", want: Proxy{Enabled: true, Scheme: SchemeHTTPS, Host: "proxy.example", Port: 443, User: "u", Pass: "p@ss"}},
		{in: "socks5://10.0.0.1:1080", want: Proxy{Enabled: true, Scheme: SchemeSOCKS5, Host: "10.0.0.1", Port: 1080}},
		{in: "socks5h://user@[::1]:9050", want: Proxy{Enabled: true, Scheme: SchemeSOCKS5, Host: "::1", Port: 9050, User: "user"}},
		{in: "1.2.3.4:8000:login:secret", want: Proxy{Enabled: true, Scheme: SchemeHTTP, Host: "1.2.3.4", Port: 8000, User: "login", Pass: "secret"}},
		{in: "login:secret@1.2.3.4:8000", want: Proxy{Enabled: true, Scheme: SchemeHTTP, Host: "1.2.3.4", Port: 8000, User: "login", Pass: "secret"}},
		{in: "", bad: true},
		{in: "proxy.example", bad: true},
		{in: "proxy.example:0", bad: true},
		{in: "proxy.example:70000", bad: true},
		{in: "http://:8080", bad: true},
	}
	for _, c := range cases {
		got, err := ParseURL(c.in)
		if c.bad {
			if err == nil {
				t.Errorf("ParseProxyURL(%q) = %+v, want an error", c.in, got)
			}
			continue
		}
		if err != nil || got != c.want {
			t.Errorf("ParseProxyURL(%q) = %+v, %v; want %+v", c.in, got, err, c.want)
		}
	}
}

func TestProxyActiveAndString(t *testing.T) {
	p := Proxy{Enabled: true, Scheme: "SOCKS5", Host: " host ", Port: 1080, User: "u", Pass: "secret"}
	if !p.Active() {
		t.Fatal("configured proxy is not active")
	}
	if got := p.String(); got != "socks5://host:1080" {
		t.Errorf("String() = %q: it must show the route without credentials", got)
	}
	if n := p.Normalized(); n.Scheme != SchemeSOCKS5 || n.Host != "host" {
		t.Errorf("Normalized() = %+v", n)
	}
	for _, off := range []Proxy{{}, {Enabled: true, Host: "h"}, {Enabled: true, Port: 80}, {Host: "h", Port: 80}, {Enabled: true, Host: "h", Port: 70000}} {
		if off.Active() || off.String() != "direct" {
			t.Errorf("%+v should be direct", off)
		}
	}
	if (Proxy{}).Normalized() != (Proxy{Scheme: SchemeHTTP}) {
		t.Errorf("an empty proxy should normalize to plain http")
	}
}
