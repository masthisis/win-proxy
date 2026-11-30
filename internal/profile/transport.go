package profile

// transport.go — XHTTP transport normalization (user-reported: "configs
// that work in v2rayNG fail in NeuroRift").
//
// Xray-family clients (v2rayNG, v2rayN, Xray itself) write the XHTTP
// transport as `network: splithttp` + `splithttp-opts:` — splithttp is the
// original Xray name and Xray keeps it as a permanent alias. mihomo
// implements the SAME transport as `network: xhttp` + `xhttp-opts:` and
// contains no "splithttp" spelling anywhere (verified across the complete
// v1.19.34 source tree; adapter/outbound/vless.go dispatches only
// ws/http/h2/grpc/xhttp). Because mihomo's network switch silently falls
// through to "default: raw TCP+TLS" for unknown names, a splithttp node
// loads WITHOUT any error and then cannot talk to its server — the exact
// "healthy on my phone, dead on the desktop, same network" failure class.
//
// Normalization rewrites the naming at every entry point:
//   - share-link imports (applyNetwork emits xhttp directly),
//   - Clash YAML imports (decodeClash),
//   - provider materialization (RenderProviderYAML — heals profiles
//     imported before this fix, on every subscription update),
//   - the clash-document splice in the engine (NormalizeXHTTPSeq),
//   - a startup heal sweep over existing provider files
//     (healLegacyProviders).
//
// Value forms are normalized too: Xray panels sometimes emit host/headers
// as lists, mihomo's XHTTPOptions wants Host as a plain string and
// Headers as map[string]string.

import (
	"strings"

	"github.com/neurorift/neurorift/internal/yamlx"
	"gopkg.in/yaml.v3"
)

const (
	xhttpNetwork     = "xhttp"
	xhttpOptsKey     = "xhttp-opts"
	splithttpNetwork = "splithttp"
	splithttpOptsKey = "splithttp-opts"
)

// normalizeXHTTPOMap rewrites Xray's splithttp naming to mihomo's xhttp
// on an ordered node map. Returns the input unchanged when no rewrite is
// needed; returns a fresh map otherwise (stored nodes are never mutated —
// normalization is a pure output transformation).
func normalizeXHTTPOMap(m *yamlx.OMap) *yamlx.OMap {
	if m == nil {
		return m
	}
	netVal, ok := m.Get("network")
	if !ok {
		return m
	}
	net, _ := netVal.(string)
	if !strings.EqualFold(net, splithttpNetwork) {
		return m
	}
	opts, hasOpts := m.Get(splithttpOptsKey)
	out := yamlx.NewOMap()
	for _, k := range m.Keys() {
		v, _ := m.Get(k)
		switch k {
		case "network":
			out.Set(k, xhttpNetwork)
		case splithttpOptsKey:
			// Set() overwrites in place: an xhttp-opts copied below (or
			// pre-existing) is replaced by the normalized splithttp-opts.
			out.Set(xhttpOptsKey, normalizeXHTTPOpts(opts))
		case xhttpOptsKey:
			if hasOpts {
				continue // superseded by the normalized splithttp-opts
			}
			out.Set(k, v)
		default:
			out.Set(k, v)
		}
	}
	return out
}

// normalizeXHTTPAny normalizes any node value shape: ordered maps (OMap),
// decoded generic maps (map[string]any) and raw YAML nodes.
func normalizeXHTTPAny(v any) any {
	switch t := v.(type) {
	case *yamlx.OMap:
		return normalizeXHTTPOMap(t)
	case map[string]any:
		if net, _ := t["network"].(string); !strings.EqualFold(net, splithttpNetwork) {
			return v
		}
		return omapFromMap(t, normalizeXHTTPOpts(t[splithttpOptsKey]))
	case *yaml.Node:
		if t.Kind != yaml.MappingNode {
			return v
		}
		normalizeXHTTPYAMLMapping(t)
		return v
	default:
		return v
	}
}

// omapFromMap rebuilds a generic map as an OMap, swapping the opts key.
func omapFromMap(src map[string]any, normalizedOpts any) *yamlx.OMap {
	out := yamlx.NewOMap()
	for _, k := range sortedKeys(src) {
		switch k {
		case "network":
			out.Set(k, xhttpNetwork)
		case splithttpOptsKey:
			out.Set(xhttpOptsKey, normalizedOpts)
		case xhttpOptsKey:
			if _, hasSplit := src[splithttpOptsKey]; hasSplit {
				continue
			}
			out.Set(k, src[k])
		default:
			out.Set(k, src[k])
		}
	}
	return out
}

