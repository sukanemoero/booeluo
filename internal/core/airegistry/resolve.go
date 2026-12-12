// Package airegistry defines control-plane selection contracts. It does not
// open providers, read credentials, or change the existing execution path.
package airegistry

import (
	"errors"
	"regexp"
	"time"
)

var (
	ErrInvalidSelection = errors.New("invalid_selection")
	ErrConflict = errors.New("configuration_conflict")
	ErrNotConfigured = errors.New("profile_not_configured")
	ErrIncompatible = errors.New("profile_incompatible")
	ErrNotAllowed = errors.New("profile_not_allowed")
	ErrIncompleteView = errors.New("configuration_view_incomplete")
)

var idPattern = regexp.MustCompile("^[a-z0-9][a-z0-9._-]{0,63}$")

// Ref names one exact logical resource revision, never "latest".
type Ref struct {
	ID string `json:"id"`
	Revision int64 `json:"revision"`
}

func (r Ref) Valid() bool { return idPattern.MatchString(r.ID) && r.Revision > 0 }

// Requirement describes the binding slot and compatibility needed by a
// trusted caller, not by arbitrary provider-request JSON. Contract is the
// adapter contract, Space is optional for new image admissions but required
// by callers resolving a query against an existing vector space.
type Requirement struct {
	Binding string `json:"capability,omitempty"`
	Contract string `json:"contract,omitempty"`
	Space string `json:"space,omitempty"`
	Scope string `json:"scope,omitempty"`
	Role string `json:"role,omitempty"` // "", "query", or "document"
}

// Selection is a typed reference. A request cannot supply both alternatives.
type Selection struct {
	Profile *Ref `json:"profile,omitempty"`
	Strategy *Ref `json:"strategy,omitempty"`
}

func (s Selection) validate() error {
	if s.Profile != nil && s.Strategy != nil {
		return ErrConflict
	}
	if (s.Profile != nil && !s.Profile.Valid()) ||
		(s.Strategy != nil && !s.Strategy.Valid()) {
		return ErrInvalidSelection
	}
	return nil
}

// Candidate contains safe metadata from a consistent release snapshot.
// PolicyAllowed must be evaluated by the server under the current policy;
// neither it nor Enabled may be taken from a client's request.
type Candidate struct {
	Ref Ref
	ExecutionID string // existing immutable jobs.Profile ID
	Binding string
	Contract string
	Space string
	Scopes []string
	Role string // "", "query", "document", "both"
	Priority int
	RegisteredAt time.Time
	Enabled bool
	PolicyAllowed bool
}

// Strategy initially supports only a fixed primary. Execution fallback is a
// separate, explicitly approved contract and is not implemented here.
type Strategy struct {
	Ref Ref
	Binding string
	Primary Ref
	Enabled bool
}

// View is a capability-scoped projection of one release, including its
// canonical default binding. Complete is true only when all candidates for
// this binding are present; a truncated page must never select first eligible.
// A repository may later perform ordered selection transactionally instead.
type View struct {
	Revision int64
	Binding string
	Default Selection
	AutoFirst bool
	Complete bool
	Profiles []Candidate
	Strategies []Strategy
}

// Resolution carries exact logical and physical identity for a NEW job.
// Existing jobs must use their persisted plan, not call Resolve again.
type Resolution struct {
	Release int64 `json:"release"`
	Profile Ref `json:"profile"`
	ExecutionID string `json:"execution_profile_id"`
	Strategy Ref `json:"strategy"` // zero for direct profile
	Source string `json:"source"`
}

func compatible(req Requirement, p Candidate) bool {
	if p.Binding != req.Binding || p.Contract != req.Contract {
		return false
	}
	if req.Space != "" && p.Space != req.Space {
		return false
	}
	if req.Role != "" && p.Role != req.Role && p.Role != "both" {
		return false
	}
	if req.Scope != "" {
		for _, scope := range p.Scopes {
			if scope == req.Scope {
				return true
			}
		}
		return false
	}
	return true
}

func precedes(a, b Candidate) bool {
	if a.Priority != b.Priority {
		return a.Priority < b.Priority
	}
	if !a.RegisteredAt.Equal(b.RegisteredAt) {
		return a.RegisteredAt.Before(b.RegisteredAt)
	}
	if a.Ref.ID != b.Ref.ID {
		return a.Ref.ID < b.Ref.ID
	}
	return a.Ref.Revision < b.Ref.Revision
}

// Resolve is deterministic and performs no I/O. A configured explicit or
// default choice that is unavailable is an error, never an instruction to
// silently switch provider. Only absence of a choice permits auto-first.
func Resolve(req Requirement, requested Selection, view View) (Resolution, error) {
	if req.Binding == "" || req.Contract == "" || view.Binding != req.Binding ||
		view.Revision <= 0 || (req.Role != "" && req.Role != "query" && req.Role != "document") {
		return Resolution{}, ErrInvalidSelection
	}
	if err := requested.validate(); err != nil {
		return Resolution{}, err
	}
	if err := view.Default.validate(); err != nil {
		return Resolution{}, err
	}
	if !view.Complete {
		return Resolution{}, ErrIncompleteView
	}

	// Reject malformed projections rather than depend on row ordering.
	profiles := make(map[Ref]Candidate, len(view.Profiles))
	for _, p := range view.Profiles {
		if !p.Ref.Valid() || !idPattern.MatchString(p.ExecutionID) ||
			p.Binding != view.Binding || p.Contract == "" || p.RegisteredAt.IsZero() {
			return Resolution{}, ErrInvalidSelection
		}
		if _, exists := profiles[p.Ref]; exists {
			return Resolution{}, ErrConflict
		}
		profiles[p.Ref] = p
	}
	strategies := make(map[Ref]Strategy, len(view.Strategies))
	for _, s := range view.Strategies {
		if !s.Ref.Valid() || !s.Primary.Valid() || s.Binding != view.Binding {
			return Resolution{}, ErrInvalidSelection
		}
		if _, exists := strategies[s.Ref]; exists {
			return Resolution{}, ErrConflict
		}
		strategies[s.Ref] = s
	}

	resolveProfile := func(ref Ref, strategy Ref, source string) (Resolution, error) {
		p, ok := profiles[ref]
		if !ok || !p.Enabled {
			return Resolution{}, ErrNotConfigured
		}
		if !p.PolicyAllowed {
			return Resolution{}, ErrNotAllowed
		}
		if !compatible(req, p) {
			return Resolution{}, ErrIncompatible
		}
		return Resolution{Release: view.Revision, Profile: p.Ref,
			ExecutionID: p.ExecutionID, Strategy: strategy, Source: source}, nil
	}

	selected, source := requested, "explicit"
	if selected.Profile == nil && selected.Strategy == nil {
		selected, source = view.Default, "default"
	}
	if selected.Strategy != nil {
		s, ok := strategies[*selected.Strategy]
		if !ok || !s.Enabled {
			return Resolution{}, ErrNotConfigured
		}
		return resolveProfile(s.Primary, s.Ref, "strategy")
	}
	if selected.Profile != nil {
		return resolveProfile(*selected.Profile, Ref{}, source)
	}
	if !view.AutoFirst {
		return Resolution{}, ErrNotConfigured
	}
	var best Candidate
	found := false
	for _, p := range view.Profiles {
		if !p.Enabled || !p.PolicyAllowed || !compatible(req, p) {
			continue
		}
		if !found || precedes(p, best) {
			best, found = p, true
		}
	}
	if !found {
		return Resolution{}, ErrNotConfigured
	}
	return resolveProfile(best.Ref, Ref{}, "first_eligible")
}
