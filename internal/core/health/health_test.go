package health

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fake is a controllable checker.
type fake struct {
	name  string
	res   atomic.Pointer[Result]
	calls atomic.Int32
	delay time.Duration
	block bool
}

func newFake(name string, r Result) *fake {
	f := &fake{name: name}
	f.set(r)
	return f
}

func (f *fake) set(r Result) { f.res.Store(&r) }
func (f *fake) Name() string { return f.name }
func (f *fake) Check(ctx context.Context) Result {
	f.calls.Add(1)
	if f.block {
		<-ctx.Done()
		select {} // ignores its context entirely after cancellation
	}
	if f.delay > 0 {
		select {
		case <-time.After(f.delay):
		case <-ctx.Done():
		}
	}
	return *f.res.Load()
}

func agg(t *testing.T, opts AggregatorOptions, regs ...Registration) *Aggregator {
	t.Helper()
	if opts.CacheTTL == 0 {
		opts.CacheTTL = -1
	}
	a, err := NewAggregator(opts, regs...)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestRequiredAndOptional(t *testing.T) {
	db := newFake("postgres", OK())
	st := newFake("staging", OK())
	a := agg(t, AggregatorOptions{}, Registration{Checker: db, Required: true}, Registration{Checker: st})
	r := a.Report(context.Background())
	if !r.Ready() || r.Status != StatusOK || len(r.Failing()) != 0 {
		t.Fatalf("all ok: %+v", r)
	}
	st.set(Failing("staging_not_writable", errors.New("x")))
	r = a.Report(context.Background())
	if !r.Ready() || r.Status != StatusDegraded || !slices.Equal(r.Failing(), []string{"staging"}) {
		t.Fatalf("optional failing: %+v", r)
	}
	st.set(Degraded("staging_quota_low", nil))
	r = a.Report(context.Background())
	if !r.Ready() || r.Status != StatusDegraded || len(r.Failing()) != 0 {
		t.Fatalf("optional degraded: %+v", r)
	}
	db.set(Failing(CodeDatabaseUnavailable, errors.New("down")))
	r = a.Report(context.Background())
	if r.Ready() || r.Status != StatusFailing || !slices.Equal(r.Failing(), []string{"postgres"}) {
		t.Fatalf("required failing: %+v", r)
	}
	if r.Checks[0].Result.Code != CodeDatabaseUnavailable || !r.Checks[0].Required || r.Checks[1].Required {
		t.Fatalf("checks = %+v", r.Checks)
	}
}

// A check that exceeds its timeout fails with check_timeout, even if it
// ignores its context; the others still report.
func TestTimeout(t *testing.T) {
	slow := &fake{name: "slow", block: true}
	slow.set(OK())
	ok := newFake("fast", OK())
	a := agg(t, AggregatorOptions{Timeout: 50 * time.Millisecond}, Registration{Checker: slow, Required: true}, Registration{Checker: ok, Required: true})
	start := time.Now()
	r := a.Report(context.Background())
	if took := time.Since(start); took > 2*time.Second {
		t.Fatalf("report took %s", took)
	}
	if r.Ready() || r.Checks[0].Result.Code != CodeTimeout || r.Checks[1].Result.Status != StatusOK {
		t.Fatalf("report = %+v", r)
	}
}

// Checks run concurrently: the report takes about the slowest check, not
// the sum.
func TestConcurrent(t *testing.T) {
	var regs []Registration
	for _, n := range []string{"a", "b", "c", "d"} {
		f := newFake(n, OK())
		f.delay = 200 * time.Millisecond
		regs = append(regs, Registration{Checker: f, Required: true})
	}
	a := agg(t, AggregatorOptions{}, regs...)
	start := time.Now()
	if r := a.Report(context.Background()); !r.Ready() {
		t.Fatalf("report = %+v", r)
	}
	if took := time.Since(start); took > 700*time.Millisecond {
		t.Fatalf("checks ran sequentially: %s", took)
	}
}

func TestCache(t *testing.T) {
	now := time.Unix(1000, 0)
	var mu sync.Mutex
	clock := func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	f := newFake("postgres", OK())
	a := agg(t, AggregatorOptions{CacheTTL: time.Second, Now: clock}, Registration{Checker: f, Required: true})
	for range 5 {
		if !a.Report(context.Background()).Ready() {
			t.Fatal("not ready")
		}
	}
	if n := f.calls.Load(); n != 1 {
		t.Fatalf("check ran %d times within the TTL", n)
	}
	f.set(Failing(CodeDatabaseUnavailable, nil))
	if !a.Report(context.Background()).Ready() {
		t.Fatal("cached report not reused")
	}
	mu.Lock()
	now = now.Add(time.Second)
	mu.Unlock()
	if a.Report(context.Background()).Ready() || f.calls.Load() != 2 {
		t.Fatalf("after TTL: calls %d", f.calls.Load())
	}
	// Concurrent callers share evaluations.
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() { a.Report(context.Background()) })
	}
	wg.Wait()
	if n := f.calls.Load(); n != 2 {
		t.Fatalf("concurrent reports within the TTL ran the check %d times", n-2)
	}
}

