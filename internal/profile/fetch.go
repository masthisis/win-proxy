package profile

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// FetchResponse carries subscription body plus panel metadata.
type FetchResponse struct {
	Body        string
	ContentType string
	SubInfo     *SubscriptionInfo
}

// DefaultUserAgent is the User-Agent sent for subscription downloads when a
// profile does not override it (issue #75). Subscription panels negotiate the
// payload per client: clash-family UAs are served a tuned Clash YAML — our
// native format, with client-fingerprint / servername / alpn pre-set — while
// unknown UAs often get a raw v2ray link list, and legacy Clash UAs a stub.
// "clash-verge" identifies as a meta-compatible client to every panel
// tested (2026-11, issue #90).
const DefaultUserAgent = "clash-verge/v2.4.4"

var userinfoRe = regexp.MustCompile(`([a-z_]+)=([0-9]+)`)

// Fetcher downloads subscription content.
//
// DESIGN: Strategy — ProxyFunc decides whether the request goes direct or
// through the running mixed port; the engine injects the proxy-aware
// implementation, keeping this package free of engine dependencies.
type Fetcher struct {
	// Client is the HTTP client used for subscription downloads.
	Client *http.Client
	// MaxBytes caps the response size (default 32 MiB).
	MaxBytes int64
	// UserAgent overrides the request User-Agent; "" selects
	// DefaultUserAgent (issue #75).
	UserAgent string
	// Headers are extra request headers applied verbatim after the
	// defaults; they win over User-Agent/Accept (custom-header half of
	// issue #75 — some panels need an Authorization/Cookie token or a
	// specific Accept).
	Headers map[string]string
}

// NewFetcher builds a fetcher; proxyURL may be "" for direct connections.
func NewFetcher(proxyURL string, timeout time.Duration) *Fetcher {
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	tr := &http.Transport{
		MaxIdleConns:        4,
		IdleConnTimeout:     30 * time.Second,
		DisableCompression:  false,
		TLSHandshakeTimeout: 10 * time.Second,
	}
	if proxyURL != "" {
		tr.Proxy = http.ProxyURL(mustParseURL(proxyURL))
	}
	return &Fetcher{
		Client:   &http.Client{Timeout: timeout, Transport: tr},
		MaxBytes: 32 << 20,
	}
}

func mustParseURL(u string) *url.URL {
	parsed, _ := url.Parse(u)
	return parsed
}

// Fetch downloads a subscription URL and parses panel metadata.
func (f *Fetcher) Fetch(ctx context.Context, url string) (*FetchResponse, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("bad url: %w", err)
	}
	// UA matters: many panels serve different formats per client (#75, #90).
	ua := strings.TrimSpace(f.UserAgent)
	if ua == "" {
		ua = DefaultUserAgent
	}
	req.Header.Set("User-Agent", ua)
	req.Header.Set("Accept", "*/*")
	for k, v := range f.Headers {
		k = strings.TrimSpace(k)
		// Skip anything Go's http client would reject (spaces/colons
		// in names) so one malformed entry cannot break the fetch.
		if k == "" || v == "" || strings.ContainsAny(k, " :\t") {
			continue
		}
		req.Header.Set(k, strings.TrimSpace(v))
	}

	client := *f.Client
	client.CheckRedirect = f.checkRedirect
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("fetch: http %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, f.MaxBytes))
	if err != nil {
		return nil, fmt.Errorf("fetch body: %w", err)
	}
	return &FetchResponse{
		Body:        string(body),
		ContentType: resp.Header.Get("Content-Type"),
		SubInfo:     parseSubscriptionUserinfo(resp.Header.Get("Subscription-Userinfo")),
	}, nil
}

// checkRedirect keeps the custom headers and the subscription address, which
// usually carries a token, from reaching another server.
func (f *Fetcher) checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return errors.New("stopped after 10 redirects")
	}
	req.Header.Del("Referer")
	from, to := via[0].URL, req.URL
	sameSite := strings.EqualFold(to.Host, from.Host) ||
		strings.HasSuffix(strings.ToLower(to.Hostname()), "."+strings.ToLower(from.Hostname()))
	if sameSite && (to.Scheme == from.Scheme || to.Scheme == "https") {
		return nil
	}
	for k := range f.Headers {
		if k = http.CanonicalHeaderKey(strings.TrimSpace(k)); k != "User-Agent" && k != "Accept" {
			req.Header.Del(k)
		}
	}
	return nil
}

// parseSubscriptionUserinfo parses "upload=123; download=456; total=789; expire=1750000000".
func parseSubscriptionUserinfo(h string) *SubscriptionInfo {
	if h == "" {
		return nil
	}
	info := &SubscriptionInfo{}
	for _, m := range userinfoRe.FindAllStringSubmatch(h, -1) {
		v, _ := strconv.ParseInt(m[2], 10, 64)
		switch m[1] {
		case "upload":
			info.Upload = v
		case "download":
			info.Download = v
		case "total":
			info.Total = v
		case "expire":
			info.ExpireAt = time.Unix(v, 0)
		}
	}
	if info.Total == 0 && info.ExpireAt.IsZero() {
		return nil
	}
	return info
}

// HostOf extracts the host portion of a URL for display.
func HostOf(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if i := strings.Index(s, "://"); i >= 0 {
		s = s[i+3:]
	}
	if i := strings.IndexAny(s, "/?#"); i >= 0 {
		s = s[:i]
	}
	if i := strings.LastIndex(s, "@"); i >= 0 { // strip userinfo
		s = s[i+1:]
	}
	if i := strings.Index(s, ":"); i >= 0 { // strip port (naive, IPv6 ok enough for display)
		if !strings.HasPrefix(s, "[") {
			s = s[:i]
		} else if j := strings.Index(s, "]"); j >= 0 {
			s = s[1:j]
		}
	}
	return s
}
