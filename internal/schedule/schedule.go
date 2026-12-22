// Package schedule implements the time-window action layer (#119).
//
// mihomo has NO time-shaped rule type (verified against the v1.19.3x rule
// set: DOMAIN/IP/PORT/PROCESS/NETWORK/LOGIC — nothing time-based), so
// "proxy through the cheap node after 18:00" is not expressible in the
// core. The GUI client already owns re-generation and hot-apply, so it owns
// time: this runner evaluates the user's schedule windows against the local
// clock and applies each rule's action ONCE per window start (edge
// semantics — not a continuous re-apply loop).
package schedule

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/neurorift/neurorift/internal/settings"
)

// Runner evaluates the schedule layer. All callbacks are optional; a nil
// callback logs and skips. Safe for concurrent use.
type Runner struct {
	settings  *settings.Manager
	onProfile func(ctx context.Context, id string) error
	onMode    func(ctx context.Context, mode string) error
	log       *slog.Logger
	now       func() time.Time

	mu       sync.Mutex
	lastDone map[string]string // ruleID -> window-start signature already applied
}

// NewRunner wires the schedule runner to the user's action callbacks.
func NewRunner(
	set *settings.Manager,
	onProfile func(ctx context.Context, id string) error,
	onMode func(ctx context.Context, mode string) error,
	log *slog.Logger,
) *Runner {
	if log == nil {
		log = slog.Default()
	}
	return &Runner{
		settings:  set,
		onProfile: onProfile,
		onMode:    onMode,
		log:       log,
		now:       time.Now,
		lastDone:  map[string]string{},
	}
}

// Run evaluates every 20 seconds until ctx is cancelled. The interval is
// far below the one-minute window granularity, so the worst-case entry
// delay is ~20s.
func (r *Runner) Run(ctx context.Context) {
	r.evaluate(ctx)
	t := time.NewTicker(20 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			r.evaluate(ctx)
		}
	}
}

// evaluate applies every rule whose window is ACTIVE and whose window start
// has not been applied yet.
func (r *Runner) evaluate(ctx context.Context) {
	s := r.settings.Get()
	active := map[string]string{}
	for _, rule := range s.Schedule {
		if !rule.Enabled {
			continue
		}
		sig, inWindow := currentWindowSignature(r.now(), rule.Windows)
		if !inWindow {
			continue
		}
		active[rule.ID] = sig
		r.mu.Lock()
		done := r.lastDone[rule.ID]
		r.mu.Unlock()
		if done == sig {
			continue // already applied at this window's start
		}
		if err := r.apply(ctx, rule); err != nil {
			// Do NOT record the signature: the next tick retries (e.g.
			// engine still booting when the window opened).
			r.log.Warn("schedule: action failed", "rule", rule.Name, "err", err)
			continue
		}
		r.mu.Lock()
		r.lastDone[rule.ID] = sig
		r.mu.Unlock()
		r.log.Info("schedule: applied", "rule", rule.Name, "action", rule.Action)
	}
	// Prune entries for windows that are over, so re-entry re-triggers.
	r.mu.Lock()
	for id := range r.lastDone {
		if _, still := active[id]; !still {
			delete(r.lastDone, id)
		}
	}
	r.mu.Unlock()
}

func (r *Runner) apply(ctx context.Context, rule settings.ScheduleRule) error {
	switch rule.Action {
	case "switch-profile":
		if r.onProfile == nil {
			return fmt.Errorf("profile switching unavailable")
		}
		return r.onProfile(ctx, rule.ProfileID)
	case "set-mode":
		if r.onMode == nil {
			return fmt.Errorf("mode switching unavailable")
		}
		return r.onMode(ctx, rule.Mode)
	default:
		return fmt.Errorf("unknown action %q", rule.Action)
	}
}

// currentWindowSignature returns the identity of the window that is active
// right now (window start as a comparable string), or inWindow=false when
// no window covers `now`. A wrapping window (To < From) starting on day D
// also covers the early hours of day D+1 — attributed to D's start.
func currentWindowSignature(now time.Time, windows []settings.ScheduleWindow) (string, bool) {
	local := now.Local()
	weekday := int(local.Weekday())
	today := local.Format("2006-01-02")
	yesterday := local.AddDate(0, 0, -1).Format("2006-01-02")
	t := local.Format("15:04")
	for i, w := range windows {
		if w.To > w.From {
			// Non-wrapping: From..To within one day.
			if dayIn(w.Days, weekday) && t >= w.From && t < w.To {
				return windowSig(i, today, w.From), true
			}
			continue
		}
		if w.To < w.From {
			// Wrapping (e.g. 22:00 → 02:00): late evening of the start day
			// plus the early hours of the next day.
			if dayIn(w.Days, weekday) && t >= w.From {
				return windowSig(i, today, w.From), true
			}
			if dayIn(w.Days, (weekday+6)%7) && t < w.To {
				return windowSig(i, yesterday, w.From), true
			}
		}
	}
	return "", false
}

func dayIn(days []int, d int) bool {
	for _, x := range days {
		if x == d {
			return true
		}
	}
	return false
}

func windowSig(i int, date, from string) string {
	return fmt.Sprintf("%d|%s|%s", i, date, from)
}
