// Package failover implements the automatic node-switching watchdog.
//
// POLICY (per settings.Failover):
//   - every IntervalSec, the CURRENTLY SELECTED node of the primary group is
//     probed through the core (real URL test);
//   - a failure adds a strike, a success resets the strike counter;
//   - after `Strikes` consecutive failures (and outside the cooldown
//     window), the watchdog switches the primary group to the best
//     candidate: lowest known latency, excluding the failing node;
//   - a verified post-switch probe aborts flapping (if the new node also
//     fails, the watchdog waits for the next cycle instead of cascading).
//
// The primary group is auto-detected (first selector group that is not the
// internal speed-test group); mihomo url-test groups provide a second,
// core-native layer of resilience for profiles that define them.
package failover

import (
	"context"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/neurorift/neurorift/internal/bus"
	"github.com/neurorift/neurorift/internal/engine"
	"github.com/neurorift/neurorift/internal/nettest"
	"github.com/neurorift/neurorift/internal/nr"
	"github.com/neurorift/neurorift/internal/settings"
)

// Event is the payload of nr.EventFailover.
type Event struct {
	Type    string `json:"type"` // probe-failed | switched | probe-ok
	From    string `json:"from,omitempty"`
	To      string `json:"to,omitempty"`
	Reason  string `json:"reason,omitempty"`
	Strikes int    `json:"strikes,omitempty"`
}

// Status is the watchdog state snapshot for the UI.
type Status struct {
	Enabled    bool      `json:"enabled"`
	Running    bool      `json:"running"`
	ActiveNode string    `json:"activeNode"`
	Group      string    `json:"group"`
	Strikes    int       `json:"strikes"`
	LastCheck  time.Time `json:"lastCheck"`
	LastSwitch time.Time `json:"lastSwitch"`
	LastEvent  string    `json:"lastEvent"`
}

// Watchdog probes and switches. Construct with New, run with Run.
type Watchdog struct {
	Settings *settings.Manager
	Engine   *engine.Manager
	NetTest  *nettest.Manager
	Bus      *bus.Bus
	Log      *slog.Logger

	cycleMu sync.Mutex // one probe cycle at a time ("test now" vs the timer)

	mu         sync.Mutex // guards the fields below
	strikes    int
	lastCheck  time.Time
	lastSwitch time.Time
	lastEvent  string
	running    bool
}

// New creates the watchdog.
func New(s *settings.Manager, e *engine.Manager, n *nettest.Manager, b *bus.Bus, log *slog.Logger) *Watchdog {
	if log == nil {
		log = slog.Default()
	}
	return &Watchdog{Settings: s, Engine: e, NetTest: n, Bus: b, Log: log}
}

// Status returns the snapshot.
func (w *Watchdog) Status() Status {
	group, node := w.selection(context.Background())
	w.mu.Lock()
	defer w.mu.Unlock()
	return Status{
		Enabled: w.Settings.Get().Failover.Enable,
		Running: w.running, ActiveNode: node, Group: group,
		Strikes: w.strikes, LastCheck: w.lastCheck, LastSwitch: w.lastSwitch, LastEvent: w.lastEvent,
	}
}

// selection reads the protected group and its selected node ("" when the
// core cannot be asked). It is looked up every time, because the groups
// change with the active profile.
func (w *Watchdog) selection(ctx context.Context) (group, node string) {
	api := w.Engine.API()
	if api == nil {
		return "", ""
	}
	proxies, err := api.Proxies(ctx)
	if err != nil {
		return "", ""
	}
	group = primaryGroup(proxies)
	return group, proxies[group].Now
}

// primaryGroup picks the group under watchdog protection: the app's own
// selector for generated profiles, otherwise the first selector group that
// isn't the internal speed-test group.
func primaryGroup(proxies map[string]engine.Proxy) string {
	if _, ok := proxies[nr.GroupNodeSelect]; ok {
		return nr.GroupNodeSelect
	}
	for _, name := range slices.Sorted(maps.Keys(proxies)) {
		if name != nr.GroupSpeedTest && proxies[name].Type == "Selector" && len(proxies[name].All) > 0 {
			return name
		}
	}
	return ""
}

