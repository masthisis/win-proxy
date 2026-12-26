package settings

import (
	"testing"
)

// TestSanitizeListeners covers the custom-listener normalization (#212):
// kind whitelist, port range, app-port collisions, disabled-row semantics,
// listen-address validation + defaulting, user trimming/dedupe/caps, and
// the 16-row ceiling.
func TestSanitizeListeners(t *testing.T) {
	ports := Ports{Mixed: 7897, Controller: 9097, SpeedTest: 19097}
	got := sanitizeListeners([]ListenerSetting{
		{Kind: "mixed", Port: 20001, Listen: "", UDP: true, Enabled: true,
			Users: []ListenerUser{{Username: " lan ", Password: " pw "}}},
		{Kind: "http", Port: 20002, Listen: "0.0.0.0", UDP: true, Enabled: true}, // http never carries udp
		{Kind: "wg", Port: 20003, Enabled: true},                                 // unknown kind — dropped
		{Kind: "socks", Port: 7897, Enabled: true},                               // mixed port — dropped
		{Kind: "socks", Port: 9097, Enabled: true},                               // controller port — dropped
		{Kind: "socks", Port: 19097, Enabled: true},                              // speed-test port — dropped
		{Kind: "socks", Port: 7899, Enabled: true},                               // PAC port — dropped
		{Kind: "socks", Port: 80, Enabled: true},                                 // below range — dropped
		{Kind: "socks", Port: 70000, Enabled: true},                              // above range — dropped
		{Kind: "socks", Port: 20004, Listen: "localhost", Enabled: true},         // not an IP — dropped
		{Kind: "socks", Port: 20004, Listen: " ::1 ", Enabled: true},             // valid IP, trimmed
		{Kind: "mixed", Port: 20005, Enabled: false},                             // disabled row survives
		{Kind: "socks", Port: 20005, Enabled: true},                              // same port, enabled — allowed
		{Kind: "socks", Port: 20005, Enabled: true},                              // enabled duplicate — dropped
		{Kind: "socks", Port: 20006, Enabled: true,
			Users: []ListenerUser{
				{Username: "a", Password: "p1"},
				{Username: " a ", Password: "p1"}, // same username after trim — deduped
				{Username: "", Password: "p"},     // empty username — dropped
				{Username: "b", Password: ""},     // empty password — dropped
				{Username: "c", Password: "p2"},
			}},
	}, ports, 7899)

	if len(got) != 6 {
		t.Fatalf("want 6 surviving rows, got %d: %+v", len(got), got)
	}
	if got[0].Listen != "127.0.0.1" {
		t.Errorf("empty listen must default to 127.0.0.1, got %q", got[0].Listen)
	}
	if u := got[0].Users; len(u) != 1 || u[0].Username != "lan" || u[0].Password != "pw" {
		t.Errorf("users must be trimmed: %+v", got[0].Users)
	}
	if got[1].UDP {
		t.Errorf("http listener must never keep udp: %+v", got[1])
	}
	if got[2].Listen != "::1" {
		t.Errorf("IPv6 listen must be trimmed, got %q", got[2].Listen)
	}
	if !got[4].Enabled || got[4].Port != 20005 {
		t.Errorf("disabled row must survive and not block the enabled one: %+v", got[4])
	}
	if u := got[5].Users; len(u) != 2 || u[0].Username != "a" || u[1].Username != "c" {
		t.Errorf("user dedupe/cleanup wrong: %+v", got[5].Users)
	}

	if out := sanitizeListeners(nil, ports, 0); len(out) != 0 {
		t.Errorf("nil must sanitize to an empty list, got %+v", out)
	}
}

// TestSanitizeListeners_Cap16 proves the list never grows without bound.
func TestSanitizeListeners_Cap16(t *testing.T) {
	ports := Ports{Mixed: 7897, Controller: 9097, SpeedTest: 19097}
	in := make([]ListenerSetting, 0, 30)
	for i := 0; i < 30; i++ {
		in = append(in, ListenerSetting{Kind: "mixed", Port: 21000 + i, Enabled: true})
	}
	if got := sanitizeListeners(in, ports, 0); len(got) != 16 {
		t.Errorf("cap 16 exceeded: %d", len(got))
	}
}

// TestListeners_NeedsConfigReload proves a listener edit triggers the
// engine reapply path (config regeneration), like every other generation
// input.
func TestListeners_NeedsConfigReload(t *testing.T) {
	base := Default()
	with := base
	with.Listeners = []ListenerSetting{{Kind: "mixed", Port: 22001, Enabled: true}}
	if !NeedsConfigReload(base, with) {
		t.Fatal("adding a listener must trigger a config reload")
	}
	if NeedsConfigReload(with, with) {
		t.Fatal("identical listeners must not trigger a reload")
	}
	changed := with
	changed.Listeners = []ListenerSetting{{Kind: "mixed", Port: 22001, Enabled: true,
		Users: []ListenerUser{{Username: "u", Password: "p"}}}}
	if !NeedsConfigReload(with, changed) {
		t.Fatal("a user change must trigger a reload")
	}
}
