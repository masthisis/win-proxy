package engine

// lifecycle_test.go drives the real Manager and Runner against a fake core.
// The fake core is this test binary re-executed, so the tests also run on
// Windows. Its behaviour is read from files in the core dir and can change
// between launches.

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/neurorift/neurorift/internal/bus"
	"github.com/neurorift/neurorift/internal/nr"
	"github.com/neurorift/neurorift/internal/profile"
	"github.com/neurorift/neurorift/internal/settings"
)

const fakeCoreEnv = "NR_FAKE_CORE"

func TestMain(m *testing.M) {
	if os.Getenv(fakeCoreEnv) != "" {
		fakeCore()
		return
	}
	os.Exit(m.Run())
}

// Bytes appended to a fake core make that build behave differently.
const (
	buildRejects = "+rejects-profile"
	buildHangs   = "+hangs-on-probe"
)

func isBuild(suffix string) bool {
	self, _ := os.Executable()
	raw, _ := os.ReadFile(self)
	return bytes.HasSuffix(raw, []byte(suffix))
}

func fakeCore() {
	if len(os.Args) > 1 && os.Args[1] == "-v" {
		if isBuild(buildHangs) {
			time.Sleep(time.Minute)
		}
		fmt.Println("Mihomo Meta v1.0.0 fake")
		return
	}
	fs := flag.NewFlagSet("core", flag.ExitOnError)
	dir := fs.String("d", "", "")
	cfgPath := fs.String("f", "", "")
	_ = fs.Parse(os.Args[1:])
	has := func(name string) bool { return fileExists(filepath.Join(*dir, name)) }

	raw, _ := os.ReadFile(*cfgPath)
	if has("reject-all") || ((has("reject-marker") || isBuild(buildRejects)) && bytes.Contains(raw, []byte("poison.example"))) {
		// No trailing newline: the last words must still be noticed.
		fmt.Print(`level=fatal msg="Parse config error: fake"`)
		os.Exit(1)
	}
	if has("crash") {
		fmt.Println("fake core crashing")
		os.Exit(2)
	}
	if has("hang") {
		time.Sleep(time.Minute)
		return
	}
	var cfg struct {
		Controller string `yaml:"external-controller"`
		Mixed      int    `yaml:"mixed-port"`
	}
	_ = yaml.Unmarshal(raw, &cfg)
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", cfg.Mixed))
	if err != nil {
		os.Exit(3)
	}
	defer ln.Close()
	http.HandleFunc("/version", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, `{"version":"fake"}`) })
	http.HandleFunc("/traffic", func(w http.ResponseWriter, r *http.Request) {
		for r.Context().Err() == nil {
			fmt.Fprint(w, `{"up":1,"down":2}`+"\n")
			w.(http.Flusher).Flush()
			time.Sleep(20 * time.Millisecond)
		}
	})
	http.HandleFunc("/die", func(http.ResponseWriter, *http.Request) { os.Exit(4) })
	http.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, `{}`) })
	_ = http.ListenAndServe(cfg.Controller, nil)
}

type lab struct {
	*Manager
	t *testing.T
}

