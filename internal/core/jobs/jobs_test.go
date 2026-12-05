package jobs

import (
	"errors"
	"math"
	"strings"
	"testing"
	"time"
)

func TestTransitionTable(t *testing.T) {
	legal := map[[2]State]bool{
		{StatePending, StateQueued}:           true,
		{StatePending, StateCanceled}:         true,
		{StateQueued, StateRunning}:           true,
		{StateQueued, StateCanceled}:          true,
		{StateRunning, StateSucceeded}:        true,
		{StateRunning, StateRetryWait}:        true,
		{StateRunning, StateFailed}:           true,
		{StateRunning, StateCancelRequested}:  true,
		{StateRunning, StateSuperseded}:       true,
		{StateRetryWait, StateQueued}:         true,
		{StateRetryWait, StateCanceled}:       true,
		{StateCancelRequested, StateCanceled}: true,
	}
	for _, from := range States {
		for _, to := range States {
			want := legal[[2]State{from, to}]
			if got := CanTransition(from, to); got != want {
				t.Errorf("CanTransition(%s, %s) = %v, want %v", from, to, got, want)
			}
			err := CheckTransition(from, to)
			if want != (err == nil) {
				t.Errorf("CheckTransition(%s, %s) = %v", from, to, err)
			}
			if err != nil && !errors.Is(err, ErrInvalidTransition) {
				t.Errorf("CheckTransition error does not wrap ErrInvalidTransition: %v", err)
			}
		}
	}
	if CanTransition("bogus", StateQueued) || State("bogus").Valid() {
		t.Error("unknown state accepted")
	}
}

func TestTerminalAndLeased(t *testing.T) {
	for _, s := range States {
		if !s.Valid() {
			t.Errorf("%s not valid", s)
		}
		wantTerminal := s == StateSucceeded || s == StateFailed || s == StateCanceled || s == StateSuperseded
		if s.Terminal() != wantTerminal {
			t.Errorf("%s.Terminal() = %v", s, s.Terminal())
		}
		if s.Terminal() && len(transitions[s]) != 0 {
			t.Errorf("terminal state %s has outgoing transitions", s)
		}
		if s.Leased() != (s == StateRunning || s == StateCancelRequested) {
			t.Errorf("%s.Leased() = %v", s, s.Leased())
		}
	}
}

func TestAggregate(t *testing.T) {
	tests := []struct {
		steps []State
		want  State
	}{
		{nil, StatePending},
		{[]State{StatePending}, StatePending},
		{[]State{StatePending, StatePending}, StatePending},
		{[]State{StateQueued, StatePending}, StateQueued},
		{[]State{StateRunning, StateQueued}, StateRunning},
		{[]State{StateRetryWait, StatePending}, StateRetryWait},
		{[]State{StateRunning, StateRetryWait}, StateRunning},
		{[]State{StateCancelRequested, StateRunning}, StateCancelRequested},
		{[]State{StateSucceeded}, StateSucceeded},
		{[]State{StateSucceeded, StateSucceeded}, StateSucceeded},
		{[]State{StateSucceeded, StatePending}, StateRunning},
		{[]State{StateFailed, StatePending}, StateFailed},
		{[]State{StateFailed, StateRunning}, StateRunning},
		{[]State{StateSucceeded, StateFailed}, StateFailed},
		{[]State{StateSucceeded, StateCanceled}, StateCanceled},
		{[]State{StateFailed, StateCanceled}, StateFailed},
		{[]State{StateSuperseded, StateSucceeded}, StateSuperseded},
		{[]State{StateCanceled, StateSuperseded}, StateCanceled},
	}
	for _, tc := range tests {
		if got := Aggregate(tc.steps); got != tc.want {
			t.Errorf("Aggregate(%v) = %s, want %s", tc.steps, got, tc.want)
		}
	}
}

