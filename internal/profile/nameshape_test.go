package profile

import (
        "context"
        "io"
        "log/slog"
        "path/filepath"
        "strings"
        "testing"

        "github.com/neurorift/neurorift/internal/bus"
        "github.com/neurorift/neurorift/internal/settings"
)

// TestSetNameShape (issue #213): validation and persistence of the
// per-subscription node-name shaping — a pattern that does not compile is
// rejected before it can reach the core, fields are trimmed, a pattern
// without target is legal, clearing works, unknown ids fail.
func TestSetNameShape(t *testing.T) {
        dir := t.TempDir()
        log := slog.New(slog.NewTextHandler(io.Discard, nil))
        b := bus.New(log)
        set := settings.NewManager(filepath.Join(dir, "settings.json"), b, log)
        m := NewManager(filepath.Join(dir, "profiles.json"), filepath.Join(dir, "providers"), filepath.Join(dir, "clash"), b, set, log)

        p, err := m.AddFromText(context.Background(),
                "ss://YWVzLTI1Ni1nY206cHc@192.0.2.10:443#node-a", "Sub")
        if err != nil {
                t.Fatalf("add profile: %v", err)
        }

        if _, err := m.SetNameShape(p.ID, " [A] ", " v6", "HK-\\d+", "HK"); err != nil {
                t.Fatalf("valid shape rejected: %v", err)
        }
        got, _ := m.Get(p.ID)
        if got.NamePrefix != "[A]" || got.NameSuffix != "v6" || got.NamePattern != "HK-\\d+" || got.NameTarget != "HK" {
                t.Fatalf("shape not stored trimmed: %+v", got)
        }

        if _, err := m.SetNameShape(p.ID, "", "", "([a", ""); err == nil {
                t.Fatal("non-compiling regex must be rejected")
        }
        if _, err := m.SetNameShape(p.ID, strings.Repeat("x", 65), "", "", ""); err == nil {
                t.Fatal("over-long prefix must be rejected")
        }

        // A pattern with an empty target is legal (deletes the matched text).
        if _, err := m.SetNameShape(p.ID, "", "", "junk-", ""); err != nil {
                t.Fatalf("pattern without target must be legal: %v", err)
        }
        got, _ = m.Get(p.ID)
        if got.NamePattern != "junk-" || got.NameTarget != "" {
                t.Fatalf("pattern/target not stored: %+v", got)
        }

        // Clearing everything resets every field; a stray target without a
        // pattern is dropped.
        if _, err := m.SetNameShape(p.ID, "", "", "", "stray"); err != nil {
                t.Fatalf("clear rejected: %v", err)
        }
        got, _ = m.Get(p.ID)
        if got.NamePrefix != "" || got.NameSuffix != "" || got.NamePattern != "" || got.NameTarget != "" {
                t.Fatalf("shape not cleared: %+v", got)
        }

        if _, err := m.SetNameShape("no-such-id", "a", "", "", ""); err == nil {
                t.Fatal("unknown id must fail")
        }
}
