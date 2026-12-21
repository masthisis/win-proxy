package profile

// normalize_test.go covers the panel shape-trap repairs (user report
// 2026-12-21: v3.0.0 crash-loop on http-opts.headers[User-Agent] emitted
// as a plain string by real-world panels).

import (
        "strings"
        "testing"

        "github.com/neurorift/neurorift/internal/yamlx"
)

func TestNormalizeProxyMap_HTTPHeadersStringToSlice(t *testing.T) {
        // The exact production failure: string User-Agent under http-opts.
        m := map[string]any{
                "name": "p1", "type": "vmess", "server": "s", "port": 443,
                "network": "http",
                "http-opts": map[string]any{
                        "method": "GET",
                        "path":   "/hls",
                        "headers": map[string]any{
                                "User-Agent":  "Mozilla/5.0 (Windows NT 10.0; Win64; x64)",
                                "Connections": []any{"keep-alive"}, // already correct
                                "Host":        []string{"example.com"},
                        },
                },
        }
        NormalizeProxyMap(m)
        opts := m["http-opts"].(map[string]any)
        headers := opts["headers"].(map[string]any)
        if ua, ok := headers["User-Agent"].([]any); !ok || len(ua) != 1 || ua[0] != "Mozilla/5.0 (Windows NT 10.0; Win64; x64)" {
                t.Errorf("User-Agent not coerced to a one-element slice: %#v", headers["User-Agent"])
        }
        if _, ok := headers["Connections"].([]any); !ok {
                t.Errorf("already-correct slice was rewritten: %#v", headers["Connections"])
        }
        if _, ok := headers["Host"].([]string); !ok {
                t.Errorf("[]string value must pass through untouched: %#v", headers["Host"])
        }
        if p, ok := opts["path"].([]any); !ok || len(p) != 1 || p[0] != "/hls" {
                t.Errorf("path not coerced to slice: %#v", opts["path"])
        }
        if opts["method"] != "GET" {
                t.Errorf("method must stay a string: %#v", opts["method"])
        }
}

func TestNormalizeProxyMap_WsHeadersListToString(t *testing.T) {
        m := map[string]any{
                "name": "w1", "type": "vmess", "server": "s", "port": 443,
                "network": "ws",
                "ws-opts": map[string]any{
                        "path": "/ws",
                        "headers": map[string]any{
                                "Host":       []any{"a.example.com", "b.example.com"},
                                "User-Agent": "v2rayNG",
                        },
                },
        }
        NormalizeProxyMap(m)
        ws := m["ws-opts"].(map[string]any)
        headers := ws["headers"].(map[string]any)
        if headers["Host"] != "a.example.com, b.example.com" {
                t.Errorf("ws Host list not joined: %#v", headers["Host"])
        }
        if headers["User-Agent"] != "v2rayNG" {
                t.Errorf("ws header string must stay a string: %#v", headers["User-Agent"])
        }
}

func TestNormalizeProxyMap_ALPNStringToSlice(t *testing.T) {
        m := map[string]any{
                "name": "v1", "type": "vless", "server": "s", "port": 443,
                "alpn": "h2,http/1.1, ,bad,",
        }
        NormalizeProxyMap(m)
        alpn, ok := m["alpn"].([]any)
        if !ok || len(alpn) != 3 {
                t.Fatalf("alpn not split into 3 entries: %#v", m["alpn"])
        }
        for i, want := range []string{"h2", "http/1.1", "bad"} {
                if alpn[i] != want {
                        t.Errorf("alpn[%d]=%v, want %v", i, alpn[i], want)
                }
        }
}

func TestNormalizeProxyMap_H2AndUpgradeHosts(t *testing.T) {
        h2 := map[string]any{"name": "h", "type": "vmess", "server": "s", "port": 443,
                "network": "h2", "h2-opts": map[string]any{"host": "cdn.example.com", "path": "/p"}}
        NormalizeProxyMap(h2)
        if host, ok := h2["h2-opts"].(map[string]any)["host"].([]any); !ok || host[0] != "cdn.example.com" {
                t.Errorf("h2 host not coerced: %#v", h2["h2-opts"])
        }
        up := map[string]any{"name": "u", "type": "vmess", "server": "s", "port": 443,
                "network": "httpupgrade", "httpupgrade-opts": map[string]any{"host": []any{"u.example.com"}}}
        NormalizeProxyMap(up)
        if got := up["httpupgrade-opts"].(map[string]any)["host"]; got != "u.example.com" {
                t.Errorf("httpupgrade host not collapsed: %#v", got)
        }
}

func TestNormalizeProxyMap_NonTransportUntouched(t *testing.T) {
        m := map[string]any{"name": "s1", "type": "ss", "server": "s", "port": 8388, "cipher": "aes-128-gcm", "password": "p"}
        before := "aes-128-gcm"
        NormalizeProxyMap(m)
        if m["cipher"] != before {
                t.Errorf("plain node mutated")
        }
        // Unknown network values pass through untouched.
        m2 := map[string]any{"name": "q", "type": "vmess", "server": "s", "port": 1, "network": "mkcp", "network-setting": map[string]any{"path": "x"}}
        NormalizeProxyMap(m2)
        if _, changed := m2["network-setting"].(map[string]any)["path"].([]any); changed {
                t.Errorf("unsupported network must not be reshaped")
        }
}

func TestNormalizeProxyOMap_FixesAndPreservesOrder(t *testing.T) {
        o := yamlx.NewOMap().
                Set("name", "p1").
                Set("type", "vmess").
                Set("server", "s").
                Set("port", 443).
                Set("network", "http").
                Set("http-opts", yamlx.NewOMap().
                        Set("path", "/hls").
                        Set("headers", yamlx.NewOMap().Set("User-Agent", "Mozilla/5.0")))
        NormalizeProxyOMap(o)
        opts, _ := o.Get("http-opts")
        hdr, _ := opts.(*yamlx.OMap).Get("headers")
        ua, _ := hdr.(*yamlx.OMap).Get("User-Agent")
        if uaList, ok := ua.([]string); !ok || len(uaList) != 1 || uaList[0] != "Mozilla/5.0" {
                t.Errorf("OMap User-Agent not coerced: %#v", ua)
        }
        keys := o.Keys()
        if keys[0] != "name" || keys[1] != "type" {
                t.Errorf("key order lost: %v", keys)
        }
}

// End-to-end: RenderProviderYAML must emit the schema-correct list shape.
func TestRenderProviderYAML_NormalizesHeaderShapes(t *testing.T) {
        o := yamlx.NewOMap().
                Set("name", "p1").
                Set("type", "vmess").
                Set("server", "s").
                Set("port", 443).
                Set("network", "http").
                Set("http-opts", yamlx.NewOMap().
                        Set("headers", yamlx.NewOMap().Set("User-Agent", "Mozilla/5.0")))
        out, err := RenderProviderYAML([]Node{{Name: "p1", Raw: o}})
        if err != nil {
                t.Fatal(err)
        }
        y := string(out)
        if strings.Contains(y, "User-Agent: Mozilla") {
                t.Errorf("provider YAML still emits a scalar User-Agent:\n%s", y)
        }
        if !strings.Contains(y, "- Mozilla/5.0") && !strings.Contains(y, "[Mozilla/5.0]") {
                t.Errorf("provider YAML does not emit User-Agent as a list:\n%s", y)
        }
}
