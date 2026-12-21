package profile

// normalize.go repairs the shape mismatches that real-world subscription
// panels emit and that mihomo FATALLY rejects at config parse time.
//
// User report 2026-12-21 (v3.0.0 crash-loop): a panel shipped
// `http-opts: {headers: {User-Agent: "Mozilla/5.0 ..."}}` — a plain string
// — while mihomo's schema requires every http-opts header value to be a
// LIST of strings. The core refuses to start ("Parse config error: proxy 1:
// 'http-opts.headers[User-Agent]' is not a slice") and the supervisor
// crash-loops. Panels emit these wrong shapes constantly, so we coerce
// defensively instead of trusting the wire format.
//
// Rules follow mihomo's documented schema AND mirror what our own share
// link parser (uriparse.go) emits — that parser is by construction
// schema-correct, so these coercions are the canonical shapes:
//
//      http-opts.path           string        -> []string
//      http-opts.headers[...]   string        -> []string
//      h2-opts.host             string        -> []string
//      ws-opts.headers[...]     []any         -> string (inverse trap: ws
//                                               headers are map[string]string)
//      httpupgrade-opts.host    []any         -> string
//      splithttp-opts.host      []any         -> string
//      alpn (any proxy type)    "h2,http/1.1" -> ["h2", "http/1.1"]
//
// The normalizer NEVER drops fields or proxies: it only reshapes values
// that are provably the wrong Go type for the schema. Values that are
// already correct are left untouched (byte-for-byte where possible).

import (
	"strings"

	"github.com/neurorift/neurorift/internal/yamlx"
)

// NormalizeProxyMap reshapes one proxy entry (map form, as decoded from
// YAML/JSON) in place. Safe on nil / non-map input.
func NormalizeProxyMap(m map[string]any) {
	if m == nil {
		return
	}
	normalizeALPN(m)
	net, _ := m["network"].(string)
	switch net {
	case "http":
		opts, _ := m["http-opts"].(map[string]any)
		coerceStringToSlice(opts, "path")
		if headers, ok := opts["headers"].(map[string]any); ok {
			for k, v := range headers {
				if s, ok := v.(string); ok {
					headers[k] = []any{s}
				}
			}
		}
	case "h2", "http2":
		opts, _ := m["h2-opts"].(map[string]any)
		coerceStringToSlice(opts, "host")
	case "ws":
		opts, _ := m["ws-opts"].(map[string]any)
		coerceSliceToString(opts, "headers")
	case "httpupgrade":
		opts, _ := m["httpupgrade-opts"].(map[string]any)
		coerceSliceToString(opts, "host")
	case "splithttp":
		opts, _ := m["splithttp-opts"].(map[string]any)
		coerceSliceToString(opts, "host")
	}
}

// normalizeALPN turns a comma-separated alpn string into the slice mihomo
// expects. Applies to every proxy type (alpn is a common option).
func normalizeALPN(m map[string]any) {
	s, ok := m["alpn"].(string)
	if !ok || strings.TrimSpace(s) == "" {
		return
	}
	parts := strings.Split(s, ",")
	out := make([]any, 0, len(parts))
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	m["alpn"] = out
}

// coerceStringToSlice wraps a plain string value at opts[key] into a
// one-element slice (mihomo: []string).
func coerceStringToSlice(opts map[string]any, key string) {
	if opts == nil {
		return
	}
	if s, ok := opts[key].(string); ok {
		opts[key] = []any{s}
	}
}

// coerceSliceToString collapses a slice-valued field at opts[key] into a
// comma-joined string (mihomo: string-typed fields like ws-opts.headers
// values). A plain string passes through untouched.
func coerceSliceToString(opts map[string]any, key string) {
	if opts == nil {
		return
	}
	raw, ok := opts[key]
	if !ok {
		return
	}
	// headers is a map: fix its VALUES instead.
	if headers, ok := raw.(map[string]any); ok {
		for k, v := range headers {
			switch t := v.(type) {
			case []any:
				headers[k] = joinList(t)
			case []string:
				anyList := make([]any, len(t))
				for i, s := range t {
					anyList[i] = s
				}
				headers[k] = joinList(anyList)
			}
		}
		return
	}
	// host-like fields: a direct list value.
	switch t := raw.(type) {
	case []any:
		opts[key] = joinList(t)
	case []string:
		anyList := make([]any, len(t))
		for i, s := range t {
			anyList[i] = s
		}
		opts[key] = joinList(anyList)
	}
}

