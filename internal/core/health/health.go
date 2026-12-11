// Package health is the shared checker contract of the processing roles:
// a Checker reports one dependency or one internal condition as a Result
// with a fixed, lowercase code; an Aggregator runs a role's checkers
// concurrently with per-check timeouts, caches the Report briefly and logs
// state transitions.
//
// Checkers live next to the adapters they check (PostgreSQL, NATS
// JetStream, staging, fixtures); the composition roots in cmd/* choose the
// set per role. A future dependency (for example a Booru or a model
// provider) is one more Checker in its adapter package. There is no
// registry, dynamic loading or configuration language: a role passes its
// checkers to NewAggregator.
//
// Results are safe to expose: Name and Code are fixed identifiers. Err and
// Duration are for server-side logs only and must never be returned to
// unauthenticated callers.
package health

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"sync"
	"sync/atomic"
	"time"
)

// Status is the outcome of one check.
type Status string

// Check outcomes. Degraded means the role still works, with reduced
// capacity or margin (for example little staging space left); it never
// makes a role not ready.
const (
	StatusOK       Status = "ok"
	StatusDegraded Status = "degraded"
	StatusFailing  Status = "failing"
)

// Common result codes. Adapters may define more; every code must match
// CodePattern.
const (
	CodeOK                  = "ok"
	CodeTimeout             = "check_timeout"
	CodeLoopStalled         = "loop_stalled"
	CodeDatabaseUnavailable = "database_unavailable"
	CodeSchemaNotReady      = "schema_not_ready"
)

// CodePattern is the form of names and codes: lowercase identifiers.
var CodePattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

// Result is the outcome of one check.
type Result struct {
	Status Status
	// Code is a fixed lowercase identifier (CodePattern), e.g.
	// database_unavailable.
	Code string
	// Duration is filled in by the Aggregator.
	Duration time.Duration
	// Err carries details for server-side logs only.
	Err error
}

// OK returns a passing result.
func OK() Result { return Result{Status: StatusOK, Code: CodeOK} }

// Failing returns a failing result with a fixed code and a detail error.
func Failing(code string, err error) Result {
	return Result{Status: StatusFailing, Code: code, Err: err}
}

// Degraded returns a degraded result with a fixed code and a detail error.
func Degraded(code string, err error) Result {
	return Result{Status: StatusDegraded, Code: code, Err: err}
}

// Checker checks one dependency or condition. Check must honor ctx.
type Checker interface {
	Name() string
	Check(ctx context.Context) Result
}

// CheckFunc adapts a function to a Checker.
func CheckFunc(name string, fn func(ctx context.Context) Result) Checker {
	return funcChecker{name, fn}
}

type funcChecker struct {
	name string
	fn   func(ctx context.Context) Result
}

func (f funcChecker) Name() string                     { return f.name }
func (f funcChecker) Check(ctx context.Context) Result { return f.fn(ctx) }

// Progress returns a checker that fails with loop_stalled when last (the
// time a role's main loop last made progress) is older than maxAge. Loops
// record progress whether or not their dependencies are available, so it
// measures liveness only.
func Progress(name string, last func() time.Time, maxAge time.Duration, now func() time.Time) Checker {
	if now == nil {
		now = time.Now
	}
	return CheckFunc(name, func(context.Context) Result {
		if age := now().Sub(last()); age > maxAge {
			return Failing(CodeLoopStalled, fmt.Errorf("no progress for %s (limit %s)", age.Round(time.Second), maxAge))
		}
		return OK()
	})
}

// Registration adds a checker to an Aggregator. A failing Required check
// makes the report not ready; a failing optional check is reported but
// does not.
type Registration struct {
	Checker  Checker
	Required bool
}

// CheckReport is one check's entry in a Report.
type CheckReport struct {
	Name     string
	Required bool
	Result   Result
}

// Report is the outcome of all checks of a role.
type Report struct {
	// Status is failing when a required check fails, degraded when any
	// check is degraded or an optional check fails, ok otherwise.
	Status Status
	Checks []CheckReport
}

