package profile

// transport_test.go — regression tests for the XHTTP (splithttp)
// normalization. The fixture is a user-reported subscription verbatim:
// healthy in v2rayNG (Xray-core accepts "splithttp" as the permanent alias
// of "xhttp"), dead in NeuroRift (mihomo implements the transport as
// "xhttp" only and silently falls back to raw TCP+TLS otherwise).

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/neurorift/neurorift/internal/bus"
	"github.com/neurorift/neurorift/internal/settings"
	"github.com/neurorift/neurorift/internal/yamlx"
	"gopkg.in/yaml.v3"
)

// newSilentManager builds a Manager whose logs go to io.Discard.
func newSilentManager(t *testing.T, dir, providers, clashDir string) *Manager {
	t.Helper()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	b := bus.New(log)
	set := settings.NewManager(filepath.Join(dir, "settings.json"), b, log)
	return NewManager(filepath.Join(dir, "profiles.json"), providers, clashDir, b, set, log)
}

// fixtureUserSplithttp loads the user-reported subscription verbatim.
func fixtureUserSplithttp(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "user_splithttp.yaml"))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	return string(b)
}

// TestDecodeContent_UserSplithttpFixture: the exact user-reported config
// decodes into nodes that speak mihomo's xhttp naming, with every other
// field (uuid, encryption, tls, servername, alpn...) preserved.
func TestDecodeContent_UserSplithttpFixture(t *testing.T) {
	res, err := DecodeContent(fixtureUserSplithttp(t))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if res.Parsed.Kind != KindNodes {
		t.Fatalf("kind = %v, want nodes", res.Parsed.Kind)
	}
	if len(res.Parsed.Nodes) != 2 {
		t.Fatalf("nodes = %d, want 2", len(res.Parsed.Nodes))
	}
	for _, n := range res.Parsed.Nodes {
		m, ok := n.Raw.(*yamlx.OMap)
		if !ok {
			t.Fatalf("node %q: raw is %T, want OMap", n.Name, n.Raw)
		}
		net, _ := m.Get("network")
		if net != "xhttp" {
			t.Errorf("node %q: network = %v, want xhttp", n.Name, net)
		}
		if _, has := m.Get("splithttp-opts"); has {
			t.Errorf("node %q: splithttp-opts still present", n.Name)
		}
		opts, has := m.Get("xhttp-opts")
		if !has {
			t.Fatalf("node %q: xhttp-opts missing", n.Name)
		}
		om := opts.(*yamlx.OMap)
		path, _ := om.Get("path")
		if path != "/" {
			t.Errorf("node %q: path = %v, want /", n.Name, path)
		}
		host, _ := om.Get("host")
		if host != "cdn-test.example" {
			t.Errorf("node %q: host = %v", n.Name, host)
		}
		enc, _ := m.Get("encryption")
		if !strings.HasPrefix(enc.(string), "mlkem768x25519plus") {
			t.Errorf("node %q: encryption lost: %v", n.Name, enc)
		}
	}
}

// TestRenderProviderYAML_NoSplithttpLeft: the materialized provider file
// contains no "splithttp" spelling anywhere (mihomo has none in its whole
// source tree).
func TestRenderProviderYAML_NoSplithttpLeft(t *testing.T) {
	res, err := DecodeContent(fixtureUserSplithttp(t))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	out, err := RenderProviderYAML(res.Parsed.Nodes)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	if strings.Contains(string(out), "splithttp") {
		t.Fatalf("provider still contains splithttp:\n%s", out)
	}
	for _, want := range []string{"network: xhttp", "xhttp-opts:", "mlkem768x25519plus", "cdn-test.example"} {
		if !strings.Contains(string(out), want) {
			t.Fatalf("provider missing %q:\n%s", want, out)
		}
	}
}

// TestNormalizeXHTTPOMap_HealsLegacyNode: a node stored by an older build
// (splithttp naming) is rewritten on materialization without mutating
// the stored value.
func TestNormalizeXHTTPOMap_HealsLegacyNode(t *testing.T) {
	legacy := newOMap().
		Set("name", "old").
		Set("type", "vless").
		Set("server", "s").
		Set("port", 443).
		Set("uuid", "11111111-2222-4333-8444-555555555555").
		Set("network", "splithttp").
		Set("splithttp-opts", newOMap().
			Set("path", "/x").
			Set("host", []string{"a.example", "b.example"}).
			Set("headers", newOMap().Set("Host", []string{"a.example"})))
	healed := normalizeXHTTPOMap(legacy)
	if healed == legacy {
		t.Fatal("normalization must return a fresh map for legacy nodes")
	}
	if net, _ := legacy.Get("network"); net != "splithttp" {
		t.Fatalf("stored node mutated: network = %v", net)
	}
	if net, _ := healed.Get("network"); net != "xhttp" {
		t.Fatalf("healed network = %v", net)
	}
	optsV, hasOpts := healed.Get("xhttp-opts")
	if !hasOpts {
		t.Fatal("xhttp-opts missing after heal")
	}
	opts := optsV.(*yamlx.OMap)
	if host, _ := opts.Get("host"); host != "a.example" {
		t.Fatalf("host = %v, want first list entry a.example", host)
	}
	if _, has := healed.Get("splithttp-opts"); has {
		t.Fatal("splithttp-opts still present after heal")
	}
}