func newLab(t *testing.T) *lab {
	t.Helper()
	t.Setenv(fakeCoreEnv, "1")
	root := t.TempDir()
	coreDir := filepath.Join(root, "core")
	for _, d := range []string{coreDir, filepath.Join(root, "providers"), filepath.Join(root, "clash")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	log := testLogger()
	b := bus.New(log)
	set := settings.NewManager(filepath.Join(root, "settings.json"), b, log)
	cur := set.Get()
	cur.Ports.Mixed, cur.Ports.Controller, cur.Ports.SpeedTest = testPort(t), testPort(t), testPort(t)
	if _, err := set.Replace(cur); err != nil {
		t.Fatal(err)
	}
	profs := profile.NewManager(filepath.Join(root, "profiles.json"),
		filepath.Join(root, "providers"), filepath.Join(root, "clash"), b, set, log)
	m := NewManager(set, profs, b, coreDir, log)
	m.Runner.guard.unit = time.Millisecond

	self, err := os.ReadFile(mustExe(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(m.Core.BinaryPath(false), self, 0o755); err != nil {
		t.Fatal(err)
	}
	m.Core.saveMeta(CoreMeta{Version: "v1.0.0", Channel: "stable"})
	t.Cleanup(func() { _ = m.Stop() })
	return &lab{Manager: m, t: t}
}

func mustExe(t *testing.T) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return exe
}

// mode switches the fake core's behaviour for its next launch.
func (l *lab) mode(name string) {
	l.t.Helper()
	if err := os.WriteFile(filepath.Join(l.Core.CoreDir, name), nil, 0o644); err != nil {
		l.t.Fatal(err)
	}
}

func (l *lab) waitState(want nr.CoreState) {
	l.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for l.Status().State != want {
		if time.Now().After(deadline) {
			l.t.Fatalf("state = %+v, want %s", l.Status(), want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (l *lab) mustStart() {
	l.t.Helper()
	if err := l.Start(context.Background()); err != nil {
		l.t.Fatalf("start: %v", err)
	}
	if st := l.Status(); st.State != nr.CoreRunning {
		l.t.Fatalf("state after start = %+v", st)
	}
}

// addPoison activates a profile that a rejecting core refuses to parse.
func (l *lab) addPoison() {
	l.t.Helper()
	const clash = "proxies:\n  - {name: a, type: ss, server: poison.example, port: 1, cipher: aes-128-gcm, password: p}\nrules:\n  - MATCH,DIRECT\n"
	if _, err := l.Profiles.AddFromText(context.Background(), clash, "bad"); err != nil {
		l.t.Fatal(err)
	}
}

// stageBuild stages this test binary plus suffix as core v2.0.0.
func (l *lab) stageBuild(suffix string) *stagedCore {
	l.t.Helper()
	self, err := os.ReadFile(mustExe(l.t))
	if err != nil {
		l.t.Fatal(err)
	}
	path, err := l.Core.writeStaged(append(self, suffix...))
	if err != nil {
		l.t.Fatal(err)
	}
	return &stagedCore{path: path, dst: l.Core.BinaryPath(false), meta: CoreMeta{Version: "v2.0.0"}}
}

func (l *lab) killCore() {
	req, _ := http.NewRequest(http.MethodGet, l.API().base+"/die", nil)
	if resp, err := http.DefaultClient.Do(req); err == nil {
		resp.Body.Close()
	}
}

// A core that keeps dying after a healthy start must end in "failed": a UI
// that says "running" over a dead port leaves the machine without internet.
func TestCrashLoopEndsInFailed(t *testing.T) {
	l := newLab(t)
	l.mustStart()
	l.mode("crash")
	l.killCore()
	l.waitState(nr.CoreFailed)
	if !l.Runner.GaveUp() || l.Runner.Running() || l.Runner.Restarting() {
		t.Fatal("runner must have given up")
	}
}

func TestSingleCrashRecovers(t *testing.T) {
	l := newLab(t)
	l.mustStart()
	l.killCore()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := l.API().Version(context.Background()); err == nil && l.Runner.Running() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("core was not relaunched")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// User restarts are not crashes.
func TestManyRestartsDoNotTripGuard(t *testing.T) {
	l := newLab(t)
	l.mustStart()
	for i := 0; i < maxCrashes+2; i++ {
		if err := l.Restart(context.Background()); err != nil {
			t.Fatalf("restart %d: %v", i, err)
		}
	}
}

// Stop then Start while the old supervisor waits out its backoff must leave
// exactly the new process alone.
func TestStaleSupervisorCannotTouchNewCore(t *testing.T) {
	l := newLab(t)
	l.Runner.guard.unit = 150 * time.Millisecond
	l.mode("crash")
	bin, dir := l.Core.BinaryPath(false), l.Core.CoreDir
	if err := l.Runner.Start(bin, dir, "none"); err != nil {
		t.Fatal(err)
	}
	for !l.Runner.Restarting() {
		time.Sleep(time.Millisecond)
	}
	l.Runner.Stop()
	_ = os.Remove(filepath.Join(dir, "crash"))
	l.mode("hang")
	if err := l.Runner.Start(bin, dir, "none"); err != nil {
		t.Fatal(err)
	}
	l.Runner.mu.Lock()
	p := l.Runner.proc
	l.Runner.mu.Unlock()
	time.Sleep(700 * time.Millisecond)
	l.Runner.mu.Lock()
	defer l.Runner.mu.Unlock()
	if p == nil || l.Runner.proc != p {
		t.Fatal("the old supervisor replaced the new core")
	}
}

func TestStopCancelsStartInProgress(t *testing.T) {
	l := newLab(t)
	l.mode("hang")
	errc := make(chan error, 1)
	go func() { errc <- l.Start(context.Background()) }()
	for !l.Runner.Running() {
		time.Sleep(5 * time.Millisecond)
	}
	begin := time.Now()
	_ = l.Stop()
	if d := time.Since(begin); d > 6*time.Second {
		t.Fatalf("Stop waited %v for the start", d)
	}
	if err := <-errc; !errors.Is(err, context.Canceled) {
		t.Fatalf("start error = %v, want context.Canceled", err)
	}
	if st := l.Status(); st.State != nr.CoreStopped {
		t.Fatalf("state = %+v, want stopped", st)
	}
}

// The profile is rejected: the engine must come up on the safe config, tell
// the UI, and keep its live data after Start returned.
func TestSafeModeStartsAndStreams(t *testing.T) {
	l := newLab(t)
	l.mode("reject-marker")
	notified := make(chan struct{}, 1)
	l.Bus.Subscribe(context.Background(), nr.EventEngineSafeMode, func(string, any) { notified <- struct{}{} })
	ctx, cancel := context.WithCancel(context.Background())
	l.addPoison()
	if err := l.Start(ctx); err != nil {
		t.Fatalf("start: %v", err)
	}
	if st := l.Status(); st.State != nr.CoreRunning || !strings.Contains(st.Detail, "SAFE MODE") {
		t.Fatalf("status = %+v", st)
	}
	select {
	case <-notified:
	case <-time.After(time.Second):
		t.Fatal("no safe-mode event")
	}
	cancel() // the caller's request is over; the engine is not
	ticks := make(chan struct{}, 100)
	l.Bus.Subscribe(context.Background(), nr.EventTraffic, func(string, any) {
		select {
		case ticks <- struct{}{}:
		default:
		}
	})
	select {
	case <-ticks:
	case <-time.After(5 * time.Second):
		t.Fatal("live traffic stopped after start")
	}
}

func TestSafeModeAlsoRejectedFails(t *testing.T) {
	l := newLab(t)
	l.mode("reject-all")
	if err := l.Start(context.Background()); err == nil {
		t.Fatal("start must fail")
	}
	if st := l.Status(); st.State != nr.CoreFailed {
		t.Fatalf("state = %+v, want failed", st)
	}
}

// --- core updates -----------------------------------------------------------

func TestFailedUpdateKeepsRunningCore(t *testing.T) {
	withIsolatedMirrors(t, "")
	old := releasesLatestURL
	releasesLatestURL = "http://127.0.0.1:1/releases/latest"
	t.Cleanup(func() { releasesLatestURL = old })

	l := newLab(t)
	l.mustStart()
	if err := l.UpdateCore(context.Background()); err == nil {
		t.Fatal("update must report that GitHub is unreachable")
	}
	if st := l.Status(); st.State != nr.CoreRunning || !l.Runner.Running() {
		t.Fatalf("a failed update took the engine down: %+v", st)
	}
	if _, has, err := l.CheckCoreUpdate(context.Background()); err == nil || has {
		t.Fatal("an unreachable GitHub must not look like an update")
	}
}

func TestBrokenNewCoreIsRolledBack(t *testing.T) {
	l := newLab(t)
	l.mustStart()
	staged, err := l.Core.writeStaged([]byte("not a program"))
	if err != nil {
		t.Fatal(err)
	}
	err = l.swapCore(context.Background(), &stagedCore{
		path: staged, dst: l.Core.BinaryPath(false), meta: CoreMeta{Version: "v2.0.0"},
	})
	if err == nil {
		t.Fatal("swap must report the broken core")
	}
	if st := l.Status(); st.State != nr.CoreRunning {
		t.Fatalf("previous core not restored: %+v", st)
	}
	if v := l.Core.LoadMeta().Version; v != "v1.0.0" {
		t.Fatalf("meta version = %s, want the previous one", v)
	}
}

// A new core that refuses the profile the old one accepted is no upgrade.
func TestCoreRejectingProfileIsRolledBack(t *testing.T) {
	l := newLab(t)
	l.addPoison()
	l.mustStart()
	if err := l.swapCore(context.Background(), l.stageBuild(buildRejects)); err == nil {
		t.Fatal("swap must report the rejected profile")
	}
	if st := l.Status(); st.State != nr.CoreRunning || st.Detail != "" {
		t.Fatalf("status = %+v, want the old core on the real profile", st)
	}
	if v := l.Core.LoadMeta().Version; v != "v1.0.0" {
		t.Fatalf("meta version = %s, want the previous one", v)
	}
}

// Only Stop may interrupt a swap, not the caller going away.
func TestSwapSurvivesCallerCancel(t *testing.T) {
	l := newLab(t)
	l.mustStart()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := l.swapCore(ctx, l.stageBuild("")); err != nil {
		t.Fatal(err)
	}
	if st := l.Status(); st.State != nr.CoreRunning || l.Core.LoadMeta().Version != "v2.0.0" {
		t.Fatalf("status = %+v", st)
	}
}

func TestProbeStopsWithContext(t *testing.T) {
	l := newLab(t)
	path := l.stageBuild(buildHangs).path
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	begin := time.Now()
	if _, err := probeVersion(ctx, path); err == nil {
		t.Fatal("a hanging core must fail its self-check")
	}
	if d := time.Since(begin); d > 5*time.Second {
		t.Fatalf("probe ignored its context for %v", d)
	}
}

func TestUpdateLeavesStoppedEngineStopped(t *testing.T) {
	l := newLab(t)
	if err := l.swapCore(context.Background(), l.stageBuild("")); err != nil {
		t.Fatal(err)
	}
	if l.Runner.Running() || l.Core.LoadMeta().Version != "v2.0.0" {
		t.Fatal("the core must be replaced without starting the engine")
	}
}

func TestIsCoreUpdate(t *testing.T) {
	for _, c := range []struct {
		installed, tag string
		pre, want      bool
	}{
		{"v1.19.35", "v1.19.36", false, true},
		{"v1.19.35", "v1.19.35", false, false},
		{"v1.19.36", "v1.19.35", false, false}, // never a downgrade
		{"", "v1.19.35", false, false},
		{"alpha-1", "alpha-2", true, true},
	} {
		if got := isCoreUpdate(c.installed, &Release{Tag: c.tag, Pre: c.pre}); got != c.want {
			t.Errorf("isCoreUpdate(%q, %q) = %v, want %v", c.installed, c.tag, got, c.want)
		}
	}
}

// The download layer stores archives without an extension.
func TestExtractBinaryDetectsFormatByContent(t *testing.T) {
	want := []byte("core bytes")
	var zipped, gzipped bytes.Buffer
	zw := zip.NewWriter(&zipped)
	w, _ := zw.Create("mihomo-windows-amd64.exe")
	_, _ = w.Write(want)
	_ = zw.Close()
	gw := gzip.NewWriter(&gzipped)
	_, _ = io.Copy(gw, bytes.NewReader(want))
	_ = gw.Close()
	for name, data := range map[string][]byte{"zip": zipped.Bytes(), "gzip": gzipped.Bytes()} {
		path := filepath.Join(t.TempDir(), "ghfetch-dl-123")
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
		got, err := extractBinary(path)
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("%s: got %q, err %v", name, got, err)
		}
	}
}

func TestCrashGuardTripsOnSixthCrash(t *testing.T) {
	var g crashGuard
	now := time.Now()
	for i := 1; i <= maxCrashes; i++ {
		if _, _, giveUp := g.record(now); giveUp {
			t.Fatalf("gave up after %d crashes", i)
		}
	}
	if _, _, giveUp := g.record(now); !giveUp {
		t.Fatal("must give up")
	}
	if d, _, giveUp := g.record(now.Add(crashWindow + time.Second)); giveUp || d != 2*time.Second {
		t.Fatalf("old crashes must expire (backoff %v, giveUp %v)", d, giveUp)
	}
}
