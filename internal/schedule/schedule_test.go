package schedule

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/neurorift/neurorift/internal/bus"
	"github.com/neurorift/neurorift/internal/settings"
)

func testRunner(set *settings.Manager, onProfile func(context.Context, string) error, onMode func(context.Context, string) error) *Runner {
	r := NewRunner(set, onProfile, onMode, nil)
	return r
}

func fixedSettings(t *testing.T, rules []settings.ScheduleRule) *settings.Manager {
	t.Helper()
	dir := t.TempDir()
	m := settings.NewManager(dir+"/settings.json", bus.New(slog.Default()), slog.Default())
	_, _ = m.Replace(settings.Settings{Schedule: rules})
	return m
}

func TestWindowSignature_NonWrapping(t *testing.T) {
	now := time.Date(2026, 12, 22, 19, 0, 0, 0, time.Local) // Tuesday (2)
	wins := []settings.ScheduleWindow{{Days: []int{2}, From: "18:00", To: "23:59"}}
	sig, ok := currentWindowSignature(now, wins)
	if !ok {
		t.Fatal("expected in-window at 19:00 for 18:00-23:59")
	}
	if sig == "" {
		t.Fatal("empty signature")
	}
	// Outside the window.
	early := time.Date(2026, 12, 22, 17, 59, 0, 0, time.Local)
	if _, ok := currentWindowSignature(early, wins); ok {
		t.Fatal("17:59 must be out of the 18:00-23:59 window")
	}
	// Wrong day.
	mon := time.Date(2026, 12, 21, 19, 0, 0, 0, time.Local) // Monday
	if _, ok := currentWindowSignature(mon, wins); ok {
		t.Fatal("Monday must not match a Tuesday-only window")
	}
}

func TestWindowSignature_Wrapping(t *testing.T) {
	wins := []settings.ScheduleWindow{{Days: []int{1}, From: "22:00", To: "02:00"}}
	// 23:00 on the start day (Monday).
	mon23 := time.Date(2026, 12, 21, 23, 0, 0, 0, time.Local)
	sigA, okA := currentWindowSignature(mon23, wins)
	if !okA {
		t.Fatal("23:00 must be inside the 22:00-02:00 wrap window")
	}
	// 01:00 next morning (Tuesday) — same window, started Monday.
	tue01 := time.Date(2026, 12, 22, 1, 0, 0, 0, time.Local)
	sigB, okB := currentWindowSignature(tue01, wins)
	if !okB {
		t.Fatal("01:00 must be inside the wrapping window")
	}
	if sigA != sigB {
		t.Fatalf("both parts must share ONE window signature (single edge-trigger): %s vs %s", sigA, sigB)
	}
}

func TestEvaluate_EdgeTriggeredOncePerWindow(t *testing.T) {
	fired := 0
	r := testRunner(fixedSettings(t, []settings.ScheduleRule{
		{ID: "r1", Name: "nightly", Enabled: true, Action: "set-mode", Mode: "global",
			Windows: []settings.ScheduleWindow{{Days: []int{0, 1, 2, 3, 4, 5, 6}, From: "00:00", To: "23:59"}}},
	}), nil, func(context.Context, string) error { fired++; return nil })
	// Same clock every evaluate: the action must fire EXACTLY ONCE.
	r.now = func() time.Time { return time.Date(2026, 12, 22, 12, 0, 0, 0, time.Local) }
	r.evaluate(context.Background())
	r.evaluate(context.Background())
	r.evaluate(context.Background())
	if fired != 1 {
		t.Fatalf("edge semantics violated: fired %d times, want 1", fired)
	}
}

func TestEvaluate_ModeAndProfileActions(t *testing.T) {
	var modes, profiles []string
	set := fixedSettings(t, []settings.ScheduleRule{
		{ID: "m", Enabled: true, Action: "set-mode", Mode: "direct",
			Windows: []settings.ScheduleWindow{{Days: []int{1}, From: "00:00", To: "23:59"}}},
		{ID: "p", Enabled: true, Action: "switch-profile", ProfileID: "abc",
			Windows: []settings.ScheduleWindow{{Days: []int{1}, From: "00:00", To: "23:59"}}},
	})
	r := testRunner(set, func(_ context.Context, id string) error { profiles = append(profiles, id); return nil },
		func(_ context.Context, mode string) error { modes = append(modes, mode); return nil })
	r.now = func() time.Time { return time.Date(2026, 12, 21, 10, 0, 0, 0, time.Local) } // Monday
	r.evaluate(context.Background())
	if len(modes) != 1 || modes[0] != "direct" {
		t.Fatalf("mode action: %v", modes)
	}
	if len(profiles) != 1 || profiles[0] != "abc" {
		t.Fatalf("profile action: %v", profiles)
	}
}

func TestEvaluate_RetriesFailedAction(t *testing.T) {
	attempts := 0
	set := fixedSettings(t, []settings.ScheduleRule{
		{ID: "m", Enabled: true, Action: "set-mode", Mode: "rule",
			Windows: []settings.ScheduleWindow{{Days: []int{2}, From: "00:00", To: "23:59"}}},
	})
	r := testRunner(set, nil, func(context.Context, string) error {
		attempts++
		if attempts < 3 {
			return errors.New("engine down")
		}
		return nil
	})
	r.now = func() time.Time { return time.Date(2026, 12, 22, 9, 0, 0, 0, time.Local) } // Tuesday
	r.evaluate(context.Background())
	r.evaluate(context.Background())
	r.evaluate(context.Background())
	r.evaluate(context.Background())
	if attempts != 3 {
		t.Fatalf("retry semantics: attempts=%d want 3 (stop after success)", attempts)
	}
}

func TestEvaluate_DisabledAndStaleRulesSkipped(t *testing.T) {
	fired := 0
	set := fixedSettings(t, []settings.ScheduleRule{
		{ID: "off", Enabled: false, Action: "set-mode", Mode: "rule",
			Windows: []settings.ScheduleWindow{{Days: []int{1}, From: "00:00", To: "23:59"}}},
	})
	r := testRunner(set, nil, func(context.Context, string) error { fired++; return nil })
	r.now = func() time.Time { return time.Date(2026, 12, 21, 10, 0, 0, 0, time.Local) }
	r.evaluate(context.Background())
	if fired != 0 {
		t.Fatal("disabled rule must never fire")
	}
}