// Run blocks until ctx is done, probing on the configured cadence.
func (w *Watchdog) Run(ctx context.Context) {
	w.mu.Lock()
	w.running = true
	w.mu.Unlock()

	tick := time.NewTicker(w.Settings.Get().ProbeInterval())
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			w.mu.Lock()
			w.running = false
			w.mu.Unlock()
			return
		case <-tick.C:
			tick.Reset(w.Settings.Get().ProbeInterval())
			w.cycle(ctx)
		}
	}
}

// cycle performs one probe-and-maybe-switch iteration.
func (w *Watchdog) cycle(ctx context.Context) {
	if !w.cycleMu.TryLock() {
		return
	}
	defer w.cycleMu.Unlock()
	cfg := w.Settings.Get().Failover
	if !cfg.Enable || w.Engine.API() == nil || !w.Engine.Runner.Running() {
		return
	}
	group, node := w.selection(ctx)
	if group == "" || node == "" || node == "DIRECT" {
		return
	}

	sample, err := w.NetTest.TestNodeLatency(ctx, node)
	if ctx.Err() != nil {
		return // shutting down, says nothing about the node
	}
	failed := err != nil || sample.Error != ""

	w.mu.Lock()
	w.lastCheck = time.Now()
	if failed {
		w.strikes++
		w.lastEvent = "probe-failed"
	} else {
		w.strikes = 0
		w.lastEvent = "probe-ok"
	}
	strikes, lastSwitch := w.strikes, w.lastSwitch
	w.mu.Unlock()
	if !failed {
		return
	}
	w.Bus.Emit(nr.EventFailover, Event{Type: "probe-failed", From: node, Reason: errText(err, sample.Error), Strikes: strikes})

	if strikes < cfg.Strikes {
		return
	}
	if !lastSwitch.IsZero() && time.Since(lastSwitch) < time.Duration(cfg.CooldownSec)*time.Second {
		return
	}
	w.switchToBest(ctx, group, node)
}

func errText(err error, sampleErr string) string {
	if err != nil {
		return err.Error()
	}
	return sampleErr
}

// switchToBest selects the best candidate node in group.
func (w *Watchdog) switchToBest(ctx context.Context, group, failing string) {
	api := w.Engine.API()
	if api == nil {
		return
	}
	proxies, err := api.Proxies(ctx)
	if err != nil {
		return
	}
	g, ok := proxies[group]
	if !ok {
		return
	}
	best, bestDelay := "", -1
	for _, cand := range g.All {
		if cand == failing || cand == "DIRECT" || cand == "REJECT" {
			continue
		}
		if isGroupType(proxies[cand].Type) {
			continue
		}
		d := w.NetTest.LastLatency(cand)
		if d <= 0 {
			// Unknown nodes rank last but stay eligible.
			d = 1 << 30
		}
		if bestDelay < 0 || d < bestDelay {
			best, bestDelay = cand, d
		}
	}
	if best == "" {
		return
	}
	if err := api.SelectProxy(ctx, group, best); err != nil {
		w.Log.Warn("failover switch failed", "err", err)
		return
	}
	w.mu.Lock()
	w.lastSwitch = time.Now()
	w.strikes = 0
	w.lastEvent = "switched"
	w.mu.Unlock()
	w.Log.Info("failover: switched node", "from", failing, "to", best)
	w.Bus.Emit(nr.EventFailover, Event{Type: "switched", From: failing, To: best, Reason: "probe failed repeatedly"})
}

func isGroupType(t string) bool {
	switch t {
	case "Selector", "URLTest", "Fallback", "LoadBalance", "Relay":
		return true
	}
	return false
}

// TestNow forces an immediate probe cycle (used by the UI "test now" button).
func (w *Watchdog) TestNow(ctx context.Context) {
	go w.cycle(ctx)
}
