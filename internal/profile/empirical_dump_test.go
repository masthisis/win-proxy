package profile

// empirical_dump_test.go — verification harness, skipped unless
// NR_DUMP_DIR is set (used to prove the XHTTP normalization end-to-end:
// the produced provider files are fed to a real mihomo binary).
//
// The fixtures reproduce user-reported subscriptions verbatim: Xray-style
// `network: splithttp` nodes that work in v2rayNG and were dead here.

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDumpNormalizedProviders(t *testing.T) {
	dir := os.Getenv("NR_DUMP_DIR")
	if dir == "" {
		t.Skip("NR_DUMP_DIR not set")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	fixtures := map[string]string{
		"user-splithttp": filepath.Join("testdata", "user_splithttp.yaml"),
		"user-big":       filepath.Join("testdata", "user_big.yaml"),
	}
	for name, path := range fixtures {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Logf("%s: no fixture (%v), skipping", name, err)
			continue
		}
		res, err := DecodeContent(string(data))
		if err != nil {
			t.Fatalf("%s: decode: %v", name, err)
		}
		if res.Parsed.Kind != KindNodes {
			t.Fatalf("%s: kind %v", name, res.Parsed.Kind)
		}
		out, err := RenderProviderYAML(res.Parsed.Nodes)
		if err != nil {
			t.Fatalf("%s: render: %v", name, err)
		}
		if err := os.WriteFile(filepath.Join(dir, name+".yaml"), out, 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("%s: %d nodes dumped", name, len(res.Parsed.Nodes))
	}
}
