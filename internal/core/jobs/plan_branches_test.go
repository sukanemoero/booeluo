package jobs

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func branchPlan() Plan {
	return Plan{Version: "s1-test-v1", Steps: []StepSpec{
		{Name: "ingestion", MaxAttempts: 3},
		{Name: "attributes", DependsOn: []string{"ingestion"}, MaxAttempts: 3},
		{Name: "detect", DependsOn: []string{"ingestion"}, Optional: true, MaxAttempts: 2, FanOut: &FanOutSpec{
			Kind: BranchRegion, MaxChildren: 8, ChildrenOptional: true,
			Child: ChildTemplate{Name: "region_embedding", ProfileID: "emb-v1", MaxAttempts: 2}}},
		{Name: "region_merge", DependsOn: []string{"ingestion"}, OptionalDependsOn: []string{"detect"},
			FanIn: "detect", Optional: true, MaxAttempts: 1},
		{Name: "snapshot", DependsOn: []string{"attributes"}, OptionalDependsOn: []string{"region_merge"}, MaxAttempts: 1},
	}}
}

func TestBranchPlanValid(t *testing.T) {
	p := branchPlan()
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	doc, err := p.Document()
	if err != nil {
		t.Fatal(err)
	}
	back, err := ParseDocument(doc)
	if err != nil {
		t.Fatal(err)
	}
	doc2, err := back.Document()
	if err != nil || string(doc2) != string(doc) {
		t.Fatalf("round trip differs:\n%s\n%s (%v)", doc, doc2, err)
	}
	b := ProfileBindings(p.Steps)
	if b["detect/region_embedding"] != "emb-v1" || len(b) != 1 {
		t.Fatalf("bindings = %v", b)
	}
	if _, err := (JobRequest{AssetID: "a", AssetRevision: 1, PlanVersion: p.Version, ProfileBindings: b}).Hash(); err != nil {
		t.Fatalf("child binding rejected by the request hash: %v", err)
	}
	nj, err := p.NewJob(Submission{Principal: "p", Scope: "s", IdempotencyKey: "k", AssetID: "a", AssetRevision: 1})
	if err != nil {
		t.Fatal(err)
	}
	nj.Steps[2].FanOut.MaxChildren = 1
	nj.Steps[3].OptionalDependsOn[0] = "x"
	if p.Steps[2].FanOut.MaxChildren != 8 || p.Steps[3].OptionalDependsOn[0] != "detect" {
		t.Fatal("NewJob shares step slices/pointers with the plan")
	}
}

func TestExistingPlansUnchanged(t *testing.T) {
	for _, v := range []string{P0PlanVersion, P1StoragePlanVersion, P1StorageMetadataPlanVersion, P1MetadataRefreshPlanVersion} {
		p, err := PlanByVersion(v)
		if err != nil {
			t.Fatal(err)
		}
		doc, err := p.Document()
		if err != nil {
			t.Fatal(err)
		}
		for _, k := range []string{"optional", "fan_out", "fan_in"} {
			if strings.Contains(string(doc), k) {
				t.Errorf("%s document gained %q: %s", v, k, doc)
			}
		}
		back, err := ParseDocument(doc)
		if err != nil {
			t.Fatalf("%s: %v", v, err)
		}
		if len(back.Steps) != len(p.Steps) || back.Version != v {
			t.Fatalf("%s: parsed %+v", v, back)
		}
	}
	// The P0 request hash still only covers the static binding.
	if b := ProfileBindings(P0EmbeddingPlan().Steps); len(b) != 1 || b[P0EmbeddingStep] != P0EmbeddingProfileID {
		t.Fatalf("P0 bindings = %v", b)
	}
	if _, err := ParseDocument([]byte(`{"version":"x","steps":[],"extra":1}`)); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("unknown field accepted: %v", err)
	}
}

