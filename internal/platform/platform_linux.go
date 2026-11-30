//go:build linux

// Linux OS integration (issue #19, v2.0.0):
//   - system proxy: GNOME/gsettings family (GNOME/Ubuntu/Fedora/Cinnamon/
//     MATE/Budgie/Pop — every desktop shipping glib's gsettings) with the
//     full proxy-lease discipline; KDE (kioslaverc) is detected and
//     reported as unsupported rather than half-written;
//   - core lifecycle: PDEATHSIG on every child spawn — the kernel kills
//     the core when the GUI dies, whatever kills it (the job-object
//     counterpart of the #135 Windows hotfix);
//   - stale-core sweep via /proc before a fresh start.
//
// Autostart is handled by Wails' native AutostartManager (XDG autostart).
package platform

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// cmdTimeout bounds every shell-out (issue #19: "shell-outs go through a
// small exec helper with timeout discipline"). Proxy tools answer in
// milliseconds; ten seconds only guards a wedged dconf/gvfs.
const cmdTimeout = 10 * time.Second

func runCmd(name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), cmdTimeout)
	defer cancel()
	var out bytes.Buffer
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
	}
	return out.String(), nil
}

func toolExists(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

// ---------------------------------------------------------------- system ----

func setSystemProxy(enabled bool, server, bypass string) error {
	if desktopProxyBackend() == nil {
		return errors.New("no supported Linux desktop proxy backend (gsettings) found; set the proxy manually or use TUN mode")
	}
	return leaseSetSystemProxy(desktopProxyBackend(), enabled, server, bypass)
}

func getSystemProxy() (SysProxyState, error) {
	if b := desktopProxyBackend(); b != nil {
		return b.get()
	}
	return SysProxyState{}, nil
}

func setPACAutoconfig(url string) error {
	if desktopProxyBackend() == nil {
		if url == "" {
			return nil
		}
		return errors.New("no supported Linux desktop proxy backend (gsettings) found")
	}
	return desktopProxyBackend().pacSet(url)
}

func getPACAutoconfig() (string, error) {
	if b := desktopProxyBackend(); b != nil {
		return b.pacGet()
	}
	return "", nil
}

func recoverSystemProxy() error {
	if desktopProxyBackend() == nil {
		return nil
	}
	return leaseRecover(desktopProxyBackend())
}

// desktopProxyBackend returns the available backend, or nil when the
// desktop's proxy store is unsupported (KDE Plasma's kioslaverc or a bare
// window manager). gsettings covers every glib-based desktop.
func desktopProxyBackend() proxyBackend {
	if toolExists("gsettings") {
		return &gsettingsProxy{}
	}
	return nil
}

// gsettingsProxy is the org.gnome.system.proxy schema backend. gsettings is
// present on every glib-based desktop — GNOME, Cinnamon, MATE, Budgie,
// Unity, Pop — regardless of the session flavor.
type gsettingsProxy struct{}

func gGet(schema, key string) (string, error) {
	out, err := runCmd("gsettings", "get", schema, key)
	return strings.TrimSpace(out), err
}

func gSet(schema, key, val string) error {
	_, err := runCmd("gsettings", "set", schema, key, val)
	return err
}

// gUnquote strips the single quotes gsettings wraps string values in
// ('manual' -> manual); ints and arrays pass through.
func gUnquote(v string) string {
	v = strings.TrimSpace(v)
	if len(v) >= 2 && v[0] == '\'' && v[len(v)-1] == '\'' {
		return v[1 : len(v)-1]
	}
	return v
}

// gUnquoteArray parses a gvariant array of strings: ['a','b'] -> a,b.
func gUnquoteArray(v string) string {
	v = strings.TrimSpace(v)
	v = strings.TrimPrefix(v, "[")
	v = strings.TrimSuffix(v, "]")
	parts := strings.Split(v, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if s := gUnquote(strings.TrimSpace(p)); s != "" {
			out = append(out, s)
		}
	}
	return strings.Join(out, ",")
}

func (g *gsettingsProxy) get() (SysProxyState, error) {
	mode, err := gGet("org.gnome.system.proxy", "mode")
	if err != nil {
		return SysProxyState{}, err
	}
	mode = gUnquote(mode)
	host := gUnquote(mustG("org.gnome.system.proxy.http", "host"))
	port := mustG("org.gnome.system.proxy.http", "port")
	ignore := gUnquoteArray(mustG("org.gnome.system.proxy", "ignore-hosts"))
	enabled := mode == "manual" && host != ""
	var server string
	if enabled && port != "" && port != "0" {
		server = host + ":" + port
	} else if enabled {
		server = host
	}
	return SysProxyState{Enabled: enabled, Server: server, Bypass: ignore}, nil
}

// mustG is a get that swallows errors: a missing schema key means "unset"
// and must never abort a read of the whole state.
func mustG(schema, key string) string {
	v, err := gGet(schema, key)
	if err != nil {
		return ""
	}
	return v
}

func (g *gsettingsProxy) preState() (SysProxyState, []ServiceSnapshot) {
	st, err := g.get()
	if err != nil {
		st = SysProxyState{}
	}
	return st, nil
}

func (g *gsettingsProxy) apply(server, bypass string) error {
	host, port := splitHostPort(server)
	// http + https both point at the mixed port: the mixed listener
	// accepts CONNECT for tunnels.
	if err := gSet("org.gnome.system.proxy.http", "host", quoteG(host)); err != nil {
		return err
	}
	if err := gSet("org.gnome.system.proxy.http", "port", port); err != nil {
		return err
	}
	if err := gSet("org.gnome.system.proxy.https", "host", quoteG(host)); err != nil {
		return err
	}
	if err := gSet("org.gnome.system.proxy.https", "port", port); err != nil {
		return err
	}
	if bypass != "" {
		if err := gSet("org.gnome.system.proxy", "ignore-hosts", gQuoteArray(bypass)); err != nil {
			return err
		}
	}
	return gSet("org.gnome.system.proxy", "mode", quoteG("manual"))
}

func (g *gsettingsProxy) clear() error {
	return gSet("org.gnome.system.proxy", "mode", quoteG("none"))
}

func (g *gsettingsProxy) restore(snap *ProxySnapshot) error {
	if !snap.PrevEnabled {
		return g.clear()
	}
	host, port := splitHostPort(snap.PrevServer)
	if err := gSet("org.gnome.system.proxy.http", "host", quoteG(host)); err != nil {
		return err
	}
	if port != "" {
		if err := gSet("org.gnome.system.proxy.http", "port", port); err != nil {
			return err
		}
	}
	if snap.PrevBypass != "" {
		if err := gSet("org.gnome.system.proxy", "ignore-hosts", gQuoteArray(snap.PrevBypass)); err != nil {
			return err
		}
	}
	return gSet("org.gnome.system.proxy", "mode", quoteG("manual"))
}

func (g *gsettingsProxy) pacGet() (string, error) {
	mode := gUnquote(mustG("org.gnome.system.proxy", "mode"))
	if mode != "auto" {
		return "", nil
	}
	url := gUnquote(mustG("org.gnome.system.proxy", "autoconfig-url"))
	return url, nil
}

func (g *gsettingsProxy) pacSet(url string) error {
	if url == "" {
		return gSet("org.gnome.system.proxy", "mode", quoteG("none"))
	}
	if err := gSet("org.gnome.system.proxy", "autoconfig-url", quoteG(url)); err != nil {
		return err
	}
	return gSet("org.gnome.system.proxy", "mode", quoteG("auto"))
}

func quoteG(v string) string { return "'" + v + "'" }

// gQuoteArray renders a comma-separated bypass list as a gvariant string
// array: "a,b" -> ['a','b'].
func gQuoteArray(list string) string {
	parts := strings.Split(list, ",")
	quoted := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			quoted = append(quoted, quoteG(p))
		}
	}
	return "[" + strings.Join(quoted, ",") + "]"
}

