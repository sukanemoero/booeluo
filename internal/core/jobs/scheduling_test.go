package jobs

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestP0Plan(t *testing.T) {
	p := P0EmbeddingPlan()
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	if p.Version != "p0-embedding-v1" || len(p.Steps) != 1 || p.Steps[0].Name != "embedding" ||
		p.Steps[0].ProfileID != "mock-embedding-v1" || p.Steps[0].MaxAttempts != P0EmbeddingMaxAttempts {
		t.Fatalf("plan = %+v", p)
	}
	doc, err := p.Document()
	if err != nil {
		t.Fatal(err)
	}
	want := `{"version":"p0-embedding-v1","steps":[{"name":"embedding","depends_on":[],"profile_id":"mock-embedding-v1","max_attempts":3}]}`
	if string(doc) != want {
		t.Fatalf("document = %s", doc)
	}
	// Each call returns an independent value (fixed plan, no shared state).
	q := P0EmbeddingPlan()
	q.Steps[0].MaxAttempts = 9
	if P0EmbeddingPlan().Steps[0].MaxAttempts != P0EmbeddingMaxAttempts {
		t.Fatal("P0 plan is shared mutable state")
	}

	sub := Submission{Principal: "dev", Scope: "POST/v1/jobs", IdempotencyKey: "k-1",
		AssetID: "6f1c8a52-3c1e-4d55-9a57-2b0f8d4e8a11", AssetRevision: 1, TraceID: "0b8a3c2e-1f4d-4e6a-9b7c-5d2e1f0a3b4c"}
	nj, err := p.NewJob(sub)
	if err != nil {
		t.Fatal(err)
	}
	wantHash, _ := JobRequest{AssetID: sub.AssetID, AssetRevision: 1, PlanVersion: P0PlanVersion,
		ProfileBindings: map[string]string{"embedding": "mock-embedding-v1"}}.Hash()
	if nj.RequestHash != wantHash || nj.PlanVersion != P0PlanVersion || string(nj.Plan) != want ||
		nj.TraceID != sub.TraceID || !reflect.DeepEqual(nj.Steps, p.Steps) {
		t.Fatalf("new job = %+v", nj)
	}
	nj.Steps[0].Name = "changed"
	if p.Steps[0].Name != "embedding" {
		t.Fatal("NewJob shares the plan's steps")
	}

	bad := sub
	bad.TraceID = "NOT-A-UUID"
	if _, err := p.NewJob(bad); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("bad trace id: %v", err)
	}
	bad = sub
	bad.AssetRevision = 0
	if _, err := p.NewJob(bad); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("bad revision: %v", err)
	}
}

func TestPlanValidation(t *testing.T) {
	// A synthetic multi-step plan: the same builder handles dependencies.
	multi := Plan{Version: "synthetic-v1", Steps: []StepSpec{
		{Name: "decode", MaxAttempts: 2},
		{Name: "thumbnail", DependsOn: []string{"decode"}, MaxAttempts: 1},
		{Name: "embedding", DependsOn: []string{"decode", "thumbnail"}, ProfileID: "mock-embedding-v1", MaxAttempts: 3},
	}}
	doc, err := multi.Document()
	if err != nil {
		t.Fatal(err)
	}
	var parsed planDocument
	if err := json.Unmarshal(doc, &parsed); err != nil || len(parsed.Steps) != 3 ||
		!reflect.DeepEqual(parsed.Steps[2].DependsOn, []string{"decode", "thumbnail"}) {
		t.Fatalf("document = %s (%v)", doc, err)
	}
	for name, p := range map[string]Plan{
		"bad version":          {Version: "Bad Version", Steps: multi.Steps},
		"no steps":             {Version: "v1"},
		"forward dependency":   {Version: "v1", Steps: []StepSpec{{Name: "a", DependsOn: []string{"b"}, MaxAttempts: 1}, {Name: "b", MaxAttempts: 1}}},
		"embedding no profile": {Version: "v1", Steps: []StepSpec{{Name: "embedding", MaxAttempts: 1}}},
	} {
		if err := p.Validate(); !errors.Is(err, ErrInvalidArgument) {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := p.Document(); err == nil {
			t.Errorf("%s: document built", name)
		}
	}
}

func TestTraceIDValidation(t *testing.T) {
	if !ValidTraceID("0b8a3c2e-1f4d-4e6a-9b7c-5d2e1f0a3b4c") || ValidTraceID("0B8A3C2E-1F4D-4E6A-9B7C-5D2E1F0A3B4C") || ValidTraceID("") {
		t.Fatal("trace id validation")
	}
	nj, _ := P0EmbeddingPlan().NewJob(Submission{Principal: "p", Scope: "s", IdempotencyKey: "k",
		AssetID: "6f1c8a52-3c1e-4d55-9a57-2b0f8d4e8a11", AssetRevision: 1})
	if err := nj.Validate(); err != nil || nj.TraceID != "" {
		t.Fatalf("empty trace id must be allowed (database assigns one): %v", err)
	}
	nj.TraceID = "x"
	if err := nj.Validate(); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("invalid trace id accepted: %v", err)
	}
}