func TestBranchPlanInvalid(t *testing.T) {
	for name, mut := range map[string]func(p *Plan){
		"required dep on optional": func(p *Plan) { p.Steps[4].DependsOn = append(p.Steps[4].DependsOn, "detect") },
		"optional dep unknown":     func(p *Plan) { p.Steps[4].OptionalDependsOn = []string{"later"} },
		"optional dep also required": func(p *Plan) {
			p.Steps[1].OptionalDependsOn = []string{"ingestion"}
		},
		"fan-in not a fan-out":    func(p *Plan) { p.Steps[4].FanIn = "attributes" },
		"fan-in not a dependency": func(p *Plan) { p.Steps[3].OptionalDependsOn = nil },
		"bad kind":                func(p *Plan) { p.Steps[2].FanOut.Kind = "everything" },
		"too many children":       func(p *Plan) { p.Steps[2].FanOut.MaxChildren = MaxFanOutChildren + 1 },
		"child collides":          func(p *Plan) { p.Steps[2].FanOut.Child.Name = "snapshot" },
		"child is parent":         func(p *Plan) { p.Steps[2].FanOut.Child.Name = "detect" },
		"child attempts":          func(p *Plan) { p.Steps[2].FanOut.Child.MaxAttempts = 0 },
		"child needs profile": func(p *Plan) {
			p.Steps[2].FanOut.Child = ChildTemplate{Name: P0EmbeddingStep, MaxAttempts: 1}
		},
	} {
		p := branchPlan()
		p.Steps = append([]StepSpec(nil), p.Steps...)
		for i := range p.Steps {
			p.Steps[i] = cloneStep(p.Steps[i])
		}
		mut(&p)
		if err := p.Validate(); !errors.Is(err, ErrInvalidArgument) {
			t.Errorf("%s: accepted (%v)", name, err)
		}
	}
	// Total steps including children are bounded.
	var steps []StepSpec
	for i := 0; i < 5; i++ {
		n := string(rune('a' + i))
		steps = append(steps, StepSpec{Name: "s" + n, MaxAttempts: 1, FanOut: &FanOutSpec{
			Kind: BranchTile, MaxChildren: MaxFanOutChildren, Child: ChildTemplate{Name: "c" + n, MaxAttempts: 1}}})
	}
	if err := ValidateSteps(steps); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("unbounded total accepted: %v", err)
	}
}

