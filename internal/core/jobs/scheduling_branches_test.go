package jobs

import (
	"slices"
	"testing"
)

func TestAggregateOutcomesOptional(t *testing.T) {
	cases := []struct {
		in   []StepOutcome
		want State
	}{
		{[]StepOutcome{{State: StateSucceeded}, {State: StateFailed, Optional: true}}, StateSucceeded},
		{[]StepOutcome{{State: StateSucceeded}, {State: StateFailed}}, StateFailed},
		{[]StepOutcome{{State: StatePending}, {State: StateFailed, Optional: true}}, StateRunning},
		{[]StepOutcome{{State: StateSucceeded}, {State: StateCanceled, Optional: true, Code: CodeDependencyFailed}}, StateSucceeded},
		// A job cancel keeps its meaning for optional steps.
		{[]StepOutcome{{State: StateCanceled}, {State: StateCanceled, Optional: true}}, StateCanceled},
		{[]StepOutcome{{State: StateSucceeded}, {State: StateSuperseded, Optional: true}}, StateSuperseded},
		{nil, StatePending},
	}
	for i, c := range cases {
		if got := AggregateOutcomes(c.in); got != c.want {
			t.Errorf("%d: AggregateOutcomes = %s, want %s", i, got, c.want)
		}
	}
	// Without optional steps it equals Aggregate.
	for _, s := range States {
		if AggregateOutcomes([]StepOutcome{{State: s}, {State: StateSucceeded}}) != Aggregate([]State{s, StateSucceeded}) {
			t.Errorf("differs from Aggregate for %s", s)
		}
	}
}

func branchSteps() []Step {
	return []Step{
		{ID: "b", Name: "base", State: StateSucceeded},
		{ID: "r", Name: "region", DependsOn: []string{"base"}, State: StateSucceeded},
		{ID: "x", Name: "extra", DependsOn: []string{"base"}, State: StateRunning, Optional: true},
		{ID: "m", Name: "merge", DependsOn: []string{"region"}, OptionalDependsOn: []string{"extra"}, FanInOf: "region", State: StatePending},
		{ID: "c1", Name: "crop", DependsOn: []string{"region"}, ParentStepID: "r", BranchKey: "a", State: StateSucceeded},
		{ID: "c2", Name: "crop", DependsOn: []string{"region"}, ParentStepID: "r", BranchKey: "b", State: StateRunning},
	}
}

func TestReadyFanInAndOptional(t *testing.T) {
	br := map[string]BranchState{"r": {Outcome: BranchExpanded, ChildCount: 2, ChildrenOptional: true}}
	st := branchSteps()
	if Ready(st[3], st, br) {
		t.Fatal("ready while optional dep and child run")
	}
	st[2].State = StateFailed // optional dep terminal
	if Ready(st[3], st, br) {
		t.Fatal("ready while a child runs")
	}
	st[5].State = StateFailed
	if !Ready(st[3], st, br) {
		t.Fatal("not ready with optional children terminal")
	}
	req := map[string]BranchState{"r": {Outcome: BranchExpanded, ChildCount: 2}}
	if Ready(st[3], st, req) {
		t.Fatal("ready although a required child failed")
	}
	if Ready(st[3], st, nil) {
		t.Fatal("ready without a manifest")
	}
	bad := map[string]BranchState{"r": {Outcome: BranchExpanded, ChildCount: 3, ChildrenOptional: true}}
	if Ready(st[3], st, bad) {
		t.Fatal("ready with a child count mismatch")
	}
}

func TestSettleJobFanIn(t *testing.T) {
	st := branchSteps()
	st[2].State = StateSucceeded
	st[5].State = StateFailed
	req := map[string]BranchState{"r": {Outcome: BranchExpanded, ChildCount: 2}}
	got := SettleJob(st, req)
	if len(got) != 1 || got[0].StepID != "m" || got[0].To != StateCanceled || got[0].Code != CodeDependencyFailed {
		t.Fatalf("SettleJob = %+v", got)
	}
	// Optional children: nothing to settle.
	if got := SettleJob(st, map[string]BranchState{"r": {Outcome: BranchExpanded, ChildCount: 2, ChildrenOptional: true}}); len(got) != 0 {
		t.Fatalf("optional children settled: %+v", got)
	}
	// Missing manifest or count mismatch: fan_in_inconsistent.
	for _, br := range []map[string]BranchState{nil, {"r": {Outcome: BranchExpanded, ChildCount: 1, ChildrenOptional: true}}} {
		got := SettleJob(st, br)
		if len(got) != 1 || got[0].To != StateFailed || got[0].Code != CodeFanInInconsistent {
			t.Fatalf("SettleJob(%v) = %+v", br, got)
		}
	}
	// SettleDependents ignores fan-in.
	if got := SettleDependents(st); len(got) != 0 {
		t.Fatalf("SettleDependents = %+v", got)
	}
}

