package messaging

import (
	"errors"
	"testing"
)

func TestRoute(t *testing.T) {
	if err := DefaultRoute().Validate(); err != nil || DefaultRoute().Backend != "default" || DefaultRoute().Revision != 1 {
		t.Fatalf("default route %+v: %v", DefaultRoute(), err)
	}
	for _, r := range []Route{{Backend: "", Revision: 1}, {Backend: "AI", Revision: 1}, {Backend: "ai", Revision: 0}} {
		if err := r.Validate(); !errors.Is(err, ErrInvalidMessage) {
			t.Errorf("%+v accepted", r)
		}
	}
	a := RouteSpec{Route: Route{Backend: "ai", Revision: 1}, Stream: "IMAGEGRAPH_AI_JOBS", SubjectPrefix: "imagegraph.ai.", Steps: []string{"vision"}}
	b := a
	b.Steps = []string{"vision", "embedding"}
	c := a
	c.Revision = 2
	if a.Fingerprint() == b.Fingerprint() || a.Fingerprint() == c.Fingerprint() {
		t.Error("route fingerprint ignores steps or revision")
	}
}
