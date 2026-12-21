package engine

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/neurorift/neurorift/internal/platform"
)

// Runner supervises the mihomo process.
//
// DESIGN: Supervisor pattern.
//   - Start launches `mihomo -d <coreDir> -f <config>` and pipes stdout to
//     an event callback (core console lines carry startup errors, which the
//     Manager surfaces in the UI).
//   - Unexpected exits trigger a restart with exponential backoff
//     (1s, 2s, 4s ... capped at 30s). More than 5 restarts within 2 minutes
//     trip the crash-loop guard: the runner gives up and reports via the
//     console line "[neurorift] crash-loop guard engaged".
//   - A DETERMINISTIC config parse failure never restarts: the config on
//     disk is identical every attempt. Instead the onConfigFatal hook lets
//     the Manager fall back to the safe-mode config (owner order
//     2026-12-21); without the hook the runner gives up immediately.
//   - Stop performs a graceful attempt (SIGTERM) then a hard kill after
//     3 seconds. Stop is idempotent and waits for the process to be reaped.
type Runner struct {
	logLine       func(line string)
	onCrashLoop   func(string) // optional; fires when the guard trips (#36)
	onConfigFatal func(string) // optional; fires on deterministic parse errors (safe mode)

	mu       sync.Mutex
	cmd      *exec.Cmd
	done     chan struct{} // closed when the process has exited
	running  bool
	stopping bool
	starts   []time.Time
	// recent is a small ring of the last console lines, used by the
	// deterministic-failure guard below.
	recent []string
	// restarting marks the window between an unexpected exit and the
	// supervised relaunch (backoff sleep). The health wait uses it to tell
	// "died, restart pending" (keep waiting — owner order 2026-12-17:
	// the engine must start in any situation) from "gave up" (fail fast).
	restarting bool
	// gaveUp marks the crash-loop guard having tripped; cleared by Stop()
	// so an explicit later Start gets a clean slate.
	gaveUp bool
	// jobRelease drops the kill-on-close job object handle once the process
	// has exited (user report 2026-11: orphaned cores after hard app kills).
	jobRelease func()
	// restart keeps the launch arguments so backoff restarts can reuse them.
	restart struct {
		binary, coreDir, configPath string
	}
	restartEnv []string
}

// NewRunner creates a runner; logLine receives core console output.
func NewRunner(logLine func(string)) *Runner {
	if logLine == nil {
		logLine = func(string) {}
	}
	return &Runner{logLine: logLine}
}

// OnCrashLoop registers the callback fired when the crash-loop guard engages
// (issue #36: the Manager turns this into the core:crashloop bus event so
// the problem-reporting pipeline can file an issue).
func (r *Runner) OnCrashLoop(f func(string)) { r.onCrashLoop = f }

// OnConfigFatal registers the callback fired when the core exits with a
// deterministic config parse error. The Manager uses it to write the
// settings-only safe-mode config and relaunch (owner order 2026-12-21:
// "the engine must come up in any situation"). When unset, the runner
// gives up immediately instead of crash-looping.
func (r *Runner) OnConfigFatal(f func(string)) { r.onConfigFatal = f }

// Running reports whether a supervised process is alive.
func (r *Runner) Running() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.running
}

// Restarting reports whether a supervised relaunch is pending (the backoff
// window after an unexpected exit, before the crash-loop guard gives up).
func (r *Runner) Restarting() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.restarting
}

// GaveUp reports whether the crash-loop guard has tripped (manual action
// required).
func (r *Runner) GaveUp() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.gaveUp
}