func TestValidateVector(t *testing.T) {
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	tests := []struct {
		name string
		v    []float32
		dim  int
		ok   bool
	}{
		{"ok", []float32{0.1, -0.2, 0}, 3, true},
		{"dimension mismatch", []float32{1, 2}, 3, false},
		{"nan", []float32{1, nan, 0}, 3, false},
		{"inf", []float32{inf, 0, 0}, 3, false},
		{"zero", []float32{0, 0, 0}, 3, false},
		{"negative zero only", []float32{float32(math.Copysign(0, -1))}, 1, false},
		{"bad profile dimension", []float32{1}, 0, false},
		{"too large dimension", []float32{1}, MaxVectorDimension + 1, false},
	}
	for _, tc := range tests {
		err := ValidateVector(tc.v, tc.dim)
		if (err == nil) != tc.ok {
			t.Errorf("%s: err = %v", tc.name, err)
		}
		if err != nil && !errors.Is(err, ErrInvalidVector) {
			t.Errorf("%s: error does not wrap ErrInvalidVector", tc.name)
		}
	}
}

func TestRequestHash(t *testing.T) {
	a := RequestHash("ab", "c")
	if a == RequestHash("a", "bc") {
		t.Error("field boundaries are ambiguous")
	}
	if a != RequestHash("ab", "c") {
		t.Error("hash is not deterministic")
	}
	if RequestHash("x") == RequestHash("x", "") {
		t.Error("field count not bound")
	}
	if RequestHash() == RequestHash("") {
		t.Error("empty field not distinguished")
	}
}

func TestRetryPolicy(t *testing.T) {
	p := RetryPolicy{Base: time.Second, Max: 10 * time.Second}
	one := func() float64 { return 0.999999 }
	for attempt, wantCap := range map[int]time.Duration{1: time.Second, 2: 2 * time.Second, 3: 4 * time.Second, 4: 8 * time.Second, 5: 10 * time.Second, 50: 10 * time.Second} {
		if got := p.Delay(attempt, nil); got != wantCap {
			t.Errorf("Delay(%d, nil) = %s, want %s", attempt, got, wantCap)
		}
		if got := p.Delay(attempt, one); got > wantCap || got < wantCap*9/10 {
			t.Errorf("Delay(%d, ~1) = %s, cap %s", attempt, got, wantCap)
		}
		if got := p.Delay(attempt, func() float64 { return 0 }); got != 0 {
			t.Errorf("Delay(%d, 0) = %s", attempt, got)
		}
	}
	if got := p.Delay(3, func() float64 { return 7 }); got != 0 {
		t.Errorf("out-of-range jitter not clamped: %s", got)
	}
	if !ShouldRetry(CategoryTransient, 1, 3) || ShouldRetry(CategoryTransient, 3, 3) || ShouldRetry(CategoryPermanent, 1, 3) {
		t.Error("ShouldRetry wrong")
	}
}

func TestFailureValidate(t *testing.T) {
	ok := Failure{Category: CategoryTransient, Code: "provider_timeout", Message: "timed out"}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	bad := []Failure{
		{Category: "maybe", Code: "x"},
		{Category: CategoryPermanent, Code: ""},
		{Category: CategoryPermanent, Code: "Has Space"},
		{Category: CategoryPermanent, Code: strings.Repeat("a", MaxErrorCodeLen+1)},
		{Category: CategoryPermanent, Code: "x", Message: strings.Repeat("m", MaxErrorMessageLen+1)},
	}
	for _, f := range bad {
		if err := f.Validate(); !errors.Is(err, ErrInvalidArgument) {
			t.Errorf("Validate(%+v) = %v", f, err)
		}
	}
}

func TestValidateStorageRef(t *testing.T) {
	good := []string{"cat.png", "images/cat-01.png", "a/b/c_d.jpg"}
	for _, r := range good {
		if err := ValidateStorageRef(r); err != nil {
			t.Errorf("%q: %v", r, err)
		}
	}
	bad := []string{"", "/etc/passwd", "../x", "a/../../x", "a/./b", "./a", "a//b", "a/", ".hidden", "a/.git/x",
		`a\b`, "c:x", "a\x00b", "a\nb", strings.Repeat("a", MaxStorageRefLen+1)}
	for _, r := range bad {
		if err := ValidateStorageRef(r); !errors.Is(err, ErrInvalidArgument) {
			t.Errorf("%q accepted: %v", r, err)
		}
	}
}