// Cached reuses a report younger than maxAge (also one triggered by
// Report) and evaluates otherwise.
func TestCached(t *testing.T) {
	now := time.Unix(1000, 0)
	var mu sync.Mutex
	clock := func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	advance := func(d time.Duration) { mu.Lock(); now = now.Add(d); mu.Unlock() }
	f := newFake("postgres", OK())
	a := agg(t, AggregatorOptions{CacheTTL: time.Second, Now: clock}, Registration{Checker: f, Required: true})
	ctx := context.Background()
	a.Report(ctx) // e.g. a /health/ready probe
	advance(5 * time.Second)
	if !a.Cached(ctx, 10*time.Second).Ready() || f.calls.Load() != 1 {
		t.Fatalf("report within maxAge not reused: calls %d", f.calls.Load())
	}
	f.set(Failing(CodeDatabaseUnavailable, nil))
	advance(5 * time.Second)
	if a.Cached(ctx, 10*time.Second).Ready() || f.calls.Load() != 2 {
		t.Fatalf("report older than maxAge not refreshed: calls %d", f.calls.Load())
	}
	// Report keeps its own (shorter) TTL.
	advance(2 * time.Second)
	a.Report(ctx)
	if f.calls.Load() != 3 {
		t.Fatalf("Report after its TTL: calls %d", f.calls.Load())
	}
	// maxAge <= 0 is Report.
	a.Cached(ctx, 0)
	if f.calls.Load() != 3 {
		t.Fatalf("Cached(0) within the TTL: calls %d", f.calls.Load())
	}
}

// Transitions are logged once, with details; steady states are not.
func TestTransitionLogging(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, nil))
	f := newFake("nats", OK())
	a := agg(t, AggregatorOptions{Logger: log, Kind: "readiness"}, Registration{Checker: f, Required: true})
	a.Report(context.Background())
	a.Report(context.Background())
	if buf.Len() != 0 {
		t.Fatalf("steady ok logged: %s", buf.String())
	}
	f.set(Failing("nats_disconnected", errors.New("connection refused")))
	a.Report(context.Background())
	a.Report(context.Background())
	if n := strings.Count(buf.String(), "health check changed"); n != 1 || !strings.Contains(buf.String(), "connection refused") ||
		!strings.Contains(buf.String(), "code=nats_disconnected") {
		t.Fatalf("failing transition logged %d times: %s", n, buf.String())
	}
	f.set(OK())
	a.Report(context.Background())
	a.Report(context.Background())
	if n := strings.Count(buf.String(), "health check recovered"); n != 1 {
		t.Fatalf("recovery logged %d times: %s", n, buf.String())
	}
}

// A dependency can remain degraded while its actionable reason changes.
// Report that change once without logging on every readiness poll.
func TestTransitionLoggingReasonChange(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, nil))
	f := newFake("malware_scanner", Degraded("scanner_unavailable", nil))
	a := agg(t, AggregatorOptions{Logger: log, Kind: "readiness"}, Registration{Checker: f, Required: false})
	a.Report(context.Background())
	f.set(Degraded("signatures_stale", nil))
	a.Report(context.Background())
	a.Report(context.Background())
	if n := strings.Count(buf.String(), "health check changed"); n != 2 ||
		!strings.Contains(buf.String(), "code=signatures_stale") ||
		!strings.Contains(buf.String(), "previous_code=scanner_unavailable") {
		t.Fatalf("reason transitions: %s", buf.String())
	}
	f.set(OK())
	a.Report(context.Background())
	if n := strings.Count(buf.String(), "health check recovered"); n != 1 {
		t.Fatalf("recovery: %s", buf.String())
	}
}

