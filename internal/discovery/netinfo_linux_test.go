//go:build linux

package discovery

import (
	"strings"
	"testing"
)

func TestParseDefaultRoutes(t *testing.T) {
	t.Parallel()
	const table = `Iface	Destination	Gateway 	Flags	RefCnt	Use	Metric	Mask		MTU	Window	IRTT
wlan0	00000000	012BA8C0	0003	0	0	600	00000000	0	0	0
wlan0	002BA8C0	00000000	0001	0	0	600	00FFFFFF	0	0	0
tun0	00000000	00000000	0001	0	0	0	00000080	0	0	0
`
	got := parseDefaultRoutes(strings.NewReader(table))
	if len(got) != 1 || got[0].dev != "wlan0" || got[0].gateway.String() != "192.168.43.1" {
		t.Fatalf("got %+v", got)
	}
}
