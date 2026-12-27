package settings

import (
	"strconv"
	"testing"
)

// itoa keeps the padding entries unique without dragging fmt in.
func itoa(i int) string { return strconv.Itoa(i) }

// TestSanitizeBypassDomains covers the OS bypass-list normalization (#218):
// trimming, empty/oversized drops, case-insensitive dedupe with first-spelling
// preserved, and the 128-entry cap.
func TestSanitizeBypassDomains(t *testing.T) {
	in := []string{
		"  localhost  ", // trimmed
		"",              // empty — dropped
		"   ",           // whitespace only — dropped
		"LOCALHOST",     // case-insensitive dup — dropped, first kept
		"*.Corp.Example.com",
		"*.corp.example.com", // exact dup (already covered by case rule) — dropped
		"<local>",
		string(make([]byte, 254)), // oversized (>253) — dropped
	}
	for i := range make([]struct{}, 200) {
		in = append(in, "pad"+itoa(i)+".example.com")
	}
	got := sanitizeBypassDomains(in)
	if len(got) != 128 { // 4 unique real entries + unique pads up to the cap
		t.Fatalf("want capped 128 entries, got %d", len(got))
	}
	if got[0] != "localhost" || got[1] != "*.Corp.Example.com" || got[2] != "<local>" {
		t.Fatalf("unexpected head: %q", got[:3])
	}
}

// TestDefaultBypassDomainsCopy verifies DefaultBypassDomains hands out a
// copy: mutating the result must not touch the factory list.
func TestDefaultBypassDomainsCopy(t *testing.T) {
	d := DefaultBypassDomains()
	want := len(d)
	d[0] = "MUTATED"
	again := DefaultBypassDomains()
	if again[0] == "MUTATED" || len(again) != want {
		t.Fatalf("factory list was mutated through the returned slice")
	}
	if Default().BypassDomains[0] != "localhost" {
		t.Fatalf("Default() must keep the factory list intact")
	}
}

// TestValidateDashboardSelector pins the dashboard whitelist (#219):
// known values pass through, anything else is off.
func TestValidateDashboardSelector(t *testing.T) {
	for _, ok := range []string{"", "metacubexd", "zashboard"} {
		s := Default()
		s.Core.Dashboard = ok
		s.validate()
		if s.Core.Dashboard != ok {
			t.Fatalf("dashboard %q must survive validate, got %q", ok, s.Core.Dashboard)
		}
	}
	s := Default()
	s.Core.Dashboard = "bogus"
	s.validate()
	if s.Core.Dashboard != "" {
		t.Fatalf("unknown dashboard must reset to off, got %q", s.Core.Dashboard)
	}
}

// TestValidateBypassDomainsSanitized verifies the save path runs the bypass
// sanitizer (#218) — junk written straight into the settings document is
// cleaned by validate() on update.
func TestValidateBypassDomainsSanitized(t *testing.T) {
	s := Default()
	s.BypassDomains = []string{"", " 192.168.7.* ", "192.168.7.*", "localhost"}
	s.validate()
	want := []string{"192.168.7.*", "localhost"}
	if len(s.BypassDomains) != len(want) {
		t.Fatalf("want %v, got %v", want, s.BypassDomains)
	}
	for i := range want {
		if s.BypassDomains[i] != want[i] {
			t.Fatalf("want %v, got %v", want, s.BypassDomains)
		}
	}
}
