package profile

// lan.go — the "LAN proxies" profile (issue #181).
//
// Proxies found on the local network share ONE profile. A hotspot often
// hands out a new address every session, so importing each find as its own
// profile would leave a dead one behind every time.

import (
	"context"
	"fmt"
	"os"
	"slices"

	"gopkg.in/yaml.v3"
)

// SourceLAN marks the profile that holds discovered LAN proxies.
const SourceLAN = "lan"

const (
	lanProfileName = "LAN proxies"
	maxLANNodes    = 5
)

// isStatic reports sources without anything to refresh from.
func isStatic(source string) bool { return source == "clipboard" || source == SourceLAN }

// LANProfile returns the profile that holds discovered proxies.
func (m *Manager) LANProfile() (Summary, bool) {
	for _, p := range m.List() {
		if p.Source == SourceLAN && p.Kind == KindNodes {
			return p, true
		}
	}
	return Summary{}, false
}

// UpsertLAN stores a proxy link in the LAN profile, creating the profile
// when needed. The newest entries come first; an entry with the same
// address is replaced. Returns the profile and the node name.
func (m *Manager) UpsertLAN(ctx context.Context, link string) (*Summary, string, error) {
	m.lanMu.Lock()
	defer m.lanMu.Unlock()

	n, err := parseShareLink(link)
	if err != nil {
		return nil, "", err
	}
	nodes := []Node{*n}
	p, exists := m.LANProfile()
	if exists {
		old, err := readProviderMaps(m.paths.ProviderPath(p.ID))
		if err != nil && !os.IsNotExist(err) {
			return nil, "", fmt.Errorf("read LAN profile: %w", err)
		}
		for _, raw := range old {
			// The name carries the address, so it identifies the entry.
			if name := strOf(raw["name"]); name != "" && name != n.Name && len(nodes) < maxLANNodes {
				nodes = append(nodes, Node{Name: name, Raw: raw})
			}
		}
	}
	parsed := &ParsedContent{Kind: KindNodes, Nodes: nodes}
	if !exists {
		p = m.newProfile(defaultName(m.List(), lanProfileName))
		p.Kind, p.Source = KindNodes, SourceLAN
		saved, err := m.commitNew(ctx, p, &DecodeResult{Parsed: parsed})
		return saved, n.Name, err
	}

	if err := m.materialize(p.ID, parsed); err != nil {
		return nil, "", err
	}
	m.mu.Lock()
	i := slices.IndexFunc(m.reg.Profiles, func(x Profile) bool { return x.ID == p.ID })
	if i < 0 {
		m.mu.Unlock()
		_ = os.Remove(m.paths.ProviderPath(p.ID))
		return nil, "", os.ErrNotExist // deleted meanwhile
	}
	m.reg.Profiles[i].NodeCount = len(nodes)
	m.reg.Profiles[i].UpdatedAt = m.now()
	p = m.reg.Profiles[i]
	err = m.store.Save(m.reg)
	m.mu.Unlock()
	if err != nil {
		return nil, "", err
	}
	m.emitList()
	m.progress(p.ID, PhaseDone, doneDetail(len(nodes), nil))
	return &p, n.Name, m.reapply(ctx, "lan-proxy")
}

// EndpointNode returns the name of the profile's node with this address, or
// "" when there is none.
func (m *Manager) EndpointNode(id, host string, port int) string {
	p, ok := m.Get(id)
	if !ok {
		return ""
	}
	var nodes []map[string]any
	if p.Kind == KindNodes {
		nodes, _ = readProviderMaps(m.paths.ProviderPath(id))
	} else if data, err := os.ReadFile(m.paths.ClashPath(id)); err == nil {
		if d, err := parseClashDoc(string(data)); err == nil {
			nodes = d.Proxies
		}
	}
	for _, n := range nodes {
		if strOf(n["server"]) == host && intOf(n["port"]) == port {
			return strOf(n["name"])
		}
	}
	return ""
}

func readProviderMaps(path string) ([]map[string]any, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var doc struct {
		Proxies []map[string]any `yaml:"proxies"`
	}
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	return doc.Proxies, nil
}
