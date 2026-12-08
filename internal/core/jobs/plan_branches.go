package jobs

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
)

// Plan model extension (S1): dependency kinds, optional steps and
// conditional bounded fan-out with fan-in. This file is a contract: it
// defines and validates the shapes the coordinator, the step stores and
// the API share. Scheduling behaviour is implemented by the runtime.
//
// Semantics (the runtime must implement exactly these):
//
//   - DependsOn (required): the step becomes ready only when every required
//     dependency succeeded; a required dependency that failed/canceled/
//     superseded settles the step (SettleDependents).
//   - OptionalDependsOn: the step waits until each optional dependency is
//     terminal, then runs whatever the outcome. A missing optional input is
//     recorded as missing evidence, never as an empty success.
//   - Optional step: its failure never fails the job. A job whose only
//     failures are optional steps ends succeeded with partial results
//     (reported per step), never "failed".
//   - FanOut: when the fan-out step commits its result it also commits, in
//     the same transaction and fenced by its attempt, one BranchManifest
//     and exactly the manifest's child steps (rows of job_steps with
//     parent_step_id and branch_key). A manifest is written at most once
//     per fan-out step: a late or duplicate result cannot expand twice.
//     Children start pending with an implicit required dependency on the
//     parent (persisted as depends_on = {parent name}).
//   - FanIn: the step waits until the parent's manifest exists and every
//     child is terminal (FanInStatus). A parent that failed or never
//     produced a manifest is a dependency outcome, not "no children".
//   - Children are bounded per plan (MaxChildren per fan-out and
//     MaxStepsWithChildren overall); broker redelivery cannot add more
//     because children only come from the committed manifest.

// Bounds of the plan extension.
const (
	// MaxFanOutChildren bounds the children of one fan-out step.
	MaxFanOutChildren = 64
	// MaxStepsWithChildren bounds static steps plus every possible child.
	MaxStepsWithChildren = 256
	// MaxBranchInputRefLen bounds a child's opaque input reference.
	MaxBranchInputRefLen = 128
)

// BranchKind names what a fan-out expands over.
type BranchKind string

// Branch kinds.
const (
	BranchRegion     BranchKind = "region"
	BranchTile       BranchKind = "tile"
	BranchCandidate  BranchKind = "candidate"
	BranchComparison BranchKind = "comparison"
)

// Valid reports whether k is known.
func (k BranchKind) Valid() bool {
	switch k {
	case BranchRegion, BranchTile, BranchCandidate, BranchComparison:
		return true
	}
	return false
}

// ChildTemplate declares the child steps a fan-out creates. Every child
// has the template's name (it is also the dispatch subject token, so one
// worker kind serves all children) and a distinct branch key.
type ChildTemplate struct {
	Name        string
	ProfileID   string
	MaxAttempts int
}

// FanOutSpec declares a conditional bounded expansion.
type FanOutSpec struct {
	Kind  BranchKind
	Child ChildTemplate
	// MaxChildren bounds the manifest (1..MaxFanOutChildren).
	MaxChildren int
	// ChildrenOptional: a failed child does not fail the fan-in (it is
	// reported as missing); otherwise any failed child fails the fan-in.
	ChildrenOptional bool
}

// BranchOutcome is what a fan-out step decided.
type BranchOutcome string

// Branch outcomes.
const (
	// BranchNotSelected: the condition for the branch did not hold (e.g.
	// no region detection requested for this image class).
	BranchNotSelected BranchOutcome = "not_selected"
	// BranchEmpty: the branch ran and legitimately found nothing.
	BranchEmpty BranchOutcome = "empty"
	// BranchExpanded: one or more children were created.
	BranchExpanded BranchOutcome = "expanded"
)

// Valid reports whether o is known.
func (o BranchOutcome) Valid() bool {
	return o == BranchNotSelected || o == BranchEmpty || o == BranchExpanded
}

var branchKeyRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

// ValidBranchKey reports whether s is a valid child branch key.
func ValidBranchKey(s string) bool { return branchKeyRe.MatchString(s) }

