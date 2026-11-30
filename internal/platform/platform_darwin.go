//go:build darwin

// macOS OS integration (issue #19, v2.0.0):
//   - system proxy: networksetup per network service (Wi-Fi, Ethernet,
//     ...) — Web + Secure proxies point at the mixed port, bypass domains
//     mirror the Windows ProxyOverride list, with the full proxy-lease
//     discipline (per-service snapshots, foreign-proxy respect);
//   - PAC: the per-service Automatic Proxy Configuration URL;
//   - stale-core sweep via pgrep restricted to OUR directories.
//
// Autostart is handled by Wails' native AutostartManager (LaunchAgent).
package platform

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// cmdTimeout bounds every shell-out (issue #19: "shell-outs go through a
// small exec helper with timeout discipline"). networksetup answers in
// milliseconds; ten seconds only guards a wedged service list.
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

const networksetup = "/usr/sbin/networksetup"

// ---------------------------------------------------------------- system ----

// networkServices lists the configured network services, skipping disabled
// ones (marked with a leading asterisk).
func networkServices() ([]string, error) {
	out, err := runCmd(networksetup, "-listallnetworkservices")
	if err != nil {
		return nil, err
	}
	var svcs []string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.Contains(line, "asterisk") || strings.HasPrefix(line, "*") {
			continue
		}
		svcs = append(svcs, line)
	}
	return svcs, nil
}

func setSystemProxy(enabled bool, server, bypass string) error {
	if !toolExists(networksetup) {
		if !enabled {
			return nil
		}
		return errors.New("networksetup unavailable")
	}
	return leaseSetSystemProxy(&networksetupProxy{}, enabled, server, bypass)
}

func getSystemProxy() (SysProxyState, error) {
	if !toolExists(networksetup) {
		return SysProxyState{}, nil
	}
	return (&networksetupProxy{}).get()
}

func setPACAutoconfig(url string) error {
	if !toolExists(networksetup) {
		if url == "" {
			return nil
		}
		return errors.New("networksetup unavailable")
	}
	return (&networksetupProxy{}).pacSet(url)
}

func getPACAutoconfig() (string, error) {
	if !toolExists(networksetup) {
		return "", nil
	}
	return (&networksetupProxy{}).pacGet()
}

func recoverSystemProxy() error {
	if !toolExists(networksetup) {
		return nil
	}
	return leaseRecover(&networksetupProxy{})
}

func toolExists(path string) bool {
	_, err := exec.LookPath(path)
	return err == nil
}

// networksetupProxy is the per-service macOS backend.
type networksetupProxy struct{}

// serviceProxy is the parsed -getwebproxy output of one service.
type serviceProxy struct {
	name    string
	enabled bool
	server  string // host:port
	bypass  string
}

func (n *networksetupProxy) readService(name string) serviceProxy {
	sp := serviceProxy{name: name}
	out, err := runCmd(networksetup, "-getwebproxy", name)
	if err != nil {
		return sp
	}
	var host, port string
	for _, line := range strings.Split(out, "\n") {
		if v, ok := parseNWField(line, "Enabled"); ok {
			sp.enabled = strings.EqualFold(strings.TrimSpace(v), "yes")
		} else if v, ok := parseNWField(line, "Server"); ok {
			host = strings.TrimSpace(v)
		} else if v, ok := parseNWField(line, "Port"); ok {
			port = strings.TrimSpace(v)
		}
	}
	if host != "" {
		sp.server = host
		if port != "" {
			sp.server = host + ":" + port
		}
	}
	if out, err := runCmd(networksetup, "-getproxybypassdomains", name); err == nil {
		lines := strings.Split(strings.TrimSpace(out), "\n")
		if len(lines) == 1 && strings.TrimSpace(lines[0]) == "" {
			// networksetup prints an empty line when no bypass domains set.
			lines = nil
		}
		sp.bypass = strings.Join(lines, ",")
	}
	return sp
}