// Ready reports whether no required check is failing.
func (r Report) Ready() bool { return r.Status != StatusFailing }

// Failing returns the names of all failing checks (required and optional),
// in registration order.
func (r Report) Failing() []string {
	var out []string
	for _, c := range r.Checks {
		if c.Result.Status == StatusFailing {
			out = append(out, c.Name)
		}
	}
	return out
}

// Defaults of AggregatorOptions.
const (
	DefaultCheckTimeout = 2 * time.Second
	DefaultCacheTTL     = time.Second
)

// AggregatorOptions configures an Aggregator.
type AggregatorOptions struct {
	// Timeout bounds each check (default DefaultCheckTimeout); a check
	// that does not return in time is failing with check_timeout.
	Timeout time.Duration
	// CacheTTL is how long a report is reused (default DefaultCacheTTL;
	// negative disables caching).
	CacheTTL time.Duration
	// Logger receives state transitions of each check. Defaults to
	// slog.Default().
	Logger *slog.Logger
	// Kind names the report in logs (e.g. readiness, liveness).
	Kind string
	// Now is the cache clock (tests). Defaults to time.Now.
	Now func() time.Time
}

// Aggregator runs a fixed set of checks.
type Aggregator struct {
	regs []Registration
	opts AggregatorOptions

	// mu serializes evaluations and guards the cache and last states.
	mu       sync.Mutex
	cached   Report
	cachedAt time.Time
	hasCache bool
	last     map[string]loggedState
	// inflight marks, per registration, a check goroutine that has not
	// returned yet (a checker that ignored its context): no second one is
	// started for it until it does.
	inflight []atomic.Bool
}

// loggedState tracks the safe reason as well as the overall status. A
// degraded scanner can change from unreachable to stale signatures without
// recovering yet; both transitions are useful diagnostics.
type loggedState struct {
	status Status
	code   string
}

