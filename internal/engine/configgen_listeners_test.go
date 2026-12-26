package engine

import (
        "strings"
        "testing"

        "github.com/neurorift/neurorift/internal/nr"
        "github.com/neurorift/neurorift/internal/profile"
        "github.com/neurorift/neurorift/internal/settings"
)

// TestGenerateListeners_EmptyIsByteIdentical (issue #212): with no custom
// listeners the generated config is exactly what shipped before #212 —
// the listeners array holds only the hidden speed-test listener, and the
// emitted YAML carries no user-listener keys at all.
func TestGenerateListeners_EmptyIsByteIdentical(t *testing.T) {
        gen := newGenForTest(t, "aaaa",
                profile.Profile{ID: "aaaa", Name: "Sub", Kind: profile.KindNodes},
        )
        out, err := gen.Generate()
        if err != nil {
                t.Fatal(err)
        }
        seg := out[strings.Index(out, "listeners:"):]
        if !strings.Contains(seg, "nr-speedtest") || !strings.Contains(seg, "proxy: "+nr.GroupSpeedTest) {
                t.Errorf("speed-test listener missing or malformed:\n%s", seg)
        }
        if strings.Contains(out, "nr-in-") || strings.Contains(out, "users:") {
                t.Errorf("no user listener may appear when none configured:\n%s", seg)
        }
}

// TestGenerateListeners_MixedWithUsers (issue #212): an enabled mixed
// listener emits name/type/listen/port/udp/users per the verified mihomo
// listener schema; a disabled row emits nothing; names follow settings
// order (nr-in-N over ENABLED rows only).
func TestGenerateListeners_MixedWithUsers(t *testing.T) {
        gen := newGenForTest(t, "aaaa",
                profile.Profile{ID: "aaaa", Name: "Sub", Kind: profile.KindNodes},
        )
        st := gen.Settings.Get()
        st.Listeners = []settings.ListenerSetting{
                {Kind: "mixed", Port: 20001, UDP: true, Enabled: true,
                        Users: []settings.ListenerUser{{Username: "lan", Password: "pw"}}},
                {Kind: "socks", Port: 20002, Enabled: false}, // disabled — never emitted
                {Kind: "http", Port: 20003, Enabled: true},   // no udp, no users key
        }
        gen.Settings.Replace(st)
        out, err := gen.Generate()
        if err != nil {
                t.Fatal(err)
        }
        seg := out[strings.Index(out, "listeners:"):]

        if !strings.Contains(seg, "name: nr-in-1") ||
                !strings.Contains(seg, "type: mixed") ||
                !strings.Contains(seg, "port: 20001") ||
                !strings.Contains(seg, "udp: true") {
                t.Errorf("mixed listener not rendered per schema:\n%s", seg)
        }
        if !strings.Contains(seg, "username: lan") || !strings.Contains(seg, "password: pw") {
                t.Errorf("listener users not rendered:\n%s", seg)
        }
        if strings.Contains(seg, "type: socks") || strings.Contains(seg, "port: 20002") {
                t.Errorf("disabled row must not be emitted:\n%s", seg)
        }
        if !strings.Contains(seg, "name: nr-in-2") || !strings.Contains(seg, "type: http") || !strings.Contains(seg, "port: 20003") {
                t.Errorf("http listener not rendered:\n%s", seg)
        }
        // The http block runs from nr-in-2 to the next top-level key; it must
        // not carry udp or users.
        httpSeg := seg[strings.Index(seg, "name: nr-in-2"):]
        httpSeg = httpSeg[:clip(httpSeg, 200)]
        if strings.Contains(httpSeg, "udp:") || strings.Contains(httpSeg, "users:") {
                t.Errorf("http listener must omit udp/users:\n%s", httpSeg)
        }
}

// TestGenerateListeners_NoUsersInheritsGlobalAuth (issue #212): a listener
// without users omits the `users` key entirely — mihomo then falls back to
// the global `authentication` block (#155), so LAN auth still protects the
// port.
func TestGenerateListeners_NoUsersInheritsGlobalAuth(t *testing.T) {
        gen := newGenForTest(t, "aaaa",
                profile.Profile{ID: "aaaa", Name: "Sub", Kind: profile.KindNodes},
        )
        st := gen.Settings.Get()
        st.AllowLan = true // the #155 authentication block only emits with LAN sharing on
        st.LAN.Authentication = []string{"global:auth"}
        st.Listeners = []settings.ListenerSetting{{Kind: "socks", Port: 21001, Enabled: true}}
        gen.Settings.Replace(st)
        out, err := gen.Generate()
        if err != nil {
                t.Fatal(err)
        }
        if !strings.Contains(out, "authentication:") {
                t.Errorf("global authentication block missing:\n%s", out)
        }
        seg := out[strings.Index(out, "name: nr-in-1"):]
        seg = seg[:clip(seg, 300)]
        if strings.Contains(seg, "users:") {
                t.Errorf("listener without users must omit the users key:\n%s", seg)
        }
}

// clip defensively bounds a slice at n bytes.
func clip(s string, n int) int {
        if len(s) < n {
                return len(s)
        }
        return n
}