func TestProfile(t *testing.T) {
	p := Profile{ID: "mock-embedding-v1", Capability: CapabilityEmbedding, Provider: "mock", Model: "sha256-mock",
		ModelRevision: "1", Dimension: 8, PreprocessingFingerprint: "raw-bytes-v1"}
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	q := p
	q.Dimension = 16
	if p.Fingerprint() == q.Fingerprint() {
		t.Error("fingerprint ignores dimension")
	}
	for _, mut := range []func(*Profile){
		func(p *Profile) { p.ID = "Bad ID" },
		func(p *Profile) { p.Capability = "chat" },
		func(p *Profile) { p.Model = "" },
		func(p *Profile) { p.Provider = "has space" },
		func(p *Profile) { p.Dimension = 0 },
		func(p *Profile) { p.Dimension = MaxVectorDimension + 1 },
	} {
		x := p
		mut(&x)
		if err := x.Validate(); !errors.Is(err, ErrInvalidArgument) {
			t.Errorf("invalid profile accepted: %+v", x)
		}
	}
}

func TestValidateSteps(t *testing.T) {
	ok := []StepSpec{{Name: "decode", MaxAttempts: 1}, {Name: "embedding", DependsOn: []string{"decode"}, ProfileID: "mock-embedding-v1", MaxAttempts: 3}}
	if err := ValidateSteps(ok); err != nil {
		t.Fatal(err)
	}
	bad := [][]StepSpec{
		nil,
		{{Name: "a", MaxAttempts: 0}},
		{{Name: "a", MaxAttempts: MaxMaxAttempts + 1}},
		{{Name: "A", MaxAttempts: 1}},
		{{Name: "a", MaxAttempts: 1}, {Name: "a", MaxAttempts: 1}},
		{{Name: "a", DependsOn: []string{"b"}, MaxAttempts: 1}, {Name: "b", MaxAttempts: 1}},
		{{Name: "a", DependsOn: []string{"a"}, MaxAttempts: 1}},
		{{Name: "a", MaxAttempts: 1}, {Name: "b", DependsOn: []string{"a", "a"}, MaxAttempts: 1}},
		{{Name: "a", ProfileID: "Bad", MaxAttempts: 1}},
	}
	for _, s := range bad {
		if err := ValidateSteps(s); !errors.Is(err, ErrInvalidArgument) {
			t.Errorf("ValidateSteps(%+v) = %v", s, err)
		}
	}
}

func TestNewJobValidate(t *testing.T) {
	j := NewJob{Principal: "dev", Scope: "POST/v1/jobs", IdempotencyKey: "k1", RequestHash: RequestHash("x"),
		AssetID: "00000000-0000-0000-0000-000000000001", AssetRevision: 1, PlanVersion: "p0-embedding-v1",
		Plan: []byte(`{"steps":["embedding"]}`), Steps: []StepSpec{{Name: "embedding", MaxAttempts: 3}}}
	if err := j.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, mut := range []func(*NewJob){
		func(j *NewJob) { j.Principal = "" },
		func(j *NewJob) { j.IdempotencyKey = "has space" },
		func(j *NewJob) { j.RequestHash = [32]byte{} },
		func(j *NewJob) { j.AssetRevision = 0 },
		func(j *NewJob) { j.Plan = []byte("{") },
		func(j *NewJob) { j.PlanVersion = "" },
		func(j *NewJob) { j.Steps = nil },
	} {
		x := j
		mut(&x)
		if err := x.Validate(); !errors.Is(err, ErrInvalidArgument) {
			t.Errorf("invalid job accepted: %v", err)
		}
	}
	if ValidateOwner("worker-1") != nil || ValidateOwner("") == nil {
		t.Error("ValidateOwner")
	}
	if ValidateLeaseDuration(time.Second) != nil || ValidateLeaseDuration(0) == nil || ValidateLeaseDuration(2*time.Hour) == nil {
		t.Error("ValidateLeaseDuration")
	}
}