func step(name string, state State, code string, deps ...string) Step {
	return Step{ID: "id-" + name, Name: name, State: state, ErrorCode: code, DependsOn: deps}
}

func TestSettleDependents(t *testing.T) {
	tests := []struct {
		name  string
		steps []Step
		want  []Settlement
	}{
		{"nothing blocked", []Step{step("a", StateRunning, ""), step("b", StatePending, "", "a")}, nil},
		{"dependency succeeded", []Step{step("a", StateSucceeded, ""), step("b", StatePending, "", "a")}, nil},
		{"failed chain carries root cause", []Step{
			step("c", StatePending, "", "b"), // declared order does not matter
			step("a", StateFailed, "x"),
			step("b", StatePending, "", "a"),
		}, []Settlement{
			{StepID: "id-b", Step: "b", To: StateCanceled, Code: CodeDependencyFailed},
			{StepID: "id-c", Step: "c", To: StateCanceled, Code: CodeDependencyFailed},
		}},
		{"canceled dependency", []Step{step("a", StateCanceled, ""), step("b", StatePending, "", "a")},
			[]Settlement{{StepID: "id-b", Step: "b", To: StateCanceled, Code: CodeDependencyCanceled}}},
		{"superseded dependency", []Step{step("a", StateSuperseded, CodeInputInvalidated), step("b", StatePending, "", "a"), step("c", StatePending, "", "b")},
			[]Settlement{
				{StepID: "id-b", Step: "b", To: StateSuperseded, Code: CodeInputInvalidated},
				{StepID: "id-c", Step: "c", To: StateSuperseded, Code: CodeInputInvalidated},
			}},
		{"failure wins over cancel and supersede", []Step{
			step("a", StateCanceled, ""), step("s", StateSuperseded, ""), step("f", StateFailed, ""),
			step("d", StatePending, "", "a", "s", "f"),
		}, []Settlement{{StepID: "id-d", Step: "d", To: StateCanceled, Code: CodeDependencyFailed}}},
		{"one dependency still running", []Step{
			step("a", StateFailed, ""), step("b", StateRunning, ""), step("c", StatePending, "", "b"),
		}, nil},
		{"non-pending steps untouched", []Step{step("a", StateFailed, ""), step("b", StateQueued, "", "a")}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := SettleDependents(tt.steps)
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("got %+v, want %+v", got, tt.want)
			}
			for _, s := range got {
				if !CanTransition(StatePending, s.To) {
					t.Errorf("illegal settlement pending -> %s", s.To)
				}
			}
		})
	}
	if !DependenciesSucceeded(step("b", StatePending, "", "a"), []Step{step("a", StateSucceeded, "")}) ||
		DependenciesSucceeded(step("b", StatePending, "", "a"), []Step{step("a", StateRunning, "")}) ||
		!DependenciesSucceeded(step("a", StatePending, ""), nil) {
		t.Fatal("DependenciesSucceeded")
	}
}

