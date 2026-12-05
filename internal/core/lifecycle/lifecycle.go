// Package lifecycle runs the long-lived tasks of a single process and stops
// them gracefully on a termination signal, on the first task exit, or on
// cancellation of the parent context.
//
// Shutdown is bounded: once stopping begins, tasks must return within the
// configured timeout, otherwise Run returns ErrShutdownTimeout and the
// composition root is expected to exit non-zero. After the first signal the
// default signal disposition is restored, so a second SIGINT/SIGTERM
// terminates the process immediately.
package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"
)

// ErrShutdownTimeout is returned when tasks do not return within the shutdown
// deadline.
var ErrShutdownTimeout = errors.New("lifecycle: shutdown deadline exceeded")

// ErrTaskExited is reported when a task returns without error before shutdown
// was requested. Run is meant for long-running roles, where that indicates a
// fault the container runtime should see as a non-zero exit. One-shot
// commands should not use Run for their main work.
var ErrTaskExited = errors.New("lifecycle: task exited before shutdown was requested")

// Task is a named unit of work. Run must block until its work is complete or
// ctx is canceled, and must return promptly after cancellation.
type Task struct {
	Name string
	Run  func(ctx context.Context) error
}

// Options configures Run.
type Options struct {
	// Logger receives lifecycle events. Defaults to slog.Default().
	Logger *slog.Logger
	// ShutdownTimeout bounds how long tasks may take to return after
	// stopping begins. Must be positive.
	ShutdownTimeout time.Duration
	// Signals that trigger graceful shutdown. Defaults to SIGINT and SIGTERM.
	Signals []os.Signal
}

// SignalError reports that shutdown was triggered by an OS signal.
type SignalError struct{ Signal os.Signal }

func (e *SignalError) Error() string { return "received signal " + e.Signal.String() }

type result struct {
	name string
	err  error
}

// Run starts all tasks concurrently and blocks until they have all returned or
// the shutdown deadline is exceeded.
//
// Stopping begins on the first of: a configured signal, cancellation of
// parent, or any task returning (with or without error). All tasks then
// observe a canceled context. Run returns nil for a clean signal- or
// parent-initiated shutdown, the joined task errors otherwise, and wraps
// ErrShutdownTimeout if tasks are still running at the deadline.
func Run(parent context.Context, opts Options, tasks ...Task) error {
	if opts.ShutdownTimeout <= 0 {
		return errors.New("lifecycle: shutdown timeout must be positive")
	}
	if len(tasks) == 0 {
		return errors.New("lifecycle: no tasks")
	}
	for i, t := range tasks {
		if t.Name == "" || t.Run == nil {
			return fmt.Errorf("lifecycle: task %d must have a name and a run function", i)
		}
	}
	log := opts.Logger
	if log == nil {
		log = slog.Default()
	}
	sigs := opts.Signals
	if len(sigs) == 0 {
		sigs = []os.Signal{os.Interrupt, syscall.SIGTERM}
	}

	ctx, cancel := context.WithCancelCause(parent)
	defer cancel(nil)

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, sigs...)
	stopSignals := func() { signal.Stop(sigCh) }
	defer stopSignals()

	results := make(chan result, len(tasks))
	for _, t := range tasks {
		go func() {
			err := runTask(ctx, t)
			results <- result{name: t.Name, err: err}
		}()
	}
	log.Info("lifecycle started", "tasks", len(tasks))

	var errs []error
	running := len(tasks)
	record := func(r result) {
		running--
		if r.err != nil && !errors.Is(r.err, context.Canceled) {
			log.Error("task failed", "task", r.name, "error", r.err)
			errs = append(errs, fmt.Errorf("task %s: %w", r.name, r.err))
		} else {
			log.Info("task stopped", "task", r.name)
		}
	}

	// Phase 1: wait for a stop trigger.
	select {
	case sig := <-sigCh:
		cause := &SignalError{Signal: sig}
		log.Info("shutdown requested", "signal", sig.String())
		cancel(cause)
	case <-parent.Done():
		log.Info("shutdown requested", "reason", context.Cause(parent))
		cancel(context.Cause(parent))
	case r := <-results:
		record(r)
		if parent.Err() != nil {
			// The parent was canceled and the task observed it through
			// ctx before this select saw parent.Done(): this is a
			// parent-initiated shutdown, not a task exiting on its own.
			log.Info("shutdown requested", "reason", context.Cause(parent))
			cancel(context.Cause(parent))
			break
		}
		cause := ErrTaskExited
		if r.err != nil && !errors.Is(r.err, context.Canceled) {
			cause = r.err
		} else {
			// A task ending on its own is unexpected for long-running
			// roles; report it so the container runtime can restart.
			errs = append(errs, fmt.Errorf("task %s: %w", r.name, ErrTaskExited))
		}
		log.Info("shutdown requested", "task", r.name, "reason", cause)
		cancel(cause)
	}
	// Restore default handling so a second signal forces termination.
	stopSignals()

	// Phase 2: drain within the deadline.
	deadline := time.NewTimer(opts.ShutdownTimeout)
	defer deadline.Stop()
	for running > 0 {
		select {
		case r := <-results:
			record(r)
		case <-deadline.C:
			log.Error("shutdown deadline exceeded", "timeout", opts.ShutdownTimeout, "still_running", running)
			return errors.Join(append(errs, ErrShutdownTimeout)...)
		}
	}
	log.Info("lifecycle stopped")
	return errors.Join(errs...)
}

// runTask converts a panic in a task into an error so one task cannot bypass
// orderly shutdown of the others.
func runTask(ctx context.Context, t Task) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("panic: %v", p)
		}
	}()
	return t.Run(ctx)
}

// CanceledDuringStartup reports whether err from a composition root's serve
// function should be treated as a clean exit: an error occurred while
// starting (before Run took over, running false) and the signal context
// was already canceled, so the error is only a consequence of the stop
// request. Errors returned by Run itself (running true) are never
// suppressed: a failed task or an exceeded shutdown deadline after a stop
// signal must still exit non-zero.
func CanceledDuringStartup(ctx context.Context, running bool, err error) bool {
	return err != nil && !running && ctx.Err() != nil
}
