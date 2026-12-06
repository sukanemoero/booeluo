package messaging

import (
	"errors"
	"testing"
)

func named(name string, rev int, steps ...string) RouteSpec {
	return RouteSpec{Route: Route{Backend: name, Revision: rev}, Stream: LegacyJobsStream, SubjectPrefix: LegacySubjectPrefix, Steps: steps}
}

func TestRoutePlan(t *testing.T) {
	p := DefaultRoutePlan()
	if p.Named() || p.RouteFor("anything") != DefaultRoute() || len(p.Specs()) != 1 {
		t.Fatalf("default plan = %+v", p.Specs())
	}
	p, err := NewRoutePlan([]RouteSpec{named("ai", 2, "vision", "embed_image"), LegacyDefaultSpec(), named("bulk", 1, "index")})
	if err != nil {
		t.Fatal(err)
	}
	if p.RouteFor("vision") != (Route{Backend: "ai", Revision: 2}) || p.RouteFor("ingestion") != DefaultRoute() || p.BackendFor("index") != "bulk" {
		t.Fatal("routing")
	}
	specs := p.Specs()
	if specs[0].Backend != DefaultBackend || specs[1].Backend != "ai" || specs[2].Backend != "bulk" || specs[1].Steps[0] != "embed_image" {
		t.Fatalf("specs = %+v", specs)
	}
	steps, backends, revs := p.StepRoutes()
	if len(steps) != 3 || steps[0] != "embed_image" || backends[0] != "ai" || revs[0] != 2 {
		t.Fatalf("step routes = %v %v %v", steps, backends, revs)
	}
	// The fingerprint changes with the steps (a changed route needs a new revision).
	a, b := named("ai", 1, "vision"), named("ai", 1, "vision", "index")
	if a.Fingerprint() == b.Fingerprint() {
		t.Fatal("fingerprint ignores steps")
	}
	for _, bad := range [][]RouteSpec{
		{named("ai", 1, "vision")}, // no default
		{LegacyDefaultSpec(), named("ai", 1, "vision"), named("b", 1, "vision")},
		{LegacyDefaultSpec(), named("ai", 1, "x"), named("ai", 2, "y")},
		{LegacyDefaultSpec(), named("Bad", 1, "x")},
		{LegacyDefaultSpec(), named("ai", 0, "x")},
		{LegacyDefaultSpec(), {Route: Route{Backend: "ai", Revision: 1}}},
	} {
		if _, err := NewRoutePlan(bad); !errors.Is(err, ErrInvalidMessage) {
			t.Errorf("accepted %+v: %v", bad, err)
		}
	}
}