// NewAggregator validates the registrations (unique, well-formed names).
func NewAggregator(opts AggregatorOptions, regs ...Registration) (*Aggregator, error) {
	seen := map[string]bool{}
	for i, r := range regs {
		if r.Checker == nil {
			return nil, fmt.Errorf("health: registration %d has no checker", i)
		}
		n := r.Checker.Name()
		if !CodePattern.MatchString(n) {
			return nil, fmt.Errorf("health: check name %q must match %s", n, CodePattern)
		}
		if seen[n] {
			return nil, fmt.Errorf("health: duplicate check %q", n)
		}
		seen[n] = true
	}
	if opts.Timeout <= 0 {
		opts.Timeout = DefaultCheckTimeout
	}
	if opts.CacheTTL == 0 {
		opts.CacheTTL = DefaultCacheTTL
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.Kind == "" {
		opts.Kind = "health"
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	return &Aggregator{regs: append([]Registration(nil), regs...), opts: opts, last: map[string]loggedState{},
		inflight: make([]atomic.Bool, len(regs))}, nil
}

// MustAggregator is NewAggregator for fixed, programmer-defined sets.
func MustAggregator(opts AggregatorOptions, regs ...Registration) *Aggregator {
	a, err := NewAggregator(opts, regs...)
	if err != nil {
		panic(err)
	}
	return a
}

var (
	errTimeout   = errors.New("check did not finish within its timeout")
	errStillBusy = errors.New("previous evaluation of the check has not returned yet")
)

// Report runs every check concurrently (or returns the cached report).
//
// The checks run on a context detached from ctx's cancellation and bounded
// only by the per-check timeout, so an aborted caller (a client that hangs
// up during /health/ready) cannot turn healthy checks into failures,
// poison the cache or log false transitions. Values of ctx are kept.
func (a *Aggregator) Report(ctx context.Context) Report {
	return a.report(ctx, a.opts.CacheTTL)
}

// Cached returns the last report when it is younger than maxAge (whoever
// triggered it, e.g. the container health check probing /health/ready),
// and otherwise evaluates like Report. The heartbeat writer uses it, so
// recording readiness adds no dependency probes while something else
// evaluates the checks often enough. maxAge <= 0 behaves like Report.
func (a *Aggregator) Cached(ctx context.Context, maxAge time.Duration) Report {
	if maxAge <= 0 {
		return a.Report(ctx)
	}
	return a.report(ctx, max(maxAge, a.opts.CacheTTL))
}

func (a *Aggregator) report(ctx context.Context, ttl time.Duration) Report {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.hasCache && ttl > 0 && a.opts.Now().Sub(a.cachedAt) < ttl {
		return a.cached
	}
	ectx := context.WithoutCancel(ctx)
	results := make([]CheckReport, len(a.regs))
	var wg sync.WaitGroup
	for i, r := range a.regs {
		results[i] = CheckReport{Name: r.Checker.Name(), Required: r.Required}
		wg.Go(func() { results[i].Result = a.run(ectx, i, r.Checker) })
	}
	wg.Wait()
	rep := Report{Status: StatusOK, Checks: results}
	for _, c := range results {
		switch {
		case c.Result.Status == StatusFailing && c.Required:
			rep.Status = StatusFailing
		case c.Result.Status != StatusOK && rep.Status == StatusOK:
			rep.Status = StatusDegraded
		}
		a.logTransition(c)
	}
	a.cached, a.cachedAt, a.hasCache = rep, a.opts.Now(), true
	return rep
}

// run executes check i with the timeout. A check that ignores its context
// is abandoned (its goroutine finishes in the background); until it
// returns, later evaluations report check_timeout without starting another
// goroutine, so a hanging checker cannot pile up goroutines.
func (a *Aggregator) run(ctx context.Context, i int, c Checker) Result {
	if !a.inflight[i].CompareAndSwap(false, true) {
		return Result{Status: StatusFailing, Code: CodeTimeout, Err: errStillBusy}
	}
	cctx, cancel := context.WithTimeout(ctx, a.opts.Timeout)
	defer cancel()
	start := time.Now()
	done := make(chan Result, 1)
	go func() {
		res := safeCheck(cctx, c)
		// Cleared before the result is delivered, so the next evaluation
		// never sees a check that already returned as still running.
		a.inflight[i].Store(false)
		done <- res
	}()
	var res Result
	select {
	case res = <-done:
	case <-cctx.Done():
		res = Failing(CodeTimeout, errTimeout)
	}
	res.Duration = time.Since(start)
	switch res.Status {
	case StatusOK, StatusDegraded, StatusFailing:
	default:
		res = Failing("check_invalid", fmt.Errorf("invalid status %q", res.Status))
	}
	if !CodePattern.MatchString(res.Code) {
		res.Code = "check_invalid"
	}
	return res
}

// logTransition logs a check whose status changed since the previous
// evaluation (including the first non-ok result), never on every probe.
func (a *Aggregator) logTransition(c CheckReport) {
	prev, seen := a.last[c.Name]
	current := loggedState{status: c.Result.Status, code: c.Result.Code}
	a.last[c.Name] = current
	if (seen && prev == current) || (!seen && current.status == StatusOK) {
		return
	}
	attrs := []any{"kind", a.opts.Kind, "check", c.Name, "required", c.Required, "status", string(c.Result.Status),
		"code", c.Result.Code, "duration", c.Result.Duration}
	if seen {
		attrs = append(attrs, "previous", string(prev.status), "previous_code", prev.code)
	}
	if c.Result.Err != nil {
		attrs = append(attrs, "error", c.Result.Err)
	}
	if c.Result.Status == StatusOK {
		a.opts.Logger.Info("health check recovered", attrs...)
		return
	}
	a.opts.Logger.Warn("health check changed", attrs...)
}

// safeCheck runs c, converting a panic into a failing result.
func safeCheck(ctx context.Context, c Checker) (res Result) {
	defer func() {
		if p := recover(); p != nil {
			res = Failing("check_panicked", fmt.Errorf("panic: %v", p))
		}
	}()
	return c.Check(ctx)
}
