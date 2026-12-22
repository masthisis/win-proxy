package failover

import (
	"testing"

	"github.com/neurorift/neurorift/internal/engine"
	"github.com/neurorift/neurorift/internal/nr"
)

func TestPrimaryGroup(t *testing.T) {
	sel := engine.Proxy{Type: "Selector", All: []string{"n1"}}
	for _, tc := range []struct {
		name    string
		proxies map[string]engine.Proxy
		want    string
	}{
		{"our own selector wins", map[string]engine.Proxy{"A": sel, nr.GroupNodeSelect: sel}, nr.GroupNodeSelect},
		{"first usable selector", map[string]engine.Proxy{
			"C": sel, "B": sel, "A": {Type: "URLTest", All: []string{"n1"}}, nr.GroupSpeedTest: sel,
		}, "B"},
		{"none", map[string]engine.Proxy{nr.GroupSpeedTest: sel, "Empty": {Type: "Selector"}}, ""},
	} {
		if got := primaryGroup(tc.proxies); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}
