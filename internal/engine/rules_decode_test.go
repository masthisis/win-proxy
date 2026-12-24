package engine

import (
	"encoding/json"
	"testing"
	"time"
)

// TestRules_DecodeMihomoSchema pins the GET /rules response shape against the
// bundled core's hub/route/rules.go at v1.19.35 (issue #204). Hit counters
// arrive via the optional `extra` object — absent for unwrapped rules — and
// the decoder must keep both worlds distinguishable: a missing extra means
// "the core does not track hits for this rule", not "zero hits".
func TestRules_DecodeMihomoSchema(t *testing.T) {
	payload := `{"rules":[
		{"index":0,"type":"DomainSuffix","payload":"example.com","proxy":"DIRECT","size":-1,
		 "extra":{"disabled":false,"hitCount":42,"hitAt":"2026-12-24T05:00:00Z","missCount":7,"missAt":"2026-12-24T04:00:00Z"}},
		{"index":1,"type":"MATCH","payload":"","proxy":"Proxy","size":-1},
		{"index":2,"type":"GEOIP","payload":"CN","proxy":"DIRECT","size":123456}
	]}`

	var out struct {
		Rules []Rule `json:"rules"`
	}
	if err := json.Unmarshal([]byte(payload), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(out.Rules) != 3 {
		t.Fatalf("rules = %d, want 3", len(out.Rules))
	}

	// Rule 0 — wrapped: counters and flags round-trip.
	wrapped := out.Rules[0]
	if wrapped.Index != 0 || wrapped.Type != "DomainSuffix" || wrapped.Payload != "example.com" || wrapped.Proxy != "DIRECT" || wrapped.Size != -1 {
		t.Fatalf("rule 0 base fields wrong: %+v", wrapped)
	}
	if wrapped.Extra == nil {
		t.Fatalf("rule 0 extra missing")
	}
	if wrapped.Extra.Disabled || wrapped.Extra.HitCount != 42 || wrapped.Extra.MissCount != 7 {
		t.Fatalf("rule 0 counters wrong: %+v", wrapped.Extra)
	}
	hitAt, err := time.Parse(time.RFC3339, "2026-12-24T05:00:00Z")
	if err != nil || !wrapped.Extra.HitAt.Equal(hitAt) {
		t.Fatalf("rule 0 hitAt wrong: %v (err %v)", wrapped.Extra.HitAt, err)
	}

	// Rule 1 — unwrapped MATCH: Extra must stay nil, never a zero struct.
	if out.Rules[1].Extra != nil {
		t.Fatalf("rule 1 extra should be nil, got %+v", out.Rules[1].Extra)
	}

	// Rule 2 — GEOIP: Size carries the record size.
	if out.Rules[2].Size != 123456 {
		t.Fatalf("rule 2 size = %d, want 123456", out.Rules[2].Size)
	}
}

// TestRules_DecodeLegacyShape guards the pre-#204 payload (no index/size/
// extra at all): older cores and cached responses must still decode without
// errors, with zero values left in place.
func TestRules_DecodeLegacyShape(t *testing.T) {
	var out struct {
		Rules []Rule `json:"rules"`
	}
	if err := json.Unmarshal([]byte(`{"rules":[{"type":"Domain","payload":"a.b","proxy":"DIRECT"}]}`), &out); err != nil {
		t.Fatalf("decode legacy: %v", err)
	}
	if len(out.Rules) != 1 || out.Rules[0].Type != "Domain" || out.Rules[0].Extra != nil {
		t.Fatalf("legacy decode wrong: %+v", out.Rules)
	}
}
