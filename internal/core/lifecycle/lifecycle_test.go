package lifecycle

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

var discard = slog.New(slog.NewTextHandler(io.Discard, nil))

func opts(timeout time.Duration) Options {
	return Options{Logger: discard, ShutdownTimeout: timeout, Signals: []os.Signal{syscall.SIGUSR1}}
}

// blocking returns a task that blocks until canceled and records the cause.
func blocking(name string, started chan<- struct{}, cause *atomic.Value) Task {
	return Task{Name: name, Run: func(ctx context.Context) error {
		if started != nil {
			started <- struct{}{}
		}
		<-ctx.Done()
		if cause != nil {
			cause.Store(context.Cause(ctx))
		}
		return ctx.Err()
	}}
}

func runAsync(ctx context.Context, o Options, tasks ...Task) <-chan error {
	done := make(chan error, 1)
	go func() { done <- Run(ctx, o, tasks...) }()
	return done
}

func waitDone(t *testing.T, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return")
		return nil
	}
}

func TestParentCancelStopsAllTasks(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	started := make(chan struct{}, 2)
	done := runAsync(ctx, opts(time.Second), blocking("a", started, nil), blocking("b", started, nil))
	<-started
	<-started
	cancel()
	if err := waitDone(t, done); err != nil {
		t.Fatalf("Run = %v, want nil", err)
	}
}

// Regression: with the parent already canceled, a task may return before
// Run observes parent.Done(). That must still be a clean parent-initiated
// shutdown, never ErrTaskExited.
func TestParentCancelRaceIsNotTaskExit(t *testing.T) {
	for i := 0; i < 500; i++ {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if err := Run(ctx, opts(time.Second), blocking("a", nil, nil), blocking("b", nil, nil)); err != nil {
			t.Fatalf("iteration %d: Run = %v, want nil", i, err)
		}
	}
}

func TestSignalTriggersGracefulShutdown(t *testing.T) {
	started := make(chan struct{}, 1)
	var cause atomic.Value
	done := runAsync(context.Background(), opts(time.Second), blocking("worker", started, &cause))
	<-started
	// Run registers its signal handler before starting tasks, so the
	// signal is caught rather than terminating the test process.
	if err := syscall.Kill(os.Getpid(), syscall.SIGUSR1); err != nil {
		t.Fatal(err)
	}
	if err := waitDone(t, done); err != nil {
		t.Fatalf("Run = %v, want nil", err)
	}
	var sigErr *SignalError
	if c, _ := cause.Load().(error); !errors.As(c, &sigErr) || sigErr.Signal != syscall.SIGUSR1 {
		t.Fatalf("task cause = %v, want SignalError(SIGUSR1)", cause.Load())
	}
}

func TestTaskErrorStopsOthers(t *testing.T) {
	boom := errors.New("boom")
	var cause atomic.Value
	started := make(chan struct{}, 1)
	done := runAsync(context.Background(), opts(time.Second),
		blocking("steady", started, &cause),
		Task{Name: "failing", Run: func(ctx context.Context) error { <-started; return boom }},
	)
	err := waitDone(t, done)
	if !errors.Is(err, boom) {
		t.Fatalf("Run = %v, want boom", err)
	}
	if !strings.Contains(err.Error(), "task failing") {
		t.Fatalf("error %q does not name the task", err)
	}
	if c, _ := cause.Load().(error); !errors.Is(c, boom) {
		t.Fatalf("other task cause = %v, want boom", c)
	}
}

func TestUnexpectedCleanExitIsReported(t *testing.T) {
	done := runAsync(context.Background(), opts(time.Second),
		blocking("steady", nil, nil),
		Task{Name: "quitter", Run: func(context.Context) error { return nil }},
	)
	if err := waitDone(t, done); !errors.Is(err, ErrTaskExited) {
		t.Fatalf("Run = %v, want ErrTaskExited", err)
	}
}

func TestShutdownDeadline(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	release := make(chan struct{})
	defer close(release)
	started := make(chan struct{})
	stubborn := Task{Name: "stubborn", Run: func(context.Context) error {
		close(started)
		<-release // ignores cancellation
		return nil
	}}
	done := runAsync(ctx, opts(50*time.Millisecond), stubborn)
	<-started
	begin := time.Now()
	cancel()
	err := waitDone(t, done)
	if !errors.Is(err, ErrShutdownTimeout) {
		t.Fatalf("Run = %v, want ErrShutdownTimeout", err)
	}
	if elapsed := time.Since(begin); elapsed > 2*time.Second {
		t.Fatalf("deadline not enforced promptly: %s", elapsed)
	}
}

func TestPanicBecomesError(t *testing.T) {
	done := runAsync(context.Background(), opts(time.Second),
		blocking("steady", nil, nil),
		Task{Name: "panicky", Run: func(context.Context) error { panic("bad state") }},
	)
	err := waitDone(t, done)
	if err == nil || !strings.Contains(err.Error(), "panic: bad state") {
		t.Fatalf("Run = %v, want panic error", err)
	}
}

func TestInvalidOptions(t *testing.T) {
	ok := blocking("ok", nil, nil)
	cases := map[string]func() error{
		"zero timeout": func() error { return Run(context.Background(), Options{Logger: discard}, ok) },
		"no tasks":     func() error { return Run(context.Background(), opts(time.Second)) },
		"unnamed":      func() error { return Run(context.Background(), opts(time.Second), Task{Run: ok.Run}) },
		"nil run":      func() error { return Run(context.Background(), opts(time.Second), Task{Name: "x"}) },
	}
	for name, fn := range cases {
		if err := fn(); err == nil {
			t.Errorf("%s: want error", name)
		}
	}
}

func TestCanceledDuringStartup(t *testing.T) {
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	live := context.Background()
	startErr := errors.New("dial: context canceled")
	for name, tc := range map[string]struct {
		ctx     context.Context
		running bool
		err     error
		want    bool
	}{
		"startup error after stop signal": {canceled, false, startErr, true},
		"startup error without signal":    {live, false, startErr, false},
		"no error":                        {canceled, false, nil, false},
		"run error after stop signal":     {canceled, true, ErrShutdownTimeout, false},
		"run error":                       {live, true, ErrTaskExited, false},
	} {
		if got := CanceledDuringStartup(tc.ctx, tc.running, tc.err); got != tc.want {
			t.Errorf("%s: got %v, want %v", name, got, tc.want)
		}
	}
}
