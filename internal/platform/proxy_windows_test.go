package platform

import (
	"os"
	"testing"
)

// TestWinINetLease drives the lease against the real registry. It changes
// the proxy of the logged-in user, so it runs on throwaway CI machines only.
func TestWinINetLease(t *testing.T) {
	if os.Getenv("GITHUB_ACTIONS") == "" {
		t.Skip("changes the real system proxy; CI only")
	}
	SetSnapshotDir(t.TempDir())
	w := winINetProxy{}
	t.Cleanup(func() { _ = w.clear(); _ = w.pacSet("") })
	want := func(enabled bool, server, bypass, pac string) {
		t.Helper()
		st, err := w.get()
		must(t, err)
		gotPAC, err := w.pacGet()
		must(t, err)
		if st.Enabled != enabled || st.Server != server || st.Bypass != bypass || gotPAC != pac {
			t.Fatalf("got %+v pac=%q; want enabled=%v %q %q pac=%q", st, gotPAC, enabled, server, bypass, pac)
		}
	}
	must(t, w.apply(corp, "*.corp.example"))
	must(t, w.pacSet(corpPAC))

	must(t, SetSystemProxy(true, ours, "<local>"))
	want(true, ours, "<local>", "")
	must(t, SetPACAutoconfig(ourPAC))
	want(false, ours, "<local>", ourPAC)
	must(t, SetSystemProxy(false, ours, ""))
	want(true, corp, "*.corp.example", corpPAC)
	must(t, SetSystemProxy(false, ours, "")) // no lease: a no-op
	want(true, corp, "*.corp.example", corpPAC)
}
