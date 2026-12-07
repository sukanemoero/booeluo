package writeback

import (
	"errors"
	"slices"
	"testing"
)

func TestSanitizeTag(t *testing.T) {
	ok := map[string]string{"blue_sky": "blue_sky", " Cloud ": "cloud", "k-on!": "k-on!", "(cosplay)": "(cosplay)",
		"don't": "don't", "1girl": "1girl", "a.b": "a.b"}
	for in, want := range ok {
		got, err := SanitizeTag(in)
		if err != nil || got != want {
			t.Errorf("SanitizeTag(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "rating:e", "rating:q", "source:http://x", "pool:1", "-pool:1", "parent:3", "child:4",
		"character:foo", "ambiguous:bar", "general:x", "-foo", "~foo", "+flag", "hold", "unhold", "show", "hide",
		"q", "s", "e", "tagme", "two words", "a\tb", "a,b", "50%", "wild*", "日本", "___", strings100()} {
		if _, err := SanitizeTag(in); !errors.Is(err, ErrUnsafeTag) {
			t.Errorf("SanitizeTag(%q) accepted", in)
		}
	}
}

func strings100() string {
	b := make([]byte, MaxTagLength+1)
	for i := range b {
		b[i] = 'a'
	}
	return string(b)
}

func TestReconcileClassification(t *testing.T) {
	r := Reconcile([]string{"m1", "m2"}, OpAdd, []string{"a", "b"}, []string{"a", "m1"})
	if !slices.Equal(r.Applied, []string{"a"}) || !slices.Equal(r.Missing, []string{"b"}) || !slices.Equal(r.UnexpectedRemovals, []string{"m2"}) {
		t.Fatalf("%+v", r)
	}
	r = Reconcile([]string{"m1", "x"}, OpRemove, []string{"x"}, []string{"m1"})
	if !slices.Equal(r.Applied, []string{"x"}) || len(r.UnexpectedRemovals) != 0 {
		t.Fatalf("%+v", r)
	}
}

func TestPlanNeverTouchesManualTags(t *testing.T) {
	pol := DefaultPolicy()
	pol.Semantic.AllowRemove = true
	in := PlanInput{
		Subject: Subject{AssetID: "a", Revision: 1, Generation: 1, Post: PostKey{"i", 1}},
		Post:    PostState{Tags: []string{"manual", "ours", "ours_kept"}, Change: 5},
		Ledger: PostLedger{Origins: map[string]Origin{"ours": {Tag: "ours", Domain: DomainSemantic, State: OriginPresent},
			"ours_kept": {Tag: "ours_kept", Domain: DomainSemantic, State: OriginPresent}}, Suppressed: map[string]string{"bad": SuppressOwnerRejected}},
		Desired: []Desired{{Domain: DomainSemantic, Tag: "ours_kept"}, {Domain: DomainSemantic, Tag: "bad"}, {Domain: DomainSemantic, Tag: "new"}},
		Policy:  pol, Mode: ModeReview,
	}
	res := Plan(in)
	var got []string
	for _, p := range res.Proposals {
		got = append(got, string(p.Op)+":"+p.Tag)
		if !slices.Equal(p.ExpectedTags, []string{"manual", "ours", "ours_kept"}) || p.ExpectedChange != 5 || p.AutoApprove {
			t.Fatalf("proposal %+v", p)
		}
	}
	if !slices.Equal(got, []string{"add:new", "remove:ours"}) {
		t.Fatalf("plan %v", got)
	}
	pol.Semantic.AllowRemove = false
	in.Policy = pol
	for _, p := range Plan(in).Proposals {
		if p.Op == OpRemove {
			t.Fatal("removal without AllowRemove")
		}
	}
}

func TestExpectationIgnoresOwnTags(t *testing.T) {
	o := map[string]Origin{"ours": {State: OriginPresent}}
	if !expectationHolds([]string{"m"}, []string{"m", "ours"}, o) {
		t.Fatal("own tag must not invalidate")
	}
	if expectationHolds([]string{"m"}, []string{"m", "manual2"}, o) || expectationHolds([]string{"m", "n"}, []string{"m"}, o) {
		t.Fatal("foreign change must invalidate")
	}
}

func TestOptionsValidation(t *testing.T) {
	for _, o := range []Options{
		{Mode: "auto"},
		{Mode: ModeGuardedAuto, Production: true},
		{Mode: ModeReview, Production: true, AllowUnguardedReviewedSend: true},
		{Mode: ModeExport, AllowUnguardedReviewedSend: true},
	} {
		o.defaults()
		if o.Validate() == nil {
			t.Errorf("accepted %+v", o)
		}
	}
	var o Options
	o.defaults()
	if o.Mode != ModeOff || o.Validate() != nil || o.Policy.Identity.Enabled || !o.Policy.Semantic.Enabled {
		t.Fatalf("defaults %+v", o)
	}
}
