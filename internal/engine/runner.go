package engine

import (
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
//   - Start launches `mihomo -d <coreDir> -f <config>` and forwards its
//     console output line by line (startup errors surface in the UI).
//   - Every Start creates a runSession. Stop, or a newer Start, closes it:
//     the supervising goroutine of an old session can never touch the
//     process of a newer one.
//   - Unexpected exits trigger a restart with exponential backoff
//     (2s, 4s, 8s ... capped at 30s). More than 5 crashes within 2 minutes
//     trip the crash-loop guard: the runner gives up and calls onCrashLoop.
//     Only crashes count, never user-initiated restarts.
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

	mu   sync.Mutex
	sess *runSession // nil when stopped
	proc *coreProc   // nil while no process is alive
	// restarting marks the window between an unexpected exit and the
	// supervised relaunch (backoff sleep). The health wait uses it to tell
	// "died, restart pending" (keep waiting — owner order 2026-12-17:
	// the engine must start in any situation) from "gave up" (fail fast).
	restarting bool
	// gaveUp marks the crash-loop guard having tripped; cleared by Stop()
	// so an explicit later Start gets a clean slate.
	gaveUp bool
	guard  crashGuard
}

// runSession is one Start..Stop span; stop is closed when it ends.
type runSession struct {
	binary, coreDir, configPath string
	env                         []string
	stop                        chan struct{}
}

// coreProc is one spawned core process.
type coreProc struct {
	cmd     *exec.Cmd
	out     *consoleWriter
	done    chan struct{} // closed when the process has been reaped
	release func()        // drops the kill-on-close job handle (idempotent)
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
	return r.proc != nil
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

	s := &runSession{
		binary: binary, coreDir: coreDir, configPath: configPath,
		env: extraEnv, stop: make(chan struct{}),
	}
	r.mu.Lock()
	r.sess = s
	r.mu.Unlock()

	p, err := r.spawn(s)
	if err != nil {
		return err
	}
	go r.supervise(s, p)
	return nil
}

// spawn starts one core process for the session.
func (r *Runner) spawn(s *runSession) (*coreProc, error) {
	cmd := exec.Command(s.binary, "-d", s.coreDir, "-f", s.configPath)
	// Issue #38: the core is a console-subsystem binary — without this
	// flag Windows opens a visible CMD window for its whole lifetime.
	platform.HideWindow(cmd)
	// Issue #19/#135: Linux children get PDEATHSIG — the kernel takes
	// the core with us whatever happens to THIS process.
	platform.PrepareSpawn(cmd)
	cmd.Env = append(os.Environ(), s.env...)
	out := &consoleWriter{onLine: r.logLine}
	cmd.Stdout = out
	cmd.Stderr = out // same writer: exec shares one pipe for both
	// Do not wait forever for a grandchild that inherited the pipe.
	cmd.WaitDelay = time.Second

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start core: %w", err)
	}

	// Kill-on-close job object: whatever happens to THIS process (crash,
	// Task-Manager kill, os.Exit), the kernel takes the core with it. An
	// error is benign (e.g. the child already exited): supervision
	// continues, only the hard-kill guarantee is lost.
	release := func() {}
	if f, err := platform.AttachKillOnCloseJob(cmd.Process); err == nil && f != nil {
		release = sync.OnceFunc(f)
	}
	p := &coreProc{cmd: cmd, out: out, done: make(chan struct{}), release: release}

	r.mu.Lock()
	if r.sess != s {
		// Stopped while the process was being created.
		r.mu.Unlock()
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		release()
		return nil, errStopped
	}
	r.proc = p
	r.restarting = false
	r.mu.Unlock()
	return p, nil
}