func TestCanRetryReset(t *testing.T) {
	for _, tt := range []struct {
		s    Step
		want bool
	}{
		{step("a", StateFailed, "provider_timeout"), true},
		{step("a", StateFailed, CodeRedispatchExhausted), true},
		{step("a", StateCanceled, CodeDependencyFailed), true},
		{step("a", StateCanceled, CodeDependencyCanceled), true},
		{step("a", StateCanceled, ""), false}, // canceled by a cancel request
		{step("a", StateSucceeded, ""), false},
		{step("a", StateSuperseded, CodeInputInvalidated), false},
		{step("a", StatePending, ""), false},
		{step("a", StateRunning, ""), false},
	} {
		if got := CanRetryReset(tt.s); got != tt.want {
			t.Errorf("CanRetryReset(%s/%q) = %v", tt.s.State, tt.s.ErrorCode, got)
		}
	}
}

func TestRedispatchPolicy(t *testing.T) {
	p := RedispatchPolicy{StaleAfter: 10 * time.Minute, MaxRedispatches: 2}
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []RedispatchPolicy{{}, {StaleAfter: time.Minute, MaxRedispatches: -1},
		{StaleAfter: time.Minute, MaxRedispatches: MaxRedispatches + 1}, {StaleAfter: 25 * time.Hour}} {
		if err := bad.Validate(); !errors.Is(err, ErrInvalidArgument) {
			t.Errorf("Validate(%+v) = %v", bad, err)
		}
	}
	for n, want := range map[int]time.Duration{-1: 10 * time.Minute, 0: 10 * time.Minute, 1: 20 * time.Minute,
		4: 160 * time.Minute, 9: 160 * time.Minute} {
		if got := p.StaleThreshold(n); got != want {
			t.Errorf("StaleThreshold(%d) = %s, want %s", n, got, want)
		}
	}

	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	ago := func(d time.Duration) *time.Time { t := now.Add(-d); return &t }
	base := DispatchState{DispatchedAt: now.Add(-time.Hour), Attempt: 0, MaxAttempts: 3}
	tests := []struct {
		name   string
		mod    func(*DispatchState)
		action DispatchAction
		reason string
	}{
		{"pending row waits", func(d *DispatchState) { d.Outbox = OutboxPending }, DispatchWait, ""},
		{"dead row redispatched at once", func(d *DispatchState) { d.Outbox = OutboxDead; d.DispatchedAt = now }, DispatchRedispatch, RedispatchReasonDead},
		{"fresh publish waits", func(d *DispatchState) { d.Outbox = OutboxPublished; d.PublishedAt = ago(9 * time.Minute) }, DispatchWait, ""},
		{"stale publish redispatched", func(d *DispatchState) { d.Outbox = OutboxPublished; d.PublishedAt = ago(10 * time.Minute) }, DispatchRedispatch, RedispatchReasonStale},
		{"threshold doubles per redispatch", func(d *DispatchState) {
			d.Outbox, d.PublishedAt, d.RedispatchCount = OutboxPublished, ago(15*time.Minute), 1
		}, DispatchWait, ""},
		{"missing row judged by dispatch time", func(d *DispatchState) { d.Outbox = OutboxMissing }, DispatchRedispatch, RedispatchReasonMissing},
		{"budget exhausted", func(d *DispatchState) { d.Outbox, d.RedispatchCount = OutboxDead, 2 }, DispatchExhausted, RedispatchReasonDead},
		{"attempts exhausted", func(d *DispatchState) { d.Outbox, d.Attempt = OutboxDead, 3 }, DispatchExhausted, RedispatchReasonDead},
		{"published without time uses dispatch time", func(d *DispatchState) { d.Outbox = OutboxPublished }, DispatchRedispatch, RedispatchReasonStale},
	}
	for _, tt := range tests {
		d := base
		tt.mod(&d)
		action, reason := p.Decide(d, now)
		if action != tt.action || reason != tt.reason {
			t.Errorf("%s: Decide = %v %q, want %v %q", tt.name, action, reason, tt.action, tt.reason)
		}
	}
	zero := RedispatchPolicy{StaleAfter: time.Minute}
	if a, _ := zero.Decide(DispatchState{Outbox: OutboxDead, MaxAttempts: 1}, now); a != DispatchExhausted {
		t.Errorf("zero budget: %v", a)
	}
	if !strings.Contains(CodeRedispatchExhausted, "redispatch") || !validCode(CodeRedispatchExhausted) ||
		!validCode(CodeDependencyFailed) || !validCode(CodeDependencyCanceled) || !validCode(CodeInputInvalidated) {
		t.Fatal("error codes must match the persisted code format")
	}
}
