package messaging

import (
	"fmt"
	"slices"
	"strings"
)

// Route plan (S2 runtime): the single authoritative mapping of step
// dispatch subjects to backends, built from the effective configuration
// (config.Config.RoutePlan). The default backend owns every step that no
// named backend lists; a step belongs to exactly one backend. The
// coordinator binds each new outbox row to RouteFor(step); publishers and
// workers derive the same plan from the same configuration and verify the
// registered fingerprints (postgres.RouteStore) before using a route.

// LegacyJobsStream and LegacySubjectPrefix are the JetStream contract of
// every route (stream name and subject prefix are the same on each
// independent backend; isolation comes from the separate server/account).
const (
	LegacyJobsStream    = "IMAGEGRAPH_JOBS"
	LegacySubjectPrefix = JobsSubjectPrefix
)

// RoutePlan maps steps to routes.
type RoutePlan struct {
	specs  map[string]RouteSpec // by backend
	byStep map[string]string    // step -> backend
}

// NewRoutePlan validates specs and builds the plan. Exactly one spec must
// be the default backend; no step may be listed by two backends; the
// default spec's steps are ignored (it owns every unlisted step).
func NewRoutePlan(specs []RouteSpec) (RoutePlan, error) {
	p := RoutePlan{specs: map[string]RouteSpec{}, byStep: map[string]string{}}
	for _, s := range specs {
		if err := s.Route.Validate(); err != nil {
			return RoutePlan{}, err
		}
		if _, dup := p.specs[s.Backend]; dup {
			return RoutePlan{}, fmt.Errorf("%w: backend %q listed twice", ErrInvalidMessage, s.Backend)
		}
		if s.Stream == "" || s.SubjectPrefix == "" {
			return RoutePlan{}, fmt.Errorf("%w: backend %q needs a stream and subject prefix", ErrInvalidMessage, s.Backend)
		}
		s.Steps = slices.Clone(s.Steps)
		slices.Sort(s.Steps)
		if s.Backend == DefaultBackend {
			s.Steps = nil
		}
		for _, st := range s.Steps {
			if other, ok := p.byStep[st]; ok {
				return RoutePlan{}, fmt.Errorf("%w: step %q is routed to both %q and %q", ErrInvalidMessage, st, other, s.Backend)
			}
			p.byStep[st] = s.Backend
		}
		p.specs[s.Backend] = s
	}
	if _, ok := p.specs[DefaultBackend]; !ok {
		return RoutePlan{}, fmt.Errorf("%w: the default backend is required", ErrInvalidMessage)
	}
	return p, nil
}

// DefaultRoutePlan is the legacy single-backend plan.
func DefaultRoutePlan() RoutePlan {
	p, _ := NewRoutePlan([]RouteSpec{LegacyDefaultSpec()})
	return p
}

// LegacyDefaultSpec is the seeded legacy route (default, 1).
func LegacyDefaultSpec() RouteSpec {
	return RouteSpec{Route: DefaultRoute(), Stream: LegacyJobsStream, SubjectPrefix: LegacySubjectPrefix}
}

// RouteFor returns the route new dispatches of step are bound to.
func (p RoutePlan) RouteFor(step string) Route {
	b, ok := p.byStep[step]
	if !ok {
		b = DefaultBackend
	}
	if s, ok := p.specs[b]; ok {
		return s.Route
	}
	return DefaultRoute()
}

// BackendFor returns the backend name of step.
func (p RoutePlan) BackendFor(step string) string { return p.RouteFor(step).Backend }

// Spec returns the spec of a backend.
func (p RoutePlan) Spec(backend string) (RouteSpec, bool) {
	s, ok := p.specs[backend]
	return s, ok
}

// Specs returns every spec, default first, then by backend name.
func (p RoutePlan) Specs() []RouteSpec {
	out := make([]RouteSpec, 0, len(p.specs))
	for _, s := range p.specs {
		out = append(out, s)
	}
	slices.SortFunc(out, func(a, b RouteSpec) int {
		switch {
		case a.Backend == DefaultBackend:
			return -1
		case b.Backend == DefaultBackend:
			return 1
		}
		return strings.Compare(a.Backend, b.Backend)
	})
	return out
}

// Named reports whether the plan has any backend besides the default.
func (p RoutePlan) Named() bool { return len(p.specs) > 1 }

// StepRoutes returns the explicit step routes of named backends as
// parallel slices (step, backend, revision), sorted by step: the steps
// that do not use the default route.
func (p RoutePlan) StepRoutes() (steps, backends []string, revisions []int) {
	for st := range p.byStep {
		steps = append(steps, st)
	}
	slices.Sort(steps)
	for _, st := range steps {
		r := p.RouteFor(st)
		backends = append(backends, r.Backend)
		revisions = append(revisions, r.Revision)
	}
	return steps, backends, revisions
}
