package platform

// ownership_test.go — issue #189: we remove only what we set, and put back
// exactly what was there before.

import (
	"net"
	"testing"
)

const (
	ours    = "127.0.0.1:7897"
	ourPAC  = "http://127.0.0.1:7899/pac"
	corp    = "10.0.0.1:3128"
	corpPAC = "http://wpad.corp.example/proxy.pac"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func (f *fakeBackend) want(t *testing.T, enabled bool, server, pac string) {
	t.Helper()
	if f.state.Enabled != enabled || (enabled && f.state.Server != server) || f.pac != pac {
		t.Fatalf("proxy = %+v, pac = %q; want enabled=%v server=%q pac=%q", f.state, f.pac, enabled, server, pac)
	}
}

func TestReleaseWithoutLeaseTouchesNothing(t *testing.T) {
	f := newLeaseTest(t)
	f.state = SysProxyState{Enabled: true, Server: corp}
	f.pac = corpPAC
	must(t, leaseSetSystemProxy(f, false, ours, ""))
	f.want(t, true, corp, corpPAC)
}

func TestCompanyPACSurvives(t *testing.T) {
	for name, enable := range map[string]func(*fakeBackend) error{
		"system mode": func(f *fakeBackend) error { return leaseSetSystemProxy(f, true, ours, "") },
		"pac mode":    func(f *fakeBackend) error { return leaseSetPAC(f, ourPAC) },
	} {
		t.Run(name, func(t *testing.T) {
			f := newLeaseTest(t)
			f.pac = corpPAC
			must(t, enable(f))
			if f.pac == corpPAC {
				t.Fatal("the company PAC would override ours")
			}
			must(t, leaseSetSystemProxy(f, false, ours, ""))
			f.want(t, false, "", corpPAC)

			must(t, enable(f)) // and again after a crash
			must(t, leaseRecover(f))
			f.want(t, false, "", corpPAC)
		})
	}
}

func TestCompanyProxySurvivesPACMode(t *testing.T) {
	f := newLeaseTest(t)
	f.state = SysProxyState{Enabled: true, Server: corp}
	must(t, leaseSetPAC(f, ourPAC))
	f.want(t, false, "", ourPAC)
	must(t, leaseSetSystemProxy(f, false, ours, ""))
	f.want(t, true, corp, "")
}

func TestModeSwitchKeepsOriginalState(t *testing.T) {
	f := newLeaseTest(t)
	f.state = SysProxyState{Enabled: true, Server: corp}
	must(t, leaseSetSystemProxy(f, true, ours, ""))
	must(t, leaseSetPAC(f, ourPAC))
	f.want(t, false, "", ourPAC)
	must(t, leaseSetSystemProxy(f, true, ours, ""))
	f.want(t, true, ours, "")
	must(t, leaseSetSystemProxy(f, false, ours, ""))
	f.want(t, true, corp, "")
}

// After a port change our own entry must still be recognised as ours.
func TestPortChangeIsNotForeign(t *testing.T) {
	f := newLeaseTest(t)
	must(t, leaseSetSystemProxy(f, true, ours, ""))
	must(t, leaseSetSystemProxy(f, true, "127.0.0.1:9000", ""))
	must(t, leaseSetSystemProxy(f, false, "127.0.0.1:9000", ""))
	f.want(t, false, "", "")

	must(t, leaseSetPAC(f, ourPAC))
	must(t, leaseSetPAC(f, "http://127.0.0.1:9001/pac"))
	must(t, leaseRecover(f))
	f.want(t, false, "", "")
}

func TestForeignTakeoverIsLeftAlone(t *testing.T) {
	t.Run("proxy replaced ours", func(t *testing.T) {
		f := newLeaseTest(t)
		f.pac = corpPAC
		must(t, leaseSetSystemProxy(f, true, ours, ""))
		f.state = SysProxyState{Enabled: true, Server: corp}
		must(t, leaseSetSystemProxy(f, false, ours, ""))
		f.want(t, true, corp, "") // restoring the old PAC would override it
	})
	t.Run("pac on top of ours", func(t *testing.T) {
		f := newLeaseTest(t)
		must(t, leaseSetSystemProxy(f, true, ours, ""))
		f.pac = corpPAC
		must(t, leaseSetSystemProxy(f, false, ours, ""))
		f.want(t, false, "", corpPAC)
	})
}

// The lease file is best effort. Without it we must still clean up.
func TestReleaseWorksWhenLeaseCannotBeSaved(t *testing.T) {
	f := newLeaseTest(t)
	SetSnapshotDir(t.TempDir() + "/missing/dir")
	f.state = SysProxyState{Enabled: true, Server: corp}
	must(t, leaseSetSystemProxy(f, true, ours, ""))
	must(t, leaseSetSystemProxy(f, false, ours, ""))
	f.want(t, true, corp, "")
}

// Older versions could leave our own entries behind without a lease. They
// must not be mistaken for the user's settings.
func TestOwnLeftoversAreNotRestored(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	dead := "http://" + ln.Addr().String() + "/pac"
	_ = ln.Close()

	f := newLeaseTest(t)
	f.state = SysProxyState{Enabled: true, Server: ours}
	f.pac = dead
	must(t, leaseSetSystemProxy(f, true, ours, ""))
	must(t, leaseSetSystemProxy(f, false, ours, ""))
	f.want(t, false, "", "")

	f.state = SysProxyState{Enabled: true, Server: ours}
	must(t, leaseSetSystemProxy(f, false, ours, ""))
	f.want(t, false, "", "")
}
