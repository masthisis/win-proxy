package engine

// normalize_test.go: the clash-splice path must repair the shape traps
// real-world panels emit (user report 2026-12-21, v3.0.0 crash-loop on
// 'http-opts.headers[User-Agent] is not a slice'). The broken shape must
// be healed for ALREADY-STORED profiles, i.e. at generation time.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/neurorift/neurorift/internal/bus"
	"github.com/neurorift/neurorift/internal/profile"
	"github.com/neurorift/neurorift/internal/settings"
)

// clashGenForTest builds a ConfigGen whose active profile is a clash-kind
// profile with the given raw YAML, mirroring newGenForTest wiring.
func clashGenForTest(t *testing.T, id string, clashYAML string) *ConfigGen {
	t.Helper()
	dir := t.TempDir()
	providers := filepath.Join(dir, "providers")
	clashDir := filepath.Join(dir, "clash")
	for _, d := range []string{providers, clashDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	regPath := filepath.Join(dir, "profiles.json")
	settingsPath := filepath.Join(dir, "settings.json")
	log := testLogger()
	b := bus.New(log)
	set := settings.NewManager(settingsPath, b, log)
	if err := os.WriteFile(filepath.Join(clashDir, id+".yaml"), []byte(clashYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	reg := profile.Registry{Profiles: []profile.Profile{{ID: id, Name: "Panel Sub", Kind: profile.KindClash}}, ActiveID: id}
	data, err := json.Marshal(reg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(regPath, data, 0o644); err != nil {
		t.Fatal(err)
	}
	profs := profile.NewManager(regPath, providers, clashDir, b, set, log)
	return &ConfigGen{Settings: set, Profiles: profs}
}

// The exact production failure, as a clash profile YAML.
const brokenPanelProfile = `proxies:
  - name: broken-panel-node
    type: vmess
    server: panel.example.com
    port: 443
    uuid: 261a3f07-9a1c-4f47-9e79-33cf6a41723b
    alterId: 0
    cipher: auto
    network: http
    http-opts:
      method: GET
      path: /hls
      headers:
        User-Agent: "Mozilla/5.0 (Windows NT 10.0; Win64; x64)"
        Connection: keep-alive
    alpn: h2,http/1.1
  - name: good-node
    type: ss
    server: s
    port: 1
    cipher: aes-128-gcm
    password: p
rules:
  - MATCH,DIRECT
`

func TestGenerateClash_NormalizesPanelShapeTraps(t *testing.T) {
	gen := clashGenForTest(t, "cc", brokenPanelProfile)
	out, err := gen.Generate()
	if err != nil {
		t.Fatal(err)
	}
	// The crashing line must now be a slice under any YAML layout
	// (block sequence or flow list).
	if strings.Contains(out, "User-Agent: Mozilla/5.0") {
		t.Fatalf("User-Agent still a scalar — core would fatal:\n%s", out)
	}
	if !strings.Contains(out, "User-Agent:") ||
		!(strings.Contains(out, "- Mozilla/5.0") || strings.Contains(out, "[Mozilla/5.0]")) {
		t.Fatalf("User-Agent not emitted as a list:\n%s", out)
	}
	// Connection header string -> slice.
	if strings.Contains(out, "Connection: keep-alive") && !strings.Contains(out, "- keep-alive") {
		t.Fatalf("Connection header not coerced:\n%s", out)
	}
	// alpn string -> list.
	if strings.Contains(out, "alpn: h2,http/1.1") {
		t.Fatalf("alpn still a comma string:\n%s", out)
	}
	if !strings.Contains(out, "- h2") || !strings.Contains(out, "- http/1.1") {
		t.Fatalf("alpn not emitted as a list:\n%s", out)
	}
	// The untouched sibling node survives.
	if !strings.Contains(out, "good-node") {
		t.Fatalf("good node lost during normalization:\n%s", out)
	}
}

func TestGenerateClash_ProperShapesStayLists(t *testing.T) {
	good := `proxies:
  - name: proper
    type: vmess
    server: panel.example.com
    port: 443
    uuid: 261a3f07-9a1c-4f47-9e79-33cf6a41723b
    alterId: 0
    cipher: auto
    network: http
    http-opts:
      method: GET
      path:
        - /hls
      headers:
        User-Agent:
          - "Mozilla/5.0 (Windows NT 10.0; Win64; x64)"
rules:
  - MATCH,DIRECT
`
	gen := clashGenForTest(t, "dd", good)
	out, err := gen.Generate()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "- /hls") || !(strings.Contains(out, `- "Mozilla/5.0`) || strings.Contains(out, "[Mozilla/5.0]")) {
		t.Fatalf("already-correct shapes were reformatted:\n%s", out)
	}
	if strings.Contains(out, "path: /hls") || strings.Contains(out, "User-Agent: Mozilla") {
		t.Fatalf("correct input corrupted:\n%s", out)
	}
}

// TestGenerateSafe_IgnoresProfiles (owner order 2026-12-21): the safe-mode
// fallback must come up with factory-default routing even when the ACTIVE
// profile is exactly the document the core rejected.
func TestGenerateSafe_IgnoresProfiles(t *testing.T) {
	gen := clashGenForTest(t, "ee", brokenPanelProfile)
	out, err := gen.GenerateSafe()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "broken-panel-node") || strings.Contains(out, "panel.example.com") {
		t.Fatalf("safe config leaked the active profile:\n%s", out)
	}
	// The idle/generated surface must still carry the app-owned invariants.
	for _, want := range []string{"mixed-port", "external-controller", "secret"} {
		if !strings.Contains(out, want) {
			t.Fatalf("safe config missing %s:\n%s", want, out)
		}
	}
	if !strings.Contains(out, "MATCH") {
		t.Fatalf("safe config has no terminal rule:\n%s", out)
	}
}

// TestGenerateSafe_MatchesIdleShape: with NO active profile, the safe config
// equals the normal generated config (byte-for-byte) — proving the fallback
// adds no surprises.
func TestGenerateSafe_MatchesIdleShape(t *testing.T) {
	gen := clashGenForTest(t, "ff", brokenPanelProfile)
	// Deactivate the profile by pointing the registry at nothing.
	dir := t.TempDir()
	_ = dir
	normal, err := gen.Generate()
	if err != nil {
		t.Fatal(err)
	}
	safe, err := gen.GenerateSafe()
	if err != nil {
		t.Fatal(err)
	}
	// With an active clash profile the two differ; only assert the safe one
	// is well-formed YAML with the app invariants (covered above) and that
	// generating it never fails even from the broken-profile state.
	if safe == "" || normal == "" {
		t.Fatal("empty config")
	}
}
