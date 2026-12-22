package engine

// servicehost.go — the service-mode launcher (issue #14 stage 2).
//
// coreHost is the seam between "where does the mihomo process live":
//   - *Runner      — local child of the GUI (today's behavior, unchanged)
//   - *serviceHost — child of the NeuroRiftService (LocalSystem → TUN works
//     without any UAC prompt); the service supervises the process, the GUI
//     watches over the pipe and translates unexpected exits into the same
//     crash-loop discipline the local runner enforces.
//
// The Manager picks the host per engine start (TUN enabled + service alive
// → service host, else local) and everything downstream (streams, API
// client, health probe) is host-agnostic: the service-spawned core listens
// on the same controller port as a local one.

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/neurorift/neurorift/internal/nrservice"
)

// coreHost is the lifecycle surface the Manager needs from either host.
type coreHost interface {
	Running() bool
	// Restarting reports the supervised-backoff window after an unexpected
	// exit (before the crash-loop guard gives up). The Manager's health wait
	// keeps waiting through this window instead of failing (owner order
	// 2026-12-17: the engine must start in any situation).
	Restarting() bool
	Start(binary, coreDir, configPath string, extraEnv ...string) error
	Stop()
}

// serviceHost proxies the core lifecycle to the NeuroRiftService and keeps
// the ownership session open: if the GUI dies, the service stops the core
// after its grace period (no orphaned SYSTEM core with TUN up).
type serviceHost struct {
	logLine     func(string)
	onCrashLoop func(string)

	mu         sync.Mutex
	session    *nrservice.Session
	running    bool
	restarting bool // backoff window: died, supervised relaunch pending
	guard      crashGuard
	pollCancel context.CancelFunc
	pollDone   chan struct{} // closed when the current poller has ended
	restart    struct {
		binary, coreDir, configPath string
		env                         []string
	}
}

func newServiceHost(logLine func(string), onCrashLoop func(string)) *serviceHost {
	if logLine == nil {
		logLine = func(string) {}
	}
	return &serviceHost{logLine: logLine, onCrashLoop: onCrashLoop}
}

// Running reports whether a service-supervised core is up (cached by the
// poller; the health probe additionally talks to the core API directly).
func (h *serviceHost) Running() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.running
}

// Restarting reports whether a supervised relaunch is pending (the backoff
// window after the service reported an unexpected core exit).
func (h *serviceHost) Restarting() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.restarting
}

// Start asks the service to spawn the core. The service path-pins the
// binary (<install>\core\mihomo.exe) and rejects anything else; extraEnv
// (SAFE_PATHS) is forwarded to the child.
func (h *serviceHost) Start(binary, coreDir, configPath string, extraEnv ...string) error {
	h.Stop()

	// One context per Start..Stop span: Stop cancels it, which ends the
	// poller and forbids any relaunch that is still in flight.
	ctx, cancel := context.WithCancel(context.Background())
	h.mu.Lock()
	h.pollCancel = cancel
	h.restart.binary, h.restart.coreDir, h.restart.configPath = binary, coreDir, configPath
	h.restart.env = extraEnv
	h.mu.Unlock()

	if err := h.spawn(ctx, binary, configPath, extraEnv); err != nil {
		cancel()
		return err
	}
	done := make(chan struct{})
	h.mu.Lock()
	h.pollDone = done
	h.mu.Unlock()
	go func() {
		defer close(done)
		h.poll(ctx)
	}()
	return nil
}

// spawn opens the owner session. Crash bookkeeping is untouched, so
// supervised relaunches keep counting towards the guard.
func (h *serviceHost) spawn(ctx context.Context, binary, configPath string, extraEnv []string) error {
	sess, err := nrservice.StartCoreSession(binary, configPath, extraEnv)
	if err != nil {
		return fmt.Errorf("service start-core: %w", err)
	}
	h.mu.Lock()
	if ctx.Err() != nil {
		// Stopped while the service was starting the core.
		h.mu.Unlock()
		_ = nrservice.StopCore()
		_ = sess.Close()
		return errStopped
	}
	h.session = sess
	h.running = true
	h.restarting = false
	h.mu.Unlock()
	h.logLine("[neurorift] core started inside NeuroRiftService (TUN service mode, no UAC)")
	return nil
}

// Stop releases the ownership session and asks the service to stop the
// core. Idempotent.
func (h *serviceHost) Stop() {
	h.mu.Lock()
	sess := h.session
	h.session = nil
	wasRunning := h.running
	h.running = false
	h.restarting = false
	h.guard.reset()
	cancel := h.pollCancel
	h.pollCancel = nil
	done := h.pollDone
	h.pollDone = nil
	h.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if done != nil {
		// A relaunch in flight stops its own core once it sees the cancel, and
		// that request is service-wide: it must land before anyone starts the
		// next core. The pipe deadlines bound this wait.
		<-done
	}
	if wasRunning {
		// Best effort: the service also self-cleans via the session watchdog.
		if err := nrservice.StopCore(); err != nil {
			h.logLine("[neurorift] service stop-core: " + err.Error())
		}
	}
	_ = sess.Close()
}

// poll watches the service's view of the core once per second and converts
// unexpected exits into the same restart/crash-loop discipline as the local
// runner.
func (h *serviceHost) poll(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if !h.check(ctx) {
				return
			}
		}
	}
}

// check is one poller tick: read the service's core state and react. It
// returns false when this poller must end. ctx is cancelled by Stop, so a
// tick that is waiting out a backoff can never revive a stopped core.
func (h *serviceHost) check(ctx context.Context) bool {
	info, err := nrservice.CoreStatus()
	if err != nil || info.State == nrservice.CoreRun {
		return true // healthy, or a transient pipe hiccup: next tick retries
	}

	h.mu.Lock()
	if ctx.Err() != nil {
		h.mu.Unlock()
		return false
	}
	h.running = false
	sess := h.session
	h.session = nil
	args := h.restart
	h.mu.Unlock()
	_ = sess.Close()

	cause := info.LastError
	if cause == "" {
		cause = "core exited"
	}
	for {
		h.mu.Lock()
		if ctx.Err() != nil {
			h.mu.Unlock()
			return false
		}
		backoff, _, giveUp := h.guard.record(time.Now())
		h.restarting = !giveUp
		h.mu.Unlock()
		if giveUp {
			msg := fmt.Sprintf("mihomo core crash-loop guard engaged (service mode); %s; manual restart required", cause)
			h.logLine("[neurorift] " + msg)
			if h.onCrashLoop != nil {
				go h.onCrashLoop(msg)
			}
			return false
		}
		h.logLine(fmt.Sprintf("[neurorift] service core exited unexpectedly (%s); restarting in %s", cause, backoff))
		select {
		case <-ctx.Done():
			return false
		case <-time.After(backoff):
		}
		if err := h.spawn(ctx, args.binary, args.configPath, args.env); err != nil {
			cause = err.Error()
			continue
		}
		return true
	}
}