// TestNormalizeXHTTPOMap_NoopForHealthyNodes: nodes without splithttp
// pass through untouched (same map reference).
func TestNormalizeXHTTPOMap_NoopForHealthyNodes(t *testing.T) {
	for _, net := range []any{"ws", "http", "grpc", "h2", "tcp", "xhttp", nil} {
		m := newOMap().Set("name", "n").Set("type", "vless").Set("server", "s").Set("port", 1)
		if net != nil {
			m.Set("network", net)
		}
		if got := normalizeXHTTPOMap(m); got != m {
			t.Errorf("network %v: normalization must be a no-op", net)
		}
	}
}

// TestNormalizeXHTTPSeq: the clash-document splice path (yaml.Node form).
func TestNormalizeXHTTPSeq(t *testing.T) {
	doc := `proxies:
  - name: a
    type: vless
    server: s
    port: 443
    uuid: 11111111-2222-4333-8444-555555555555
    network: splithttp
    splithttp-opts:
      path: /
      host:
        - cdn.example
      headers:
        Host:
          - cdn.example
  - name: b
    type: ss
    server: s2
    port: 22
    cipher: aes-128-gcm
    password: p
`
	var docNode yaml.Node
	if err := yaml.Unmarshal([]byte(doc), &docNode); err != nil {
		t.Fatal(err)
	}
	root := docNode.Content[0]
	var proxiesSeq []*yaml.Node
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value == "proxies" {
			proxiesSeq = root.Content[i+1].Content
		}
	}
	if len(proxiesSeq) != 2 {
		t.Fatalf("proxies = %d, want 2", len(proxiesSeq))
	}
	NormalizeXHTTPSeq(proxiesSeq)

	rendered, err := yaml.Marshal(root)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := yaml.Unmarshal(rendered, &out); err != nil {
		t.Fatal(err)
	}
	proxies := out["proxies"].([]any)
	a := proxies[0].(map[string]any)
	if a["network"] != "xhttp" {
		t.Fatalf("network = %v, want xhttp", a["network"])
	}
	opts := a["xhttp-opts"].(map[string]any)
	if opts["host"] != "cdn.example" {
		t.Fatalf("host = %v (%T), want scalar cdn.example", opts["host"], opts["host"])
	}
	if opts["headers"].(map[string]any)["Host"] != "cdn.example" {
		t.Fatalf("headers.Host must be flattened to a scalar")
	}
	if _, has := a["splithttp-opts"]; has {
		t.Fatal("splithttp-opts key must be renamed")
	}
	// node b untouched
	b := proxies[1].(map[string]any)
	if _, has := b["network"]; has {
		t.Fatalf("node b must stay untouched")
	}
}

// TestManagerHealsLegacyProviderFile: provider files written before the
// fix are rewritten at manager creation (startup heal sweep).
func TestManagerHealsLegacyProviderFile(t *testing.T) {
	dir := t.TempDir()
	providers := filepath.Join(dir, "providers")
	clashDir := filepath.Join(dir, "clash")
	for _, d := range []string{providers, clashDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	const id = "legacy1"
	legacyProvider := `proxies:
- name: legacy
  type: vless
  server: s
  port: 443
  uuid: 11111111-2222-4333-8444-555555555555
  network: splithttp
  splithttp-opts:
    path: /
    host: cdn.example
`
	if err := os.WriteFile(filepath.Join(providers, "sub-"+id+".yaml"), []byte(legacyProvider), 0o644); err != nil {
		t.Fatal(err)
	}
	reg := `{"profiles":[{"id":"` + id + `","name":"Legacy","kind":"nodes","source":"url"}],"activeId":"` + id + `"}`
	if err := os.WriteFile(filepath.Join(dir, "profiles.json"), []byte(reg), 0o644); err != nil {
		t.Fatal(err)
	}

	m := newSilentManager(t, dir, providers, clashDir)
	_ = m

	healed, err := os.ReadFile(filepath.Join(providers, "sub-"+id+".yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(healed), "splithttp") {
		t.Fatalf("provider file not healed:\n%s", healed)
	}
	if !strings.Contains(string(healed), "network: xhttp") {
		t.Fatalf("provider file missing xhttp:\n%s", healed)
	}
}

// TestManagerHeal_IgnoresHealthyFiles: files without the splithttp
// spelling are byte-identical after startup (no needless churn).
func TestManagerHeal_IgnoresHealthyFiles(t *testing.T) {
	dir := t.TempDir()
	providers := filepath.Join(dir, "providers")
	clashDir := filepath.Join(dir, "clash")
	for _, d := range []string{providers, clashDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	const id = "healthy1"
	body := "proxies:\n- name: h\n  type: ss\n  server: s\n  port: 1\n  cipher: aes-128-gcm\n  password: p\n"
	provPath := filepath.Join(providers, "sub-"+id+".yaml")
	if err := os.WriteFile(provPath, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	reg := `{"profiles":[{"id":"` + id + `","name":"H","kind":"nodes","source":"url"}]}`
	if err := os.WriteFile(filepath.Join(dir, "profiles.json"), []byte(reg), 0o644); err != nil {
		t.Fatal(err)
	}
	m := newSilentManager(t, dir, providers, clashDir)
	_ = m
	got, err := os.ReadFile(provPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != body {
		t.Fatalf("healthy provider rewritten:\n%s", got)
	}
}