func TestBranchManifest(t *testing.T) {
	spec := *branchPlan().Steps[2].FanOut
	m := BranchManifest{JobID: "j", ParentStepID: "s", ParentStep: "detect", Kind: BranchRegion, Outcome: BranchExpanded,
		Children: []BranchChild{{Key: "r0001", InputRef: "a1"}, {Key: "r0002"}}, Attempt: 1, FencingToken: 3}
	if err := m.Validate(spec); err != nil {
		t.Fatal(err)
	}
	d := m.Digest()
	m2 := m
	m2.Children = []BranchChild{{Key: "r0002"}, {Key: "r0001", InputRef: "a1"}}
	if m2.Digest() == d {
		t.Error("digest ignores child order")
	}
	for name, mut := range map[string]func(m *BranchManifest){
		"kind":          func(m *BranchManifest) { m.Kind = BranchTile },
		"dup key":       func(m *BranchManifest) { m.Children[1].Key = "r0001" },
		"bad key":       func(m *BranchManifest) { m.Children[0].Key = "R 1" },
		"bad ref":       func(m *BranchManifest) { m.Children[0].InputRef = "has space" },
		"empty expand":  func(m *BranchManifest) { m.Children = nil },
		"children kept": func(m *BranchManifest) { m.Outcome = BranchEmpty },
		"too many": func(m *BranchManifest) {
			for i := 0; i < 8; i++ {
				m.Children = append(m.Children, BranchChild{Key: "x" + string(rune('a'+i))})
			}
		},
		"no fence": func(m *BranchManifest) { m.FencingToken = 0 },
	} {
		x := m
		x.Children = append([]BranchChild(nil), m.Children...)
		mut(&x)
		if err := x.Validate(spec); !errors.Is(err, ErrInvalidArgument) {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestFanInStatus(t *testing.T) {
	spec := FanOutSpec{Kind: BranchRegion, MaxChildren: 4}
	opt := spec
	opt.ChildrenOptional = true
	two := &BranchManifest{Outcome: BranchExpanded, Children: []BranchChild{{Key: "a"}, {Key: "b"}}}
	cases := []struct {
		m    *BranchManifest
		spec FanOutSpec
		st   []State
		want FanInState
	}{
		{nil, spec, nil, FanInWaitingManifest},
		{&BranchManifest{Outcome: BranchNotSelected}, spec, nil, FanInNotSelected},
		{&BranchManifest{Outcome: BranchEmpty}, spec, nil, FanInEmpty},
		{two, spec, []State{StateSucceeded}, FanInInconsistent},
		{two, spec, []State{StateSucceeded, StateRunning}, FanInPending},
		{two, spec, []State{StateSucceeded, StateSucceeded}, FanInComplete},
		{two, spec, []State{StateSucceeded, StateFailed}, FanInFailed},
		{two, opt, []State{StateCanceled, StateSucceeded}, FanInPartial},
	}
	for i, c := range cases {
		if got := FanInStatus(c.m, c.spec, c.st); got != c.want {
			t.Errorf("case %d: %s, want %s", i, got, c.want)
		}
	}
}

func TestFailureClasses(t *testing.T) {
	for _, c := range FailureClasses {
		want := CategoryPermanent
		if c == ClassTransient || c == ClassResourcePressure {
			want = CategoryTransient
		}
		if !c.Valid() || c.Category() != want || !c.DefaultNextAction().Valid() {
			t.Errorf("%s: category %s next %s", c, c.Category(), c.DefaultNextAction())
		}
	}
	if ClassAmbiguousExternalMutation.DefaultNextAction() != NextReconcile {
		t.Error("ambiguous mutation must reconcile")
	}
	if err := (Failure{Category: CategoryTransient, Code: "x", Class: ClassDataIntegrity}).Validate(); !errors.Is(err, ErrInvalidArgument) {
		t.Error("class/category mismatch accepted")
	}
	if err := (Failure{Category: CategoryTransient, Code: "x", Class: ClassResourcePressure}).Validate(); err != nil {
		t.Error(err)
	}
	if err := (Failure{Category: CategoryPermanent, Code: "x"}).Validate(); err != nil {
		t.Errorf("unclassified legacy failure rejected: %v", err)
	}
}

func TestSafeError(t *testing.T) {
	at := time.Now()
	e := SafeError{Code: "provider_timeout", Class: ClassTransient, Source: "provider.vision", Retryable: true, Attempt: 1,
		NextAction: NextRetryScheduled, NextRetryAt: &at, OccurredAt: at, Message: "the provider did not answer in time"}
	if err := e.Validate(); err != nil {
		t.Fatal(err)
	}
	for name, mut := range map[string]func(e *SafeError){
		"retryable permanent": func(e *SafeError) { e.Class = ClassInvalidInput },
		"retry without time":  func(e *SafeError) { e.NextRetryAt = nil },
		"bad source":          func(e *SafeError) { e.Source = "Provider Vision" },
		"url in message":      func(e *SafeError) { e.Message = "GET https://api.example/v1 failed" },
		"path in message":     func(e *SafeError) { e.Message = "open /var/lib/booeluo/x: denied" },
		"secret in message":   func(e *SafeError) { e.Message = "invalid api_key" },
		"bad trace":           func(e *SafeError) { e.TraceID = "nope" },
	} {
		x := e
		mut(&x)
		if err := x.Validate(); !errors.Is(err, ErrInvalidArgument) {
			t.Errorf("%s: accepted", name)
		}
	}
	for _, unsafe := range []string{"C:\\temp\\x", "see ~/secrets", "bearer abc", "line\nbreak", strings.Repeat("x", MaxSafeMessageLen+1)} {
		if SafeMessage(unsafe) == unsafe {
			t.Errorf("unsafe message passed: %q", unsafe)
		}
	}
	if m := "rate limited; retry in 30s (ratio 3/2)"; SafeMessage(m) != m {
		t.Errorf("safe message replaced: %q", m)
	}
}

func TestProfileExtension(t *testing.T) {
	legacy := Profile{ID: "mock-embedding-v1", Capability: CapabilityEmbedding, Provider: "mock", Model: "sha256-mock",
		ModelRevision: "1", Dimension: 8, PreprocessingFingerprint: "raw-bytes-v1"}
	if legacy.Fingerprint() != RequestHash("profile.v1", "mock-embedding-v1", "embedding", "mock", "sha256-mock", "1", "8", "raw-bytes-v1") {
		t.Fatal("legacy profile fingerprint changed")
	}
	params, err := CanonicalParams(map[string]any{"reasoning": false, "dimensions": 1536})
	if err != nil || params != `{"dimensions":1536,"reasoning":false}` {
		t.Fatalf("params = %q, %v", params, err)
	}
	ext := legacy
	ext.Connection, ext.ContractVersion, ext.Params = "openrouter", "openai-embeddings.v1", params
	if err := ext.Validate(); err != nil {
		t.Fatal(err)
	}
	if ext.Fingerprint() == legacy.Fingerprint() {
		t.Error("extension fields not fingerprinted")
	}
	vision := Profile{ID: "vision-v1", Capability: CapabilityVision, Provider: "openrouter", Model: "m", ModelRevision: "r",
		PreprocessingFingerprint: "whole.v1"}
	if err := vision.Validate(); err != nil {
		t.Fatal(err)
	}
	for name, mut := range map[string]func(p *Profile){
		"vision dimension":   func(p *Profile) { p.Dimension = 8 },
		"unknown capability": func(p *Profile) { p.Capability = "chat" },
		"bad connection":     func(p *Profile) { p.Connection = "Open Router" },
		"non-canonical json": func(p *Profile) { p.Params = `{ "a": 1 }` },
		"params not object":  func(p *Profile) { p.Params = `[1]` },
		"bad contract":       func(p *Profile) { p.ContractVersion = "has space" },
	} {
		x := vision
		mut(&x)
		if err := x.Validate(); !errors.Is(err, ErrInvalidArgument) {
			t.Errorf("%s: accepted", name)
		}
	}
}