// parseNWField reads "Key: Value" lines from networksetup output.
func parseNWField(line, key string) (string, bool) {
	if !strings.HasPrefix(line, key+":") {
		return "", false
	}
	return strings.TrimPrefix(line, key+":"), true
}

func (n *networksetupProxy) get() (SysProxyState, error) {
	svcs, err := networkServices()
	if err != nil {
		return SysProxyState{}, err
	}
	if len(svcs) == 0 {
		return SysProxyState{}, nil
	}
	// Aggregate: the first service defines the visible state; a foreign
	// proxy on ANY service keeps restoreDecision conservative.
	st := SysProxyState{}
	for i, s := range svcs {
		sp := n.readService(s)
		if sp.enabled && sp.server != "" {
			if !st.Enabled {
				st = SysProxyState{Enabled: true, Server: sp.server, Bypass: sp.bypass}
			}
			if st.Server != sp.server {
				// Services disagree: treat the mismatch as "foreign" so a
				// restore never writes over a partially-foreign state.
				st.Server = "mixed:" + st.Server + "|" + sp.server
			}
			continue
		}
		if i == 0 && !sp.enabled {
			st = SysProxyState{Enabled: false, Server: sp.server, Bypass: sp.bypass}
		}
	}
	return st, nil
}

func (n *networksetupProxy) preState() (SysProxyState, []ServiceSnapshot) {
	svcs, err := networkServices()
	if err != nil {
		return SysProxyState{}, nil
	}
	var services []ServiceSnapshot
	var agg SysProxyState
	for _, s := range svcs {
		sp := n.readService(s)
		pac := n.servicePAC(s)
		services = append(services, ServiceSnapshot{
			Name: s, Enabled: sp.enabled, Server: sp.server, Bypass: sp.bypass, PAC: pac,
		})
		if sp.enabled && !agg.Enabled {
			agg = SysProxyState{Enabled: true, Server: sp.server, Bypass: sp.bypass}
		}
	}
	return agg, services
}

func (n *networksetupProxy) apply(server, bypass string) error {
	host, port, _ := splitHostPort(server)
	svcs, err := networkServices()
	if err != nil {
		return err
	}
	for _, s := range svcs {
		if _, err := runCmd(networksetup, "-setwebproxy", s, host, port); err != nil {
			return err
		}
		if _, err := runCmd(networksetup, "-setsecurewebproxy", s, host, port); err != nil {
			return err
		}
		var args []string
		args = append(args, "-setproxybypassdomains", s)
		for _, d := range strings.Split(bypass, ",") {
			if d = strings.TrimSpace(d); d != "" {
				args = append(args, d)
			}
		}
		if len(args) > 2 {
			if _, err := runCmd(networksetup, args...); err != nil {
				return err
			}
		}
	}
	return nil
}

func (n *networksetupProxy) clear() error {
	svcs, err := networkServices()
	if err != nil {
		return err
	}
	for _, s := range svcs {
		if _, err := runCmd(networksetup, "-setwebproxystate", s, "off"); err != nil {
			return err
		}
		if _, err := runCmd(networksetup, "-setsecurewebproxystate", s, "off"); err != nil {
			return err
		}
	}
	return nil
}

func (n *networksetupProxy) restore(snap *ProxySnapshot) error {
	svcs, err := networkServices()
	if err != nil {
		return err
	}
	for _, s := range svcs {
		prev := serviceSnapshotFor(snap, s)
		if prev == nil {
			continue // service appeared after the lease; leave it alone
		}
		// Foreign-taken service: only disable when it is OURS now.
		cur := n.readService(s)
		if cur.enabled && cur.server != "" && cur.server != snap.OurServer {
			continue
		}
		if prev.Enabled && prev.Server != "" {
			host, port, _ := splitHostPort(prev.Server)
			if _, err := runCmd(networksetup, "-setwebproxy", s, host, port); err != nil {
				return err
			}
			if _, err := runCmd(networksetup, "-setsecurewebproxy", s, host, port); err != nil {
				return err
			}
		} else {
			if _, err := runCmd(networksetup, "-setwebproxystate", s, "off"); err != nil {
				return err
			}
			if _, err := runCmd(networksetup, "-setsecurewebproxystate", s, "off"); err != nil {
				return err
			}
		}
	}
	return nil
}

