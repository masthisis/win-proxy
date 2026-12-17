package engine

// manager_test.go — owner order 2026-12-17 ("open and start in ANY
// SITUATION"): the engine must survive transient core crashes, foreign port
// squatters, and AV-blocked binaries, and its errors must quote the core's
// own output. These tests pin that contract.

import (
        "context"
        "fmt"
        "net"
        "net/http"
        "net/http/httptest"
        "os"
        "path/filepath"
        "runtime"
        "strconv"
        "strings"
        "sync"
        "testing"
        "time"

        "github.com/neurorift/neurorift/internal/bus"
        "github.com/neurorift/neurorift/internal/nr"
)

// fakeHost implements coreHost for health-wait tests.
type fakeHost struct {
        mu         sync.Mutex
        running    bool
        restarting bool
}

func (f *fakeHost) Running() bool    { f.mu.Lock(); defer f.mu.Unlock(); return f.running }
func (f *fakeHost) Restarting() bool { f.mu.Lock(); defer f.mu.Unlock(); return f.restarting }
func (f *fakeHost) Start(binary, coreDir, configPath string, extraEnv ...string) error {
        return nil
}
func (f *fakeHost) Stop() {}

func (f *fakeHost) set(running, restarting bool) {
        f.mu.Lock()
        defer f.mu.Unlock()
        f.running = running
        f.restarting = restarting
}

func newTestManager(t *testing.T) (*Manager, *fakeHost) {
        t.Helper()
        lg := testLogger()
        b := bus.New(lg)
        m := &Manager{Bus: b, Log: lg, state: nr.CoreStopped}
        fh := &fakeHost{}
        m.host = fh
        return m, fh
}

func testPort(t *testing.T) int {
        t.Helper()
        ln, err := net.Listen("tcp", "127.0.0.1:0")
        if err != nil {
                t.Fatalf("free port: %v", err)
        }
        defer ln.Close()
        return ln.Addr().(*net.TCPAddr).Port
}

// --- waitHealthy / waitMixedPort: the restart-window tolerance ------------

// A core that crashed once and is waiting out its supervised backoff must
// NOT fail the health wait — the engine self-heals when the relaunch comes
// up inside the deadline.
func TestWaitHealthyWaitsThroughSupervisedRestart(t *testing.T) {
        m, fh := newTestManager(t)

        var relaunched atomicBool
        srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
                if !relaunched.get() {
                        w.WriteHeader(http.StatusBadGateway)
                        return
                }
                fmt.Fprint(w, `{"version":"fake"}`)
        }))
        defer srv.Close()
        _, portStr, _ := net.SplitHostPort(strings.TrimPrefix(srv.URL, "http://"))
        port, _ := strconv.Atoi(portStr)
        m.api = NewAPI(port, "")

        // Mixed port already accepting (only the API was dead).
        mixedLn, err := net.Listen("tcp", "127.0.0.1:0")
        if err != nil {
                t.Fatalf("mixed port: %v", err)
        }
        defer mixedLn.Close()
        mixed := mixedLn.Addr().(*net.TCPAddr).Port

        // Core died; supervisor is mid-backoff and relaunches after 700ms.
        fh.set(false, true)
        go func() {
                time.Sleep(700 * time.Millisecond)
                fh.set(true, false)
                relaunched.set(true)
        }()

        if err := m.waitHealthy(context.Background(), mixed); err != nil {
                t.Fatalf("waitHealthy must survive the supervised-restart window: %v", err)
        }
}

// A host that is neither running nor restarting (crash-loop guard engaged)
// fails immediately — no 15s hang on a hopeless case.
func TestWaitHealthyFailsFastWhenHostGaveUp(t *testing.T) {
        m, fh := newTestManager(t)
        m.api = NewAPI(testPort(t), "") // nothing listens: Version always errors
        fh.set(false, false)

        start := time.Now()
        err := m.waitHealthy(context.Background(), 0)
        if err == nil {
                t.Fatal("expected an error")
        }
        if time.Since(start) > 2*time.Second {
                t.Fatalf("gave-up host must fail fast, took %v", time.Since(start))
        }
        if !strings.Contains(err.Error(), "core exited during startup") {
                t.Fatalf("unexpected error: %v", err)
        }
        // Silent death → the antivirus hint, so the user has an action to take.
        if !strings.Contains(err.Error(), "antivirus") {
                t.Fatalf("silent exit must carry the antivirus hint: %v", err)
        }
}

// While a supervised restart is pending, waitMixedPort waits out the window
// instead of declaring the core dead.
func TestWaitMixedPortTimesOutNotDiesDuringRestart(t *testing.T) {
        m, fh := newTestManager(t)
        fh.set(false, true) // restarting forever — the deadline must catch it

        err := m.waitMixedPort(context.Background(), testPort(t))
        if err == nil {
                t.Fatal("expected the port deadline error")
        }
        if !strings.Contains(err.Error(), "not listening after 5s") {
                t.Fatalf("restart window must end in the port deadline, got: %v", err)
        }
}

// --- error details: quote the core's own words -----------------------------

