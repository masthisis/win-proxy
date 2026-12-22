package discovery

// probe.go — is there a usable proxy behind an address?
//
// An open port proves nothing: routers serve web pages, and with TUN on a
// connection can succeed for any port. A proxy counts only after it speaks
// SOCKS5 or HTTP CONNECT, and is "verified" only after a real request went
// through it.

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	socksReplyTimeout = 1500 * time.Millisecond
	connectTimeout    = 5 * time.Second
	verifyTimeout     = 8 * time.Second
)

// finding is what one address turned out to be.
type finding struct {
	socks, http bool
	needsAuth   bool
	verified    bool // a real request went through it
	latencyMS   int
}

func (f finding) isProxy() bool { return f.socks || f.http }

// probe identifies the proxy at addr and, when it is open, checks that it
// reaches the internet. The zero finding means "no proxy here".
func probe(ctx context.Context, dial dialFunc, addr, testURL string) finding {
	var f finding
	conn, err := dial(ctx, "tcp4", addr)
	if err != nil {
		return f
	}
	socks, socksAuth := speaksSOCKS5(ctx, conn)
	web, webAuth := speaksCONNECT(ctx, dial, addr, connectTarget(testURL))
	f.socks, f.http = socks, web
	if !f.isProxy() {
		return f
	}
	// One open protocol is enough to use the proxy without a password.
	openSOCKS, openHTTP := socks && !socksAuth, web && !webAuth
	if !openSOCKS && !openHTTP {
		f.needsAuth = true
		return f
	}
	f.socks, f.http = openSOCKS, openHTTP
	return f.verify(ctx, dial, addr, "", "", testURL)
}

// verify sends a real request through each protocol, SOCKS5 first, and
// keeps the first that works.
func (f finding) verify(ctx context.Context, dial dialFunc, addr, user, pass, testURL string) finding {
	f.verified = false
	if f.socks {
		if ms, err := fetchThrough(ctx, dial, "socks5", addr, user, pass, testURL); err == nil {
			f.verified, f.latencyMS = true, ms
			return f
		}
	}
	if f.http {
		if ms, err := fetchThrough(ctx, dial, "http", addr, user, pass, testURL); err == nil {
			// SOCKS5 answered but did not work: use HTTP only.
			f.verified, f.latencyMS, f.socks = true, ms, false
		}
	}
	return f
}

// speaksSOCKS5 offers "no auth" and "password" and reads the choice. It
// closes conn.
func speaksSOCKS5(ctx context.Context, conn net.Conn) (ok, auth bool) {
	defer conn.Close()
	defer closeOnDone(ctx, conn)()
	_ = conn.SetDeadline(time.Now().Add(socksReplyTimeout))
	if _, err := conn.Write([]byte{5, 2, 0, 2}); err != nil {
		return false, false
	}
	var reply [2]byte
	if _, err := io.ReadFull(conn, reply[:]); err != nil || reply[0] != 5 {
		return false, false
	}
	return reply[1] == 0 || reply[1] == 2, reply[1] == 2
}

// speaksCONNECT asks for a tunnel. An ordinary web server answers with an
// error; 407 without a challenge header is not a proxy either.
func speaksCONNECT(ctx context.Context, dial dialFunc, addr, target string) (ok, auth bool) {
	conn, err := dial(ctx, "tcp4", addr)
	if err != nil {
		return false, false
	}
	defer conn.Close()
	defer closeOnDone(ctx, conn)()
	_ = conn.SetDeadline(time.Now().Add(connectTimeout))
	if _, err := fmt.Fprintf(conn, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", target, target); err != nil {
		return false, false
	}
	resp, err := http.ReadResponse(
		bufio.NewReader(io.LimitReader(conn, 16<<10)), &http.Request{Method: http.MethodConnect})
	if err != nil {
		return false, false
	}
	_ = resp.Body.Close()
	if resp.StatusCode == http.StatusProxyAuthRequired {
		challenged := resp.Header.Get("Proxy-Authenticate") != ""
		return challenged, challenged
	}
	return resp.StatusCode >= 200 && resp.StatusCode < 300, false
}

// closeOnDone aborts blocked reads when ctx ends.
func closeOnDone(ctx context.Context, c net.Conn) func() {
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	return func() { stop() }
}

func connectTarget(testURL string) string {
	u, err := url.Parse(testURL)
	if err != nil || u.Hostname() == "" {
		return "www.gstatic.com:443"
	}
	port := u.Port()
	if port == "" {
		port = "443"
		if u.Scheme == "http" {
			port = "80"
		}
	}
	return net.JoinHostPort(u.Hostname(), port)
}

// fetchThrough requests testURL through the proxy and returns the time in
// ms. The transport ignores environment proxies and keeps normal TLS
// checks; the proxy resolves the hostname.
func fetchThrough(ctx context.Context, dial dialFunc, scheme, addr, user, pass, testURL string) (int, error) {
	pu := &url.URL{Scheme: scheme, Host: addr}
	if user != "" {
		pu.User = url.UserPassword(user, pass)
	}
	client := &http.Client{
		Timeout: verifyTimeout,
		Transport: &http.Transport{
			Proxy: http.ProxyURL(pu), DialContext: dial, DisableKeepAlives: true,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, testURL, nil)
	if err != nil {
		return 0, err
	}
	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		// url.Error repeats the target URL; the cause is what matters.
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return 0, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	// A sign-in page answers 200 where the 204 endpoint must answer 204.
	want204 := strings.HasSuffix(req.URL.Path, "generate_204")
	if resp.StatusCode < 200 || resp.StatusCode > 299 || (want204 && resp.StatusCode != http.StatusNoContent) {
		return 0, fmt.Errorf("unexpected answer: HTTP %d", resp.StatusCode)
	}
	return max(1, int(math.Ceil(float64(time.Since(start).Microseconds())/1000))), nil
}