func serviceSnapshotFor(snap *ProxySnapshot, name string) *ServiceSnapshot {
	for i := range snap.Services {
		if snap.Services[i].Name == name {
			return &snap.Services[i]
		}
	}
	return nil
}

func (n *networksetupProxy) servicePAC(s string) string {
	out, err := runCmd(networksetup, "-getautoproxyurl", s)
	if err != nil {
		return ""
	}
	url := ""
	enabled := false
	for _, line := range strings.Split(out, "\n") {
		if v, ok := parseNWField(line, "URL"); ok {
			url = strings.TrimSpace(v)
		} else if v, ok := parseNWField(line, "Enabled"); ok {
			enabled = strings.EqualFold(strings.TrimSpace(v), "yes")
		}
	}
	if !enabled {
		return ""
	}
	return url
}

func (n *networksetupProxy) pacGet() (string, error) {
	svcs, err := networkServices()
	if err != nil {
		return "", err
	}
	for _, s := range svcs {
		if url := n.servicePAC(s); url != "" {
			return url, nil
		}
	}
	return "", nil
}

func (n *networksetupProxy) pacSet(url string) error {
	svcs, err := networkServices()
	if err != nil {
		return err
	}
	for _, s := range svcs {
		if url != "" {
			if _, err := runCmd(networksetup, "-setautoproxyurl", s, url); err != nil {
				return err
			}
		} else if _, err := runCmd(networksetup, "-setautoproxystate", s, "off"); err != nil {
			return err
		}
	}
	return nil
}

// splitHostPort splits "127.0.0.1:7897"; errors yield empty parts.
func splitHostPort(server string) (string, string, error) {
	return net.SplitHostPort(server)
}

// ---------------------------------------------------------------- spawn -----

// prepareSpawn is a no-op on macOS: WKWebView children die with the app's
// orderly shutdown path; there is no job-object/PDEATHSIG equivalent to set.
func prepareSpawn(*exec.Cmd) {}

// killStaleCores sweeps orphaned mihomo processes launched from OUR
// directories before a fresh start — pgrep restricted to executables
// living under one of the given roots. Foreign mihomo installs are never
// touched.
func killStaleCores(roots ...string) int {
	pids, err := pgrepMihomo()
	if err != nil {
		return 0
	}
	killed := 0
	for _, pid := range pids {
		out, err := runCmd("ps", "-o", "comm=", "-p", strconv.Itoa(pid))
		if err != nil {
			continue
		}
		exe := strings.TrimSpace(out)
		if exe == "" || !underAnyRoot(exe, roots) {
			continue
		}
		if _, err := runCmd("kill", "-9", strconv.Itoa(pid)); err == nil {
			killed++
		}
	}
	return killed
}

func pgrepMihomo() ([]int, error) {
	out, err := runCmd("pgrep", "-x", "mihomo")
	if err != nil {
		// pgrep exits non-zero when nothing matches — not an error here.
		return nil, nil
	}
	var pids []int
	for _, line := range strings.Fields(out) {
		if pid, err := strconv.Atoi(line); err == nil {
			pids = append(pids, pid)
		}
	}
	return pids, nil
}

func underAnyRoot(exe string, roots []string) bool {
	for _, r := range roots {
		if r == "" {
			continue
		}
		if exe == r || strings.HasPrefix(exe, r+string(os.PathSeparator)) {
			return true
		}
	}
	return false
}

func isElevated() bool { return os.Geteuid() == 0 }

// assignKillOnCloseJob is the Windows job-object API; macOS has no direct
// equivalent (children die with the app's orderly shutdown), so this is a
// no-op.
func assignKillOnCloseJob(p *os.Process) (func(), error) {
	return func() {}, nil
}
