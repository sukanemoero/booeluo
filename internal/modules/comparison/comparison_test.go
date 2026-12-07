package comparison

import (
	"testing"

	"github.com/sukanemoero/booeluo/internal/core/content"
	"github.com/sukanemoero/booeluo/internal/core/jobs"
)

func TestStepsAreOptional(t *testing.T) {
	p := jobs.Plan{Version: "t-compare-v1", Steps: append([]jobs.StepSpec{{Name: "base", MaxAttempts: 3}}, Steps("base", "", "cmp", 4)...)}
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	s, _ := p.StepByName(SelectStep)
	if !s.Optional || s.FanOut.Kind != jobs.BranchComparison || !s.FanOut.ChildrenOptional || s.FanOut.Child.ProfileID != "cmp" {
		t.Fatalf("%+v", s)
	}
}

func TestDepictedIsAnonymousPerRevision(t *testing.T) {
	a := Depicted("character", content.RevisionRef{AssetID: "x", Revision: 1})
	b := Depicted("character", content.RevisionRef{AssetID: "x", Revision: 2})
	if a.AnonymousKey == b.AnonymousKey || a.Namespace != DepictedNamespace || a.AnonymousKey != "x:1" {
		t.Fatalf("%+v %+v", a, b)
	}
}