func TestSettleOptionalDepNeverSettles(t *testing.T) {
	st := []Step{
		{ID: "a", Name: "a", State: StateFailed, Optional: true},
		{ID: "b", Name: "b", OptionalDependsOn: []string{"a"}, State: StatePending},
		{ID: "c", Name: "c", DependsOn: []string{"a"}, State: StatePending, Optional: true},
	}
	got := SettleDependents(st)
	if len(got) != 1 || got[0].StepID != "c" {
		t.Fatalf("settle = %+v", got)
	}
	if !Ready(st[1], st, nil) {
		t.Fatal("optional dependency outcome should not block")
	}
}

func TestSettleChildrenKeyedByID(t *testing.T) {
	// Two pending children with the same name must both settle.
	st := []Step{
		{ID: "p", Name: "region", State: StateFailed},
		{ID: "c1", Name: "crop", DependsOn: []string{"region"}, ParentStepID: "p", BranchKey: "a", State: StatePending},
		{ID: "c2", Name: "crop", DependsOn: []string{"region"}, ParentStepID: "p", BranchKey: "b", State: StatePending},
	}
	if got := SettleDependents(st); len(got) != 2 {
		t.Fatalf("settle = %+v", got)
	}
}

func TestMissingEvidence(t *testing.T) {
	st := []Step{
		{Name: "a", State: StateSucceeded, Optional: true},
		{Name: "b", State: StateFailed, Optional: true},
		{Name: "c", State: StateFailed},
		{Name: "d", State: StateCanceled, Optional: true, ErrorCode: CodeDependencyFailed},
	}
	if got := MissingEvidence(st); !slices.Equal(got, []string{"b", "d"}) {
		t.Fatalf("missing = %v", got)
	}
}

func TestP2SemanticPlan(t *testing.T) {
	p := P2SemanticPlan()
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	doc, err := p.Document()
	if err != nil {
		t.Fatal(err)
	}
	back, err := ParseDocument(doc)
	if err != nil || back.Version != P2SemanticPlanVersion || len(back.Steps) != len(p.Steps) {
		t.Fatalf("round trip = %+v, %v", back, err)
	}
	got, err := PlanByVersion(P2SemanticPlanVersion)
	if err != nil || got.Version != P2SemanticPlanVersion {
		t.Fatal(err)
	}
	if !StoresPermanently(P2SemanticPlanVersion) || !AcquiresMetadata(P2SemanticPlanVersion) || !IsUploadPlan(P2SemanticPlanVersion) ||
		!PlanAcceptsSource(P2SemanticPlanVersion, SourceStagedUpload) || PlanAcceptsSource(P2SemanticPlanVersion, SourceFixture) {
		t.Fatal("p2 plan predicates")
	}
	snap, _ := p.StepByName(P2SnapshotStep)
	if snap.Optional || !slices.Contains(snap.OptionalDependsOn, P2VisionStep) || !slices.Equal(snap.DependsOn, []string{P2AttributesStep}) {
		t.Fatalf("snapshot = %+v", snap)
	}
	for _, name := range []string{P2VisionStep, P2EmbedImageStep, P2IndexStep, P1MetadataStep} {
		if s, _ := p.StepByName(name); !s.Optional {
			t.Errorf("%s must be optional", name)
		}
	}
	if s, _ := p.StepByName(P2AttributesStep); s.Optional {
		t.Error("attributes must be required")
	}
	// The existing plans keep their documents (no extension fields).
	d1, _ := P1StorageMetadataPlan().Document()
	if string(d1) != `{"version":"p1-storage-v2","steps":[{"name":"ingestion","depends_on":[],"max_attempts":8},{"name":"metadata","depends_on":["ingestion"],"max_attempts":6}]}` {
		t.Fatalf("p1-storage-v2 document changed: %s", d1)
	}
}
