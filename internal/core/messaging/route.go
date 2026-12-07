package messaging

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"regexp"
)

// Route identity (S1). Every outbox row is bound, when it is created, to
// the messaging backend and the route revision it must be published with
// (outbox.backend, outbox.route_revision). The binding never changes:
// a configuration change creates a new route revision for new work while
// old rows drain on the revision they were created with. Absent
// configuration means the legacy single backend, DefaultRoute.
//
// A backend is one logical NATS deployment (its own endpoint list, auth and
// TLS identity); several servers of one cluster are one backend, not
// several. A route revision is an immutable fingerprinted mapping of a step
// to stream/subject/consumer on one backend (RouteSpec), registered in
// messaging_route_revisions.

// DefaultBackend names the backend configured by the top-level nats
// section.
const DefaultBackend = "default"

// DefaultRouteRevision is the revision of the legacy route (stream
// IMAGEGRAPH_JOBS, subjects imagegraph.jobs.<step>), seeded by migration
// 0014 and used by every outbox row created before named backends.
const DefaultRouteRevision = 1

var backendNameRe = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,62}$`)

// ValidBackendName reports whether s is a valid backend name.
func ValidBackendName(s string) bool { return backendNameRe.MatchString(s) }

// Route is the stable routing identity of an outbox row.
type Route struct {
	Backend  string
	Revision int
}

// DefaultRoute returns the legacy single-backend route.
func DefaultRoute() Route { return Route{Backend: DefaultBackend, Revision: DefaultRouteRevision} }

// Validate checks the route identity.
func (r Route) Validate() error {
	if !ValidBackendName(r.Backend) {
		return fmt.Errorf("%w: backend %q must match %s", ErrInvalidMessage, r.Backend, backendNameRe)
	}
	if r.Revision < 1 {
		return fmt.Errorf("%w: route revision must be positive", ErrInvalidMessage)
	}
	return nil
}

// RouteSpec is what a route revision means. Publisher and worker both
// derive it from the effective configuration and must agree on its
// fingerprint before using the route.
type RouteSpec struct {
	Route
	// Stream, SubjectPrefix and the consumer naming are the JetStream
	// contract; Account optionally names the expected NATS account.
	Stream        string
	SubjectPrefix string
	Account       string
	// Steps lists the step names routed to this backend (sorted by the
	// caller); a step is routed to exactly one backend at a time.
	Steps []string
}

// Fingerprint is a canonical SHA-256 of the spec (length-prefixed fields).
func (s RouteSpec) Fingerprint() [32]byte {
	h := sha256.New()
	put := func(v string) {
		var n [8]byte
		binary.BigEndian.PutUint64(n[:], uint64(len(v)))
		h.Write(n[:])
		h.Write([]byte(v))
	}
	put("route_spec.v1")
	put(s.Backend)
	var rev [8]byte
	binary.BigEndian.PutUint64(rev[:], uint64(s.Revision))
	h.Write(rev[:])
	put(s.Stream)
	put(s.SubjectPrefix)
	put(s.Account)
	var n [8]byte
	binary.BigEndian.PutUint64(n[:], uint64(len(s.Steps)))
	h.Write(n[:])
	for _, st := range s.Steps {
		put(st)
	}
	var out [32]byte
	h.Sum(out[:0])
	return out
}