// supervise reaps the session's process and relaunches it after unexpected
// exits until the session ends or the crash-loop guard trips.
func (r *Runner) supervise(s *runSession, p *coreProc) {
	for {
		waitErr := p.cmd.Wait()
		p.out.flush()
		p.release()

		// A config PARSE error cannot heal by restarting — the config on
		// disk is identical every attempt (user report 2026-12-21).
		fatal := waitErr != nil && parseConfigFatal(p.out.tail())

		r.mu.Lock()
		current := r.sess == s
		var backoff time.Duration
		var crashes int
		var giveUp bool
		if current {
			r.proc = nil
			if !fatal {
				backoff, crashes, giveUp = r.guard.record(time.Now())
			}
			r.restarting = !fatal && !giveUp
			r.gaveUp = giveUp || (fatal && r.onConfigFatal == nil)
		}
		r.mu.Unlock()
		close(p.done)
		if !current {
			return
		}

		if fatal {
			r.configFatal(p, waitErr)
			return
		}
		if giveUp {
			r.reportCrashLoop(crashes, waitErr)
			return
		}
		r.logLine(fmt.Sprintf("[neurorift] core exited unexpectedly (%v); restarting in %s", waitErr, backoff))

		p = r.relaunch(s, backoff)
		if p == nil {
			return
		}
	}
}

// relaunch waits out the backoff and spawns again. A spawn that fails counts
// as another crash. Returns nil when the session ended or the guard tripped.
func (r *Runner) relaunch(s *runSession, backoff time.Duration) *coreProc {
	for {
		select {
		case <-s.stop:
			return nil
		case <-time.After(backoff):
		}
		p, err := r.spawn(s)
		if err == nil {
			return p
		}
		r.mu.Lock()
		if r.sess != s {
			r.mu.Unlock()
			return nil
		}
		next, crashes, giveUp := r.guard.record(time.Now())
		if giveUp {
			r.restarting = false
			r.gaveUp = true
		}
		r.mu.Unlock()
		if giveUp {
			r.reportCrashLoop(crashes, err)
			return nil
		}
		backoff = next
		r.logLine(fmt.Sprintf("[neurorift] restart failed: %v; retrying in %s", err, backoff))
	}
}

func (r *Runner) reportCrashLoop(crashes int, cause error) {
	r.logLine(fmt.Sprintf("[neurorift] core exited (%v); crash-loop guard engaged — manual restart required", cause))
	if r.onCrashLoop != nil {
		go r.onCrashLoop(fmt.Sprintf("mihomo core crash-loop guard engaged: %d crashes within 2 minutes; last exit: %v", crashes, cause))
	}
}

// configFatal hands a rejected config to the Manager (safe mode), or gives up
// with an actionable message when no hook is installed.
func (r *Runner) configFatal(p *coreProc, waitErr error) {
	if r.onConfigFatal != nil {
		r.logLine("[neurorift] core rejected the config (parse error) — falling back to the safe-mode config")
		go r.onConfigFatal(strings.Join(p.out.tail(), " | "))
		return
	}
	r.logLine("[neurorift] core config error is deterministic — not restarting. " +
		"Check the log above for the failing line; Settings → Full reset restores defaults.")
	if r.onCrashLoop != nil {
		go r.onCrashLoop(fmt.Sprintf("mihomo core rejected the config (deterministic parse error); last exit: %v", waitErr))
	}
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
	s, p := r.sess, r.proc
	r.sess, r.proc = nil, nil
	r.restarting = false
	r.gaveUp = false
	r.guard.reset()
	r.mu.Unlock()

	if s != nil {
		close(s.stop)
	}
	if p == nil {
		return
	}
	defer p.release()

	grace := 3 * time.Second
	if runtime.GOOS == "windows" {
		grace = 2 * time.Second
		_ = p.cmd.Process.Kill()
	} else {
		_ = p.cmd.Process.Signal(syscall.SIGTERM)
	}
	select {
	case <-p.done:
		return
	case <-time.After(grace):
		_ = p.cmd.Process.Kill()
	}
	select {
	case <-p.done:
	case <-time.After(2 * time.Second):
		// Process refuses to die; nothing more we can do.
	}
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
