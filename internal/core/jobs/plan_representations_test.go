package jobs

import "testing"

func TestRepresentationPlans(t *testing.T) {
	b := DefaultSemanticBindings()
	b.Semantic = "semantic-test-v1"
	b.Affective = "affective-test-v1"
	for _, v := range []string{P2RepresentationPlanVersion, P2RepresentationRefreshPlanVersion} {
		p, err := PlanWithBindings(v, b)
		if err != nil {
			t.Fatal(err)
		}
		if err = p.Validate(); err != nil {
			t.Fatal(err)
		}
		bound := BindingsOf(p)
		if bound.Semantic != b.Semantic || bound.Affective != b.Affective {
			t.Fatalf("lost binding %+v", bound)
		}
		for _, st := range p.Steps {
			if st.Name == P2EmbedSemanticStep || st.Name == P2EmbedAffectiveStep {
				if !st.Optional || len(st.DependsOn) != 1 {
					t.Fatalf("invalid step %+v", st)
				}
			}
		}
	}
	if _, err := PlanWithBindings(P2RepresentationPlanVersion, DefaultSemanticBindings()); err == nil {
		t.Fatal("v4 should require explicit bindings")
	}
	if IsUploadPlan(P2RepresentationRefreshPlanVersion) || !VerifiesStored(P2RepresentationRefreshPlanVersion) {
		t.Fatal("refresh is not an upload plan")
	}
}
