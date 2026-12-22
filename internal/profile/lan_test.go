package profile

import (
	"context"
	"fmt"
	"testing"
)

func TestUpsertLANKeepsOneShortProfile(t *testing.T) {
	m := newStoreForTest(t)
	ctx := context.Background()
	add := func(host string, scheme string) (string, string) {
		t.Helper()
		p, node, err := m.UpsertLAN(ctx, fmt.Sprintf("%s://%s:10808#LAN%%20%s:10808", scheme, host, host))
		if err != nil {
			t.Fatal(err)
		}
		return p.ID, node
	}

	id, node := add("192.168.43.1", "socks5")
	if node != "LAN 192.168.43.1:10808" {
		t.Fatalf("node name %q", node)
	}
	add("192.168.43.1", "http") // same endpoint, now HTTP
	if names, _ := m.NodeNames(id); len(names) != 1 {
		t.Fatalf("same endpoint stored twice: %v", names)
	}
	if raw, _ := m.NodeMapFor(node); strOf(raw["type"]) != "http" {
		t.Fatalf("entry not replaced: %v", raw)
	}

	for i := 2; i <= 6; i++ {
		if got, _ := add(fmt.Sprintf("192.168.43.%d", i), "socks5"); got != id {
			t.Fatal("a second LAN profile was created")
		}
	}
	names, _ := m.NodeNames(id)
	if len(names) != maxLANNodes || names[0] != "LAN 192.168.43.6:10808" {
		t.Fatalf("want the newest %d, newest first: %v", maxLANNodes, names)
	}
	if m.EndpointNode(id, "192.168.43.1", 10808) != "" || m.EndpointNode(id, "192.168.43.6", 10808) == "" {
		t.Fatal("EndpointNode does not match the stored nodes")
	}

	sum, err := m.UpdateAll(ctx)
	if err != nil || sum.Skipped != 1 || sum.Failed != 0 {
		t.Fatalf("UpdateAll must skip the LAN profile: %+v, %v", sum, err)
	}
}