func TestValidationAndSanitizing(t *testing.T) {
	if _, err := NewAggregator(AggregatorOptions{}, Registration{}); err == nil {
		t.Error("nil checker accepted")
	}
	if _, err := NewAggregator(AggregatorOptions{}, Registration{Checker: newFake("Bad Name", OK())}); err == nil {
		t.Error("invalid name accepted")
	}
	if _, err := NewAggregator(AggregatorOptions{}, Registration{Checker: newFake("a", OK())}, Registration{Checker: newFake("a", OK())}); err == nil {
		t.Error("duplicate name accepted")
	}
	bad := newFake("bad", Result{Status: "weird", Code: "ok"})
	badCode := newFake("badcode", Result{Status: StatusFailing, Code: "Error: secret host db.internal"})
	panicky := CheckFunc("panicky", func(context.Context) Result { panic("boom") })
	a := agg(t, AggregatorOptions{}, Registration{Checker: bad, Required: true}, Registration{Checker: badCode, Required: true},
		Registration{Checker: panicky, Required: true})
	r := a.Report(context.Background())
	if r.Ready() || r.Checks[0].Result.Code != "check_invalid" || r.Checks[1].Result.Code != "check_invalid" ||
		r.Checks[2].Result.Code != "check_panicked" {
		t.Fatalf("report = %+v", r)
	}
}

func TestProgress(t *testing.T) {
	now := time.Unix(1000, 0)
	last := now
	c := Progress("loop", func() time.Time { return last }, time.Minute, func() time.Time { return now })
	if r := c.Check(context.Background()); r.Status != StatusOK {
		t.Fatal(r)
	}
	now = now.Add(time.Minute)
	if r := c.Check(context.Background()); r.Status != StatusOK {
		t.Fatalf("at the limit: %+v", r)
	}
	now = now.Add(time.Second)
	if r := c.Check(context.Background()); r.Status != StatusFailing || r.Code != CodeLoopStalled {
		t.Fatalf("stale: %+v", r)
	}
	last = now
	if r := c.Check(context.Background()); r.Status != StatusOK {
		t.Fatalf("after progress: %+v", r)
	}
}

// ctxAware returns OK after delay unless its context is canceled first,
// in which case it reports failing.
type ctxAware struct{ delay time.Duration }

func (ctxAware) Name() string { return "postgres" }
func (c ctxAware) Check(ctx context.Context) Result {
	select {
	case <-time.After(c.delay):
		return OK()
	case <-ctx.Done():
		return Failing(CodeDatabaseUnavailable, ctx.Err())
	}
}

// A caller that gives up mid-evaluation does not cancel the checks: no
// false failure, no transition logged, the next evaluation is unaffected.
func TestCallerCancellationDoesNotPoison(t *testing.T) {
	var buf bytes.Buffer
	var mu sync.Mutex
	log := slog.New(slog.NewTextHandler(&lockedWriter{w: &buf, mu: &mu}, nil))
	a := agg(t, AggregatorOptions{Logger: log}, Registration{Checker: ctxAware{delay: 100 * time.Millisecond}, Required: true})
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(20*time.Millisecond, cancel)
	if r := a.Report(ctx); !r.Ready() {
		t.Fatalf("report under a canceled caller = %+v", r)
	}
	if r := a.Report(context.Background()); !r.Ready() {
		t.Fatalf("next report = %+v", r)
	}
	mu.Lock()
	defer mu.Unlock()
	if buf.Len() != 0 {
		t.Fatalf("transition logged: %s", buf.String())
	}
}

type lockedWriter struct {
	w  *bytes.Buffer
	mu *sync.Mutex
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

// hanging ignores its context until released.
type hanging struct {
	release chan struct{}
	calls   atomic.Int32
}

func (*hanging) Name() string { return "hang" }
func (h *hanging) Check(context.Context) Result {
	h.calls.Add(1)
	<-h.release
	return OK()
}

// A checker that ignores its context is not started again while its
// previous call is still running: repeated reports do not pile up
// goroutines; once it returns, it is evaluated normally.
func TestHangingCheckerDoesNotPileUp(t *testing.T) {
	h := &hanging{release: make(chan struct{})}
	a := agg(t, AggregatorOptions{Timeout: 20 * time.Millisecond}, Registration{Checker: h, Required: true})
	before := runtime.NumGoroutine()
	for range 20 {
		r := a.Report(context.Background())
		if r.Ready() || r.Checks[0].Result.Code != CodeTimeout {
			t.Fatalf("report = %+v", r)
		}
	}
	if n := h.calls.Load(); n != 1 {
		t.Fatalf("hanging checker started %d times", n)
	}
	if g := runtime.NumGoroutine(); g > before+3 {
		t.Fatalf("goroutines grew from %d to %d", before, g)
	}
	close(h.release)
	deadline := time.Now().Add(5 * time.Second)
	for {
		if r := a.Report(context.Background()); r.Ready() {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("checker never evaluated again after returning")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if n := h.calls.Load(); n != 2 {
		t.Fatalf("calls = %d, want 2", n)
	}
}
