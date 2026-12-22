package engine

import (
	"bytes"
	"errors"
	"strings"
	"sync"
	"time"
)

// Crash-loop policy shared by the local Runner and the serviceHost.
const (
	crashWindow = 2 * time.Minute
	maxCrashes  = 5  // the next crash inside the window trips the guard
	maxBackoff  = 30 // in backoff units (seconds in production)
)

// errStopped reports that Stop or a newer Start replaced this session.
var errStopped = errors.New("core supervision stopped")

// crashGuard counts unexpected exits. User-initiated restarts never count.
// Callers provide the locking.
type crashGuard struct {
	unit  time.Duration // backoff unit; 0 = one second (tests shorten it)
	times []time.Time
}

func (g *crashGuard) reset() { g.times = nil }

// record notes one crash and returns the delay before the next relaunch, the
// recent crash count and whether to give up.
func (g *crashGuard) record(now time.Time) (time.Duration, int, bool) {
	kept := g.times[:0]
	for _, t := range g.times {
		if now.Sub(t) < crashWindow {
			kept = append(kept, t)
		}
	}
	g.times = append(kept, now)
	n := len(g.times)
	if n > maxCrashes {
		return 0, n, true
	}
	unit := g.unit
	if unit == 0 {
		unit = time.Second
	}
	return min(unit<<n, maxBackoff*unit), n, false
}

// consoleWriter splits the core's output into lines and remembers the last
// few. exec.Cmd copies into it and Wait returns only after that copy ended,
// so the last words of a dying core are never lost.
type consoleWriter struct {
	onLine func(string)

	mu   sync.Mutex
	part []byte
	last []string
}

const (
	consoleTail    = 8
	consoleMaxLine = 256 << 10
)

func (w *consoleWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	w.part = append(w.part, p...)
	var lines []string
	for {
		i := bytes.IndexByte(w.part, '\n')
		if i < 0 {
			break
		}
		lines = append(lines, strings.TrimSuffix(string(w.part[:i]), "\r"))
		w.part = w.part[i+1:]
	}
	if len(w.part) > consoleMaxLine {
		lines = append(lines, string(w.part))
		w.part = nil
	}
	w.remember(lines)
	w.mu.Unlock()
	for _, l := range lines {
		w.onLine(l)
	}
	return len(p), nil
}

// flush delivers a final line that had no newline.
func (w *consoleWriter) flush() {
	w.mu.Lock()
	line := string(w.part)
	w.part = nil
	if line != "" {
		w.remember([]string{line})
	}
	w.mu.Unlock()
	if line != "" {
		w.onLine(line)
	}
}

func (w *consoleWriter) remember(lines []string) {
	w.last = append(w.last, lines...)
	if len(w.last) > consoleTail {
		w.last = append([]string(nil), w.last[len(w.last)-consoleTail:]...)
	}
}

func (w *consoleWriter) tail() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]string(nil), w.last...)
}