// joinList joins a list of scalars into one comma-separated string,
// skipping non-string elements.
func joinList(items []any) string {
	parts := make([]string, 0, len(items))
	for _, it := range items {
		if s, ok := it.(string); ok && s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, ", ")
}

// NormalizeProxyOMap reshapes one proxy entry stored as an ordered map
// (the share-link / sing-box parser representation). Values corrected in
// place; schema-correct entries are untouched.
func NormalizeProxyOMap(o *yamlx.OMap) {
	if o == nil {
		return
	}
	if s, ok := o.Get("alpn"); ok {
		if alpn, ok := s.(string); ok && strings.TrimSpace(alpn) != "" {
			parts := strings.Split(alpn, ",")
			out := make([]string, 0, len(parts))
			for _, p := range parts {
				if t := strings.TrimSpace(p); t != "" {
					out = append(out, t)
				}
			}
			o.Set("alpn", out)
		}
	}
	net := omapString(o, "network")
	var optsKey string
	switch net {
	case "http":
		optsKey = "http-opts"
	case "h2", "http2":
		optsKey = "h2-opts"
	case "ws":
		optsKey = "ws-opts"
	case "httpupgrade":
		optsKey = "httpupgrade-opts"
	case "splithttp":
		optsKey = "splithttp-opts"
	default:
		return
	}
	raw, ok := o.Get(optsKey)
	if !ok {
		return
	}
	opts, ok := raw.(*yamlx.OMap)
	if !ok {
		return
	}
	switch net {
	case "http":
		if p, ok := opts.Get("path"); ok {
			if s, ok := p.(string); ok && s != "" {
				opts.Set("path", []string{s})
			}
		}
		if h, ok := opts.Get("headers"); ok {
			if hdr, ok := h.(*yamlx.OMap); ok {
				for _, k := range hdr.Keys() {
					if v, ok := hdr.Get(k); ok {
						if s, ok := v.(string); ok {
							hdr.Set(k, []string{s})
						}
					}
				}
			}
		}
	case "h2", "http2":
		if h, ok := opts.Get("host"); ok {
			if s, ok := h.(string); ok && s != "" {
				opts.Set("host", []string{s})
			}
		}
	case "ws":
		fixOMapStringValues(opts, "headers")
	case "httpupgrade", "splithttp":
		fixOMapStringValues(opts, "host")
	}
}

// omapString reads a string-valued key from an OMap.
func omapString(o *yamlx.OMap, key string) string {
	if v, ok := o.Get(key); ok {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return ""
}

// fixOMapStringValues collapses slice values under opts[key] (either a
// nested OMap of header values or a direct field) into comma-joined
// strings, matching mihomo's string-typed schema fields.
func fixOMapStringValues(opts *yamlx.OMap, key string) {
	raw, ok := opts.Get(key)
	if !ok {
		return
	}
	join := func(v any) (any, bool) {
		switch t := v.(type) {
		case []string:
			return strings.Join(t, ", "), true
		case []any:
			parts := make([]string, 0, len(t))
			for _, it := range t {
				if s, ok := it.(string); ok && s != "" {
					parts = append(parts, s)
				}
			}
			return strings.Join(parts, ", "), true
		}
		return v, false
	}
	if nested, ok := raw.(*yamlx.OMap); ok {
		for _, k := range nested.Keys() {
			if v, ok := nested.Get(k); ok {
				if fixed, changed := join(v); changed {
					nested.Set(k, fixed)
				}
			}
		}
		return
	}
	if fixed, changed := join(raw); changed {
		opts.Set(key, fixed)
	}
}