// splitHostPort splits "127.0.0.1:7897"; a bare host keeps port "".
func splitHostPort(server string) (string, string) {
	if host, port, err := net.SplitHostPort(server); err == nil {
		return host, port
	}
	return server, ""
}

// ---------------------------------------------------------------- spawn -----

// prepareSpawn gives a child the kernel-level kill guarantee: the core dies
// with the GUI whatever kills the GUI (crash, SIGKILL) — the Linux
// counterpart of the Windows kill-on-close job object (#135, #19).
func prepareSpawn(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Pdeathsig = syscall.SIGKILL
}

// killStaleCores sweeps orphaned mihomo processes launched from OUR
// directories before a fresh start: a /proc scan restricted to processes
// whose executable lives under one of the given roots — foreign mihomo
// installs are never touched.
func killStaleCores(roots ...string) int {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return 0
	}
	abs := make([]string, 0, len(roots))
	for _, r := range roots {
		if r == "" {
			continue
		}
		if a, err := filepath.Abs(r); err == nil {
			abs = append(abs, a)
		}
	}
	killed := 0
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid == os.Getpid() {
			continue
		}
		exe, err := os.Readlink(filepath.Join("/proc", e.Name(), "exe"))
		if err != nil {
			continue
		}
		exe = strings.TrimSuffix(exe, " (deleted)")
		if !underAnyRoot(exe, abs) {
			continue
		}
		// Only ever kill cores: a root sweep must not take unrelated
		// children (e.g. an editor launched from the install dir).
		comm, _ := os.ReadFile(filepath.Join("/proc", e.Name(), "comm"))
		if !strings.HasPrefix(string(comm), "mihomo") {
			continue
		}
		if syscall.Kill(pid, syscall.SIGKILL) == nil {
			killed++
		}
	}
	return killed
}

func underAnyRoot(exe string, roots []string) bool {
	for _, r := range roots {
		if r != "" && (exe == r || strings.HasPrefix(exe, r+string(os.PathSeparator))) {
			return true
		}
	}
	return false
}

func isElevated() bool { return os.Geteuid() == 0 }

// assignKillOnCloseJob is the Windows job-object API; on Linux the
// equivalent guarantee is PDEATHSIG in prepareSpawn, so this is a no-op.
func assignKillOnCloseJob(p *os.Process) (func(), error) {
	return func() {}, nil
}