// BranchChild is one child of a manifest.
type BranchChild struct {
	// Key is unique within the manifest, e.g. "r0001" or a candidate
	// asset revision key.
	Key string
	// InputRef is an opaque reference to the child's input (artifact ID,
	// candidate set member), never a URL, path or model-chosen identity.
	InputRef string
}

// BranchManifest is the durable record of one fan-out decision, persisted
// in job_step_branches together with its children.
type BranchManifest struct {
	JobID        string
	ParentStepID string
	// ParentStep is the static name of the fan-out step.
	ParentStep string
	Kind       BranchKind
	Outcome    BranchOutcome
	Children   []BranchChild
	// Attempt and FencingToken identify the committing attempt.
	Attempt      int
	FencingToken int64
}

// Validate checks the manifest against the parent's FanOutSpec.
func (m BranchManifest) Validate(spec FanOutSpec) error {
	bad := func(format string, a ...any) error {
		return fmt.Errorf("%w: branch manifest: %s", ErrInvalidArgument, fmt.Sprintf(format, a...))
	}
	if m.JobID == "" || m.ParentStepID == "" || !stepNameRe.MatchString(m.ParentStep) {
		return bad("job, parent step id and parent step name are required")
	}
	if m.Kind != spec.Kind {
		return bad("kind %q does not match the plan (%q)", m.Kind, spec.Kind)
	}
	if !m.Outcome.Valid() {
		return bad("unknown outcome %q", m.Outcome)
	}
	if m.Attempt < 1 || m.FencingToken < 1 {
		return bad("attempt and fencing token must be positive")
	}
	switch {
	case m.Outcome == BranchExpanded && (len(m.Children) < 1 || len(m.Children) > spec.MaxChildren):
		return bad("expanded manifest needs 1..%d children, got %d", spec.MaxChildren, len(m.Children))
	case m.Outcome != BranchExpanded && len(m.Children) != 0:
		return bad("%s manifest must not have children", m.Outcome)
	}
	keys := make(map[string]bool, len(m.Children))
	for _, c := range m.Children {
		if !ValidBranchKey(c.Key) || keys[c.Key] {
			return bad("child key %q must be valid and unique", c.Key)
		}
		if len(c.InputRef) > MaxBranchInputRefLen || (c.InputRef != "" && !identityRe.MatchString(c.InputRef)) {
			return bad("child %q input reference must be 0..%d printable ASCII characters without spaces", c.Key, MaxBranchInputRefLen)
		}
		keys[c.Key] = true
	}
	return nil
}

// Digest is a canonical hash of the manifest's decision (kind, outcome,
// children in order); a replayed identical expansion has the same digest.
func (m BranchManifest) Digest() [32]byte {
	f := []string{"branch_manifest.v1", m.JobID, m.ParentStepID, m.ParentStep, string(m.Kind), string(m.Outcome),
		strconv.Itoa(len(m.Children))}
	for _, c := range m.Children {
		f = append(f, c.Key, c.InputRef)
	}
	return RequestHash(f...)
}

// FanInState summarizes the children of one fan-out for its fan-in step.
type FanInState string

// Fan-in states.
const (
	// FanInWaitingManifest: the fan-out step has not committed a manifest.
	FanInWaitingManifest FanInState = "waiting_manifest"
	// FanInNotSelected / FanInEmpty: no child exists by decision.
	FanInNotSelected FanInState = "not_selected"
	FanInEmpty       FanInState = "empty"
	// FanInPending: some child is not terminal yet.
	FanInPending FanInState = "pending"
	// FanInComplete: every child succeeded.
	FanInComplete FanInState = "complete"
	// FanInPartial: every child is terminal, some did not succeed, and the
	// children are optional.
	FanInPartial FanInState = "partial"
	// FanInFailed: a required child did not succeed.
	FanInFailed FanInState = "failed"
	// FanInInconsistent: the persisted children do not match the manifest
	// (count); a data-integrity condition, never treated as complete.
	FanInInconsistent FanInState = "inconsistent"
)