// normalizeXHTTPOpts normalizes the splithttp-opts payload: `host` may be
// a single string or a list (mihomo wants a string), `headers` values may
// be lists (mihomo wants strings). Handles map[string]any, OMap and YAML
// mapping nodes. Unknown keys ride along untouched.
func normalizeXHTTPOpts(v any) any {
	switch t := v.(type) {
	case map[string]any:
		return normOptsGeneric(t)
	case *yamlx.OMap:
		return normOptsOMap(t)
	case *yaml.Node:
		if t.Kind == yaml.MappingNode {
			normalizeXHTTPYAMLOpts(t)
		}
		return v
	default:
		return v
	}
}

func normOptsGeneric(src map[string]any) *yamlx.OMap {
	out := yamlx.NewOMap()
	for _, k := range sortedKeys(src) {
		switch k {
		case "host":
			out.Set(k, firstOf(src[k]))
		case "headers":
			out.Set(k, normHeadersGeneric(src[k]))
		default:
			out.Set(k, src[k])
		}
	}
	return out
}

func normOptsOMap(src *yamlx.OMap) *yamlx.OMap {
	out := yamlx.NewOMap()
	for _, k := range src.Keys() {
		v, _ := src.Get(k)
		switch k {
		case "host":
			out.Set(k, firstOf(v))
		case "headers":
			out.Set(k, normHeadersAny(v))
		default:
			out.Set(k, v)
		}
	}
	return out
}

func normHeadersGeneric(v any) any { return normHeadersAny(v) }

// normHeadersAny flattens a headers map whose values may be lists into
// single strings (mihomo XHTTPOptions.Headers is map[string]string).
func normHeadersAny(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := yamlx.NewOMap()
		for _, k := range sortedKeys(t) {
			out.Set(k, firstOf(t[k]))
		}
		return out
	case *yamlx.OMap:
		out := yamlx.NewOMap()
		for _, k := range t.Keys() {
			hv, _ := t.Get(k)
			out.Set(k, firstOf(hv))
		}
		return out
	default:
		return v
	}
}

// firstOf returns the first entry of a list, or the value itself when it
// is not a list.
func firstOf(v any) any {
	if l := strListOf(v); len(l) > 0 {
		return l[0]
	}
	return v
}

// NormalizeXHTTPSeq rewrites splithttp naming on a raw YAML proxies
// sequence (the clash-document splice path). Nodes are edited in place;
// non-mapping entries are left alone.
func NormalizeXHTTPSeq(items []*yaml.Node) []*yaml.Node {
	for _, item := range items {
		if item == nil || item.Kind != yaml.MappingNode {
			continue
		}
		normalizeXHTTPYAMLMapping(item)
	}
	return items
}

// normalizeXHTTPYAMLMapping rewrites one YAML proxy mapping node in place.
func normalizeXHTTPYAMLMapping(m *yaml.Node) {
	networkIdx := -1
	optsIdx := -1
	for i := 0; i+1 < len(m.Content); i += 2 {
		switch m.Content[i].Value {
		case "network":
			if m.Content[i+1].Value == splithttpNetwork {
				networkIdx = i + 1
			}
		case splithttpOptsKey:
			optsIdx = i + 1
		}
	}
	if networkIdx < 0 {
		return
	}
	m.Content[networkIdx].Value = xhttpNetwork
	m.Content[networkIdx].Tag = "!!str"
	if optsIdx < 0 {
		return
	}
	m.Content[optsIdx-1].Value = xhttpOptsKey // rename the key node
	if m.Content[optsIdx].Kind == yaml.MappingNode {
		normalizeXHTTPYAMLOpts(m.Content[optsIdx])
	}
}

// normalizeXHTTPYAMLOpts flattens host/headers value nodes to scalars.
func normalizeXHTTPYAMLOpts(opts *yaml.Node) {
	for i := 0; i+1 < len(opts.Content); i += 2 {
		key := opts.Content[i].Value
		val := opts.Content[i+1]
		switch key {
		case "host":
			if val.Kind == yaml.SequenceNode && len(val.Content) > 0 {
				replaceWithScalar(opts, i+1, val.Content[0].Value)
			}
		case "headers":
			if val.Kind == yaml.MappingNode {
				for j := 0; j+1 < len(val.Content); j += 2 {
					hv := val.Content[j+1]
					if hv.Kind == yaml.SequenceNode && len(hv.Content) > 0 {
						replaceWithScalar(val, j+1, hv.Content[0].Value)
					}
				}
			}
		}
	}
}

// replaceWithScalar swaps a value node for a plain string scalar.
func replaceWithScalar(parent *yaml.Node, idx int, s string) {
	if s == "" {
		return
	}
	parent.Content[idx] = &yaml.Node{
		Kind:  yaml.ScalarNode,
		Tag:   "!!str",
		Value: s,
	}
}