// Start launches the core binary. It returns after the process is spawned;
// health checking is the Manager's job. A previously supervised process is
// stopped first. extraEnv entries are appended to the child environment
// (e.g. SAFE_PATHS, which whitelists our provider directory outside the
// core home).
func (r *Runner) Start(binary, coreDir, configPath string, extraEnv ...string) error {
	r.Stop()

	if err := r.recordStart(); err != nil {
		return err
	}

	cmd := exec.Command(binary, "-d", coreDir, "-f", configPath)
	// Issue #38: the core is a console-subsystem binary — without this
	// flag Windows opens a visible CMD window for its whole lifetime.
	platform.HideWindow(cmd)
	// Issue #19/#135: Linux children get PDEATHSIG — the kernel takes
	// the core with us whatever happens to THIS process.
	platform.PrepareSpawn(cmd)
	cmd.Env = append(os.Environ(), extraEnv...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("pipe: %w", err)
	}
	cmd.Stderr = cmd.Stdout // merge stderr into the same pipe

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start core: %w", err)
	}

	// Kill-on-close job object: whatever happens to THIS process (crash,
	// Task-Manager kill, os.Exit), the kernel takes the core with it.
	jobRelease, jerr := platform.AttachKillOnCloseJob(cmd.Process)
	if jerr != nil {
		// Benign: e.g. the child already exited. Supervision
		// continues; only the hard-kill guarantee is lost.
		jobRelease = nil
	}

	done := make(chan struct{})
	r.mu.Lock()
	r.cmd = cmd
	r.done = done
	r.running = true
	r.stopping = false
	r.recent = nil // fresh process, fresh console lines
	r.jobRelease = jobRelease
	r.restart.binary, r.restart.coreDir, r.restart.configPath = binary, coreDir, configPath
	r.restartEnv = extraEnv
	r.mu.Unlock()

	// Console pump: forwards core output to the UI and the app log.
	go func() {
		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 0, 64*1024), 256*1024)
		for sc.Scan() {
			line := sc.Text()
			r.mu.Lock()
			r.recent = append(r.recent, line)
			if len(r.recent) > 8 {
				r.recent = r.recent[len(r.recent)-8:]
			}
			r.mu.Unlock()
			r.logLine(line)
		}
	}()

	// Waiter: records exit, then either idles (intentional stop) or
	// schedules a supervised restart with backoff.
	go func() {
		waitErr := cmd.Wait()
		r.mu.Lock()
		r.running = false
		wasStopping := r.stopping
		restartArgs := r.restart
		restartEnv := r.restartEnv
		r.mu.Unlock()
		close(done)

		if wasStopping {
			return
		}
		// Deterministic-failure guard (user report 2026-12-21): a
		// config PARSE error cannot heal by restarting — the config
		// on disk is identical every attempt, so the old 4s/8s/16s
		// crash-loop just burns CPU and spams the log. Two escapes:
		// (1) with onConfigFatal the Manager writes the safe-mode
		// config and relaunches (owner order 2026-12-21: the engine
		// must come up in any situation); (2) without the hook the
		// runner gives up at once with an actionable message.
		if waitErr != nil && parseConfigFatal(r.recentLines()) {
			if fatal := r.onConfigFatal; fatal != nil {
				r.logLine("[neurorift] core rejected the config (parse error) — falling back to the safe-mode config")
				go fatal(strings.Join(r.recentLines(), " | "))
				return
			}
			r.mu.Lock()
			r.gaveUp = true
			r.mu.Unlock()
			r.logLine("[neurorift] core config error is deterministic — not restarting. " +
				"Check the log above for the failing line; Settings → Full reset restores defaults.")
			if r.onCrashLoop != nil {
				go r.onCrashLoop(fmt.Sprintf("mihomo core rejected the config (deterministic parse error); last exit: %v", waitErr))
			}
			return
		}
		backoff, starts, giveUp := r.crashBackoff()
		if giveUp {
			detail := fmt.Sprintf("mihomo core crash-loop guard engaged: %d starts within 2 minutes; last exit: %v", starts, waitErr)
			r.logLine(fmt.Sprintf("[neurorift] core exited (%v); crash-loop guard engaged — manual restart required", waitErr))
			r.mu.Lock()
			r.gaveUp = true
			r.mu.Unlock()
			if r.onCrashLoop != nil {
				go r.onCrashLoop(detail)
			}
			return
		}
		r.logLine(fmt.Sprintf("[neurorift] core exited unexpectedly (%v); restarting in %s", waitErr, backoff))
		r.mu.Lock()
		r.restarting = true
		r.mu.Unlock()
		time.Sleep(backoff)
		r.mu.Lock()
		stillStopping := r.stopping
		r.restarting = false
		r.mu.Unlock()
		if stillStopping {
			return
		}
		if err := r.Start(restartArgs.binary, restartArgs.coreDir, restartArgs.configPath, restartEnv...); err != nil {
			r.logLine(fmt.Sprintf("[neurorift] restart failed: %v", err))
		}
	}()
	return nil
}

// Stop terminates the supervised process (idempotent) and waits for exit.
//
// Windows fast path (user report 2026-11): Go cannot deliver SIGTERM to a
// Windows process — the "graceful" attempt was a silent no-op that burned
// 3+ seconds on EVERY stop (app exit, profile apply, core update), making
// the app feel unstable and slow to quit. On Windows the process is
// terminated immediately; the kernel tears down the TUN device when the
// process handles close.
func (r *Runner) Stop() {
	r.mu.Lock()
	cmd, done, running, release := r.cmd, r.done, r.running, r.jobRelease
	r.stopping = true
	r.restarting = false
	r.gaveUp = false
	r.cmd, r.done, r.jobRelease = nil, nil, nil
	r.mu.Unlock()

	if cmd == nil || cmd.Process == nil {
		if release != nil {
			release()
		}
		return
	}

	if runtime.GOOS == "windows" {
		_ = cmd.Process.Kill()
	} else {
		_ = cmd.Process.Signal(syscall.SIGTERM)
	}

	if running && done != nil {
		grace := 3 * time.Second
		if runtime.GOOS == "windows" {
			grace = 2 * time.Second
		}
		select {
		case <-done:
			if release != nil {
				release()
			}
			return
		case <-time.After(grace):
			_ = cmd.Process.Kill()
		}
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			// Process refuses to die; nothing more we can do.
		}
	}
	if release != nil {
		release()
	}
}

// recordStart enforces the crash-loop guard (max 5 starts / 2 minutes).
func (r *Runner) recordStart() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now()
	kept := r.starts[:0]
	for _, t := range r.starts {
		if now.Sub(t) < 2*time.Minute {
			kept = append(kept, t)
		}
	}
	kept = append(kept, now)
	r.starts = kept
	if len(kept) > 5 {
		return fmt.Errorf("crash loop detected (%d starts within 2 minutes)", len(kept))
	}
	return nil
}

// crashBackoff computes the next restart delay, the recent start count and
// whether to give up.
func (r *Runner) crashBackoff() (time.Duration, int, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := len(r.starts)
	if n > 5 {
		return 0, n, true
	}
	d := time.Second << time.Duration(min(n, 5))
	if d > 30*time.Second {
		d = 30 * time.Second
	}
	return d, n, false
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// recentLines snapshots the console ring.
func (r *Runner) recentLines() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.recent...)
}

// parseConfigFatal reports whether the recent console lines contain a
// deterministic config parse failure. mihomo logs e.g.:
//
//	level=fatal msg="Parse config error: proxy 1: ... is not a slice"
func parseConfigFatal(lines []string) bool {
	for _, l := range lines {
		if strings.Contains(l, "Parse config error") {
			return true
		}
	}
	return false
}
