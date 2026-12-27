package engine

import (
        "strings"
        "testing"

        "github.com/neurorift/neurorift/internal/profile"
)

// dashboardOn asserts the three external-ui keys (#219) with the expected
// values in the generated document.
func dashboardOn(t *testing.T, out, name, url string) {
        t.Helper()
        for _, want := range []string{
                "external-ui: ui",
                "external-ui-name: " + name,
                "external-ui-url: " + url,
        } {
                if !strings.Contains(out, want) {
                        t.Errorf("missing %q in generated config:\n%s", want, out)
                }
        }
}

// TestDashboardOff_ByteIdenticalDiscipline (issue #219): with no dashboard
// selected (the factory default), no external-ui key may appear — the
// generated config is byte-identical to the pre-#219 output.
func TestDashboardOff_ByteIdenticalDiscipline(t *testing.T) {
        gen := newGenForTest(t, "aaaa",
                profile.Profile{ID: "aaaa", Name: "Sub", Kind: profile.KindNodes},
        )
        out, err := gen.Generate()
        if err != nil {
                t.Fatal(err)
        }
        if strings.Contains(out, "external-ui") {
                t.Errorf("dashboard off must not emit external-ui:\n%s", out)
        }
}

// TestDashboardOn_NodesPath (issue #219): selecting metacubexd emits the
// three keys; the zip URL carries the user's mirror prefix (the core does
// the download).
func TestDashboardOn_NodesPath(t *testing.T) {
        gen := newGenForTest(t, "aaaa",
                profile.Profile{ID: "aaaa", Name: "Sub", Kind: profile.KindNodes},
        )
        st := gen.Settings.Get()
        st.Core.Dashboard = "metacubexd"
        st.Core.GhProxyPrefix = "https://gh-proxy.com/"
        gen.Settings.Replace(st)

        out, err := gen.Generate()
        if err != nil {
                t.Fatal(err)
        }
        dashboardOn(t, out, "metacubexd",
                "https://gh-proxy.com/https://github.com/MetaCubeX/metacubexd/archive/refs/heads/gh-pages.zip")
}

// TestDashboardOn_ClashPath (issue #219): clash-kind profiles get the same
// keys spliced into the user's document.
func TestDashboardOn_ClashPath(t *testing.T) {
        gen := newGenForTest(t, "cccc",
                profile.Profile{ID: "cccc", Name: "Doc", Kind: profile.KindClash},
        )
        st := gen.Settings.Get()
        st.Core.Dashboard = "zashboard"
        gen.Settings.Replace(st)

        out, err := gen.Generate()
        if err != nil {
                t.Fatal(err)
        }
        dashboardOn(t, out, "zashboard",
                "https://github.com/Zephyruso/zashboard/archive/refs/heads/gh-pages.zip")
}

// TestDashboardUnknown_Off: an unknown selector must stay silent (validate
// resets it; configgen is robust regardless).
func TestDashboardUnknown_Off(t *testing.T) {
        gen := newGenForTest(t, "aaaa",
                profile.Profile{ID: "aaaa", Name: "Sub", Kind: profile.KindNodes},
        )
        st := gen.Settings.Get()
        st.Core.Dashboard = "bogus"
        gen.Settings.Replace(st)

        out, err := gen.Generate()
        if err != nil {
                t.Fatal(err)
        }
        if strings.Contains(out, "external-ui") {
                t.Errorf("unknown dashboard must not emit external-ui:\n%s", out)
        }
}

// TestDashboardUIURL covers the helper directly: mirror join (trailing
// slash, non-http junk), unknown and empty selectors.
func TestDashboardUIURL(t *testing.T) {
        const direct = "https://github.com/MetaCubeX/metacubexd/archive/refs/heads/gh-pages.zip"
        cases := []struct{ sel, mirror, want string }{
                {"metacubexd", "", direct},
                {"metacubexd", "https://gh-proxy.com", "https://gh-proxy.com/" + direct},
                {"metacubexd", "https://gh-proxy.com/", "https://gh-proxy.com/" + direct},
                {"metacubexd", "ftp://junk", direct},
                {"zashboard", "", "https://github.com/Zephyruso/zashboard/archive/refs/heads/gh-pages.zip"},
                {"bogus", "", ""},
                {"", "", ""},
        }
        for _, c := range cases {
                if got := dashboardUIURL(c.sel, c.mirror); got != c.want {
                        t.Errorf("dashboardUIURL(%q, %q) = %q, want %q", c.sel, c.mirror, got, c.want)
                }
        }
}