func TestExitedDetailQuotesCoreTail(t *testing.T) {
        m, _ := newTestManager(t)
        m.coreLog("INFO [Config] start initial configuration in progress")
        m.coreLog("FATAL[config] yaml: unmarshal errors: line 42: cannot unmarshal !!str")
        d := m.exitedDetail()
        if !strings.Contains(d, "core exited during startup") ||
                !strings.Contains(d, "FATAL[config] yaml: unmarshal errors") {
                t.Fatalf("detail must quote the core output, got: %s", d)
        }
}

func TestCoreTailCapped(t *testing.T) {
        m, _ := newTestManager(t)
        for i := 0; i < 20; i++ {
                m.coreLog(fmt.Sprintf("line-%02d", i))
        }
        tail := m.coreTailText()
        if strings.Contains(tail, "line-00") || !strings.Contains(tail, "line-19") {
                t.Fatalf("tail must keep only the last lines, got: %s", tail)
        }
        if len(strings.Split(tail, " | ")) != 8 {
                t.Fatalf("tail must hold exactly 8 lines, got: %s", tail)
        }
}

// --- port healing: no other app may block the proxy ------------------------

func TestHealPortMovesOffForeignSquatter(t *testing.T) {
        squatter, err := net.Listen("tcp", "127.0.0.1:0")
        if err != nil {
                t.Fatalf("squatter: %v", err)
        }
        defer squatter.Close()
        held := squatter.Addr().(*net.TCPAddr).Port

        got := healPort("mixed", held, testLogger())
        if got == held {
                t.Fatalf("port %d is squatted — healPort must move off it", held)
        }
        if got < 1024 || !portBindable(got) {
                t.Fatalf("healed port %d must be valid and free", got)
        }

        free := testPort(t)
        if got := healPort("controller", free, testLogger()); got != free {
                t.Fatalf("a free port must stay untouched (%d → %d)", free, got)
        }
}

// --- self-heal triage: only AV-shaped failures trigger a re-download -------

func TestHealWorthTrying(t *testing.T) {
        m, _ := newTestManager(t)
        dir := t.TempDir()
        bin := filepath.Join(dir, "mihomo")
        if err := os.WriteFile(bin, []byte("x"), 0o755); err != nil {
                t.Fatal(err)
        }

        if m.healWorthTrying(nil, bin) {
                t.Fatal("nil error must not heal")
        }
        cfgErr := fmt.Errorf("core exited during startup — last core output: FATAL yaml: line 5: bad mapping")
        if m.healWorthTrying(cfgErr, bin) {
                t.Fatal("a config error with existing binary must fail fast, not re-download")
        }
        if !m.healWorthTrying(fmt.Errorf("start core: Access is denied."), bin) {
                t.Fatal("denied spawn must heal")
        }
        if !m.healWorthTrying(cfgErr, filepath.Join(dir, "gone.exe")) {
                t.Fatal("vanished binary must heal")
        }
        silent := "core exited during startup without any output — the core binary was most likely blocked by antivirus"
        if !m.healWorthTrying(fmt.Errorf("%s", silent), bin) {
                t.Fatal("silent death must heal")
        }
}

// --- runner: the restart window is observable ------------------------------

// A real process that dies instantly must flip Restarting() during the
// backoff window, and Stop() cancels the pending relaunch.
func TestRunnerRestartsThroughBackoffWindow(t *testing.T) {
        dir := t.TempDir()
        var script, run string
        if runtime.GOOS == "windows" {
                script = filepath.Join(dir, "fake-core.bat")
                run = "@exit /b 1"
        } else {
                script = filepath.Join(dir, "fake-core.sh")
                run = "#!/bin/sh\nexit 1\n"
        }
        if err := os.WriteFile(script, []byte(run), 0o755); err != nil {
                t.Fatal(err)
        }

        r := NewRunner(func(string) {})
        if err := r.Start(script, dir, filepath.Join(dir, "config.yaml")); err != nil {
                t.Fatalf("runner start: %v", err)
        }
        defer r.Stop()

        // The process exits within milliseconds; the waiter then holds the
        // restarting flag through the backoff window.
        deadline := time.Now().Add(3 * time.Second)
        for !r.Restarting() {
                if time.Now().After(deadline) {
                        t.Fatal("runner never entered the restart window")
                }
                if r.Running() {
                        continue // relaunched by the loop — fine, it will die again
                }
                time.Sleep(20 * time.Millisecond)
        }
        // GaveUp must NOT trip after a single crash.
        if r.GaveUp() {
                t.Fatal("one crash must not trip the guard")
        }
        r.Stop()
        if r.Restarting() || r.Running() || r.GaveUp() {
                t.Fatal("Stop must clear running/restarting/gaveUp")
        }
}

// atomicBool keeps the race detector quiet in the API-gate test.
type atomicBool struct {
        mu sync.Mutex
        v  bool
}

func (a *atomicBool) set(v bool) { a.mu.Lock(); a.v = v; a.mu.Unlock() }
func (a *atomicBool) get() bool  { a.mu.Lock(); defer a.mu.Unlock(); return a.v }