// FanInStatus derives the fan-in state from the parent's manifest (nil if
// none was committed) and the current states of its children.
func FanInStatus(m *BranchManifest, spec FanOutSpec, children []State) FanInState {
	if m == nil {
		return FanInWaitingManifest
	}
	if len(children) != len(m.Children) {
		return FanInInconsistent
	}
	switch m.Outcome {
	case BranchNotSelected:
		return FanInNotSelected
	case BranchEmpty:
		return FanInEmpty
	}
	failed := false
	for _, s := range children {
		if !s.Terminal() {
			return FanInPending
		}
		if s != StateSucceeded {
			failed = true
		}
	}
	switch {
	case !failed:
		return FanInComplete
	case spec.ChildrenOptional:
		return FanInPartial
	}
	return FanInFailed
}

// validateBranches checks the extension fields of an already basically
// valid step list (names unique, DependsOn refer to earlier steps).
func validateBranches(steps []StepSpec) error {
	bad := func(step, format string, a ...any) error {
		return fmt.Errorf("%w: step %q: %s", ErrInvalidArgument, step, fmt.Sprintf(format, a...))
	}
	byName := make(map[string]StepSpec, len(steps))
	children := map[string]bool{}
	total := len(steps)
	for _, s := range steps {
		required := make(map[string]bool, len(s.DependsOn))
		for _, d := range s.DependsOn {
			required[d] = true
			if byName[d].Optional && !s.Optional {
				return bad(s.Name, "a required step must not require optional step %q (use OptionalDependsOn)", d)
			}
		}
		opt := make(map[string]bool, len(s.OptionalDependsOn))
		for _, d := range s.OptionalDependsOn {
			if _, ok := byName[d]; !ok || opt[d] || required[d] {
				return bad(s.Name, "optional dependency %q must name a distinct earlier step not in DependsOn", d)
			}
			opt[d] = true
		}
		if s.FanIn != "" {
			p, ok := byName[s.FanIn]
			if !ok || p.FanOut == nil {
				return bad(s.Name, "fan-in %q must name an earlier fan-out step", s.FanIn)
			}
			if !required[s.FanIn] && !opt[s.FanIn] {
				return bad(s.Name, "fan-in step %q must also be a dependency", s.FanIn)
			}
		}
		if f := s.FanOut; f != nil {
			if !f.Kind.Valid() {
				return bad(s.Name, "unknown fan-out kind %q", f.Kind)
			}
			if f.MaxChildren < 1 || f.MaxChildren > MaxFanOutChildren {
				return bad(s.Name, "fan-out max children must be 1..%d", MaxFanOutChildren)
			}
			c := f.Child
			if !stepNameRe.MatchString(c.Name) || c.Name == s.Name || children[c.Name] {
				return bad(s.Name, "child step name %q must be valid, distinct from its parent and unique", c.Name)
			}
			if c.MaxAttempts < 1 || c.MaxAttempts > MaxMaxAttempts {
				return bad(s.Name, "child max attempts must be 1..%d", MaxMaxAttempts)
			}
			if c.ProfileID != "" && !profileIDRe.MatchString(c.ProfileID) {
				return bad(s.Name, "child profile id %q is invalid", c.ProfileID)
			}
			if c.ProfileID == "" && StepRequiresProfile(c.Name) {
				return bad(s.Name, "child step %q requires a provider profile", c.Name)
			}
			children[c.Name] = true
			total += f.MaxChildren
		}
		byName[s.Name] = s
	}
	for name := range children {
		if _, ok := byName[name]; ok {
			return fmt.Errorf("%w: child step name %q collides with a static step", ErrInvalidArgument, name)
		}
	}
	if total > MaxStepsWithChildren {
		return fmt.Errorf("%w: plan allows %d steps including children (max %d)", ErrInvalidArgument, total, MaxStepsWithChildren)
	}
	return nil
}

// cloneStep deep-copies the slices and pointer of a step spec.
func cloneStep(s StepSpec) StepSpec {
	s.DependsOn = slices.Clone(s.DependsOn)
	s.OptionalDependsOn = slices.Clone(s.OptionalDependsOn)
	if s.FanOut != nil {
		f := *s.FanOut
		s.FanOut = &f
	}
	return s
}
