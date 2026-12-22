package discovery

import (
	"bufio"
	"context"
	"encoding/binary"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"
)

// fakeProxy serves SOCKS5 and/or HTTP CONNECT on one loopback port, like
// the mixed inbound of v2rayNG.
type fakeProxy struct {
	socks, http bool
	user, pass  string
	offline     bool // accepts, but cannot reach anything
}

func (p fakeProxy) listen(t *testing.T, addr string) net.Listener {
	t.Helper()
	ln, err := net.Listen("tcp4", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go p.serve(c)
		}
	}()
	return ln
}

func (p fakeProxy) serve(c net.Conn) {
	defer c.Close()
	r := bufio.NewReader(c)
	first, err := r.Peek(1)
	if err != nil {
		return
	}
	if first[0] == 5 {
		if p.socks {
			p.serveSOCKS(c, r)
		}
		return
	}
	if p.http {
		p.serveHTTP(c, r)
	}
}

func (p fakeProxy) serveSOCKS(c net.Conn, r *bufio.Reader) {
	head := make([]byte, 2)
	_, _ = io.ReadFull(r, head)
	_, _ = io.ReadFull(r, make([]byte, head[1]))
	if p.user == "" {
		_, _ = c.Write([]byte{5, 0})
	} else {
		_, _ = c.Write([]byte{5, 2})
		field := func() string {
			n, err := r.ReadByte()
			if err != nil {
				return ""
			}
			b := make([]byte, n)
			_, _ = io.ReadFull(r, b)
			return string(b)
		}
		if _, err := r.ReadByte(); err != nil {
			return
		}
		if u, pw := field(), field(); u != p.user || pw != p.pass {
			_, _ = c.Write([]byte{1, 1})
			return
		}
		_, _ = c.Write([]byte{1, 0})
	}
	req := make([]byte, 4)
	if _, err := io.ReadFull(r, req); err != nil {
		return
	}
	var host string
	switch req[3] {
	case 1:
		b := make([]byte, 4)
		_, _ = io.ReadFull(r, b)
		host = net.IP(b).String()
	case 3:
		n, _ := r.ReadByte()
		b := make([]byte, n)
		_, _ = io.ReadFull(r, b)
		host = string(b)
	}
	port := make([]byte, 2)
	_, _ = io.ReadFull(r, port)
	if p.offline {
		_, _ = c.Write([]byte{5, 1, 0, 1, 0, 0, 0, 0, 0, 0})
		return
	}
	_, _ = c.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
	p.pipe(c, r, netip.AddrPortFrom(netip.MustParseAddr(host), binary.BigEndian.Uint16(port)).String())
}

func (p fakeProxy) serveHTTP(c net.Conn, r *bufio.Reader) {
	req, err := http.ReadRequest(r)
	if err != nil {
		return
	}
	if p.user != "" {
		hdr := http.Header{"Authorization": req.Header["Proxy-Authorization"]}
		if u, pw, ok := (&http.Request{Header: hdr}).BasicAuth(); !ok || u != p.user || pw != p.pass {
			_, _ = io.WriteString(c, "HTTP/1.1 407 Proxy Authentication Required\r\nProxy-Authenticate: Basic\r\nContent-Length: 0\r\n\r\n")
			return
		}
	}
	if req.Method == http.MethodConnect {
		_, _ = io.WriteString(c, "HTTP/1.1 200 OK\r\n\r\n")
		if !p.offline {
			p.pipe(c, r, req.Host)
		}
		return
	}
	if p.offline {
		_, _ = io.WriteString(c, "HTTP/1.1 502 Bad Gateway\r\nContent-Length: 0\r\n\r\n")
		return
	}
	req.RequestURI = ""
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	_ = resp.Write(c)
}

func (p fakeProxy) pipe(c net.Conn, r io.Reader, addr string) {
	dst, err := net.Dial("tcp", addr)
	if err != nil {
		return
	}
	defer dst.Close()
	go func() { _, _ = io.Copy(dst, r); dst.Close() }()
	_, _ = io.Copy(c, dst)
}

// internet is the stand-in for the latency-test URL.
func internet(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/generate_204"
}

var plainDial dialFunc = (&net.Dialer{Timeout: time.Second}).DialContext

func TestProbeRecognisesProxies(t *testing.T) {
	t.Parallel()
	testURL := internet(t)
	cases := []struct {
		name  string
		proxy fakeProxy
		want  finding
	}{
		{"socks only", fakeProxy{socks: true}, finding{socks: true, verified: true}},
		{"http only", fakeProxy{http: true}, finding{http: true, verified: true}},
		{"mixed", fakeProxy{socks: true, http: true}, finding{socks: true, http: true, verified: true}},
		{"password", fakeProxy{socks: true, http: true, user: "u", pass: "p"}, finding{socks: true, http: true, needsAuth: true}},
		{"no internet", fakeProxy{socks: true, http: true, offline: true}, finding{socks: true, http: true}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ln := tc.proxy.listen(t, "127.0.0.1:0")
			got := probe(context.Background(), plainDial, ln.Addr().String(), testURL)
			if got.verified && got.latencyMS < 1 {
				t.Errorf("verified without a latency: %+v", got)
			}
			got.latencyMS = 0
			if got != tc.want {
				t.Errorf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

// Things that are not proxies but have an open port must never be reported.
func TestProbeIgnoresOtherServices(t *testing.T) {
	t.Parallel()
	testURL := internet(t)
	web := httptest.NewServer(http.NotFoundHandler())
	defer web.Close()
	// Answers 200 to anything, CONNECT included, like some router pages.
	router := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "<html>login</html>")
	}))
	defer router.Close()
	silent := fakeProxy{}.listen(t, "127.0.0.1:0")

	at := func(s *httptest.Server) string { return strings.TrimPrefix(s.URL, "http://") }
	for name, addr := range map[string]string{"web server": at(web), "silent port": silent.Addr().String()} {
		if f := probe(context.Background(), plainDial, addr, testURL); f.isProxy() {
			t.Errorf("%s reported as proxy: %+v", name, f)
		}
	}
	if f := probe(context.Background(), plainDial, at(router), testURL); f.verified || f.needsAuth {
		t.Errorf("router page would be suggested: %+v", f)
	}
}
