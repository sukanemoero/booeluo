package jobs

import (
	"encoding/json"
	"fmt"
	"regexp"
	"time"
)

// Bounds for job and step identity fields.
const (
	MaxIdentityLen   = 128
	MaxStepsPerJob   = 32
	MaxPlanBytes     = 64 << 10
	MaxMaxAttempts   = 100
	MaxLeaseDuration = time.Hour
	MaxRetryDelay    = 24 * time.Hour
)

var (
	stepNameRe    = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)
	planVersionRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
	identityRe    = regexp.MustCompile(`^[\x21-\x7e]{1,128}$`)
	traceIDRe     = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
)

// ValidTraceID reports whether s is a canonical lowercase UUID, the format
// of job trace IDs.
func ValidTraceID(s string) bool { return traceIDRe.MatchString(s) }

// StepSpec declares one logical step of a job's immutable plan.
type StepSpec struct {
	// Name is unique within the job, e.g. "embedding".
	Name string
	// DependsOn names steps declared earlier in the same plan. Requiring
	// earlier declaration keeps the dependency graph acyclic.
	DependsOn []string
	// ProfileID binds the provider profile this step uses ("" if none).
	ProfileID string
	// MaxAttempts bounds worker attempts, including attempts lost to lease
	// expiry.
	MaxAttempts int

	// The fields below extend the plan model (S1, plan_branches.go). Their
	// zero values keep the original meaning, so existing plans and their
	// persisted documents are unchanged.

	// OptionalDependsOn names earlier steps this step waits for (until
	// they are terminal) without requiring their success: a failed,
	// canceled or superseded optional dependency is recorded as missing
	// input, not propagated. Disjoint from DependsOn.
	OptionalDependsOn []string
	// Optional marks a step whose failure does not fail the job; the job
	// may end with partial results. A non-optional step must not list an
	// optional step in DependsOn (it uses OptionalDependsOn instead).
	Optional bool
	// FanOut lets this step expand, when it commits, into a bounded set of
	// child steps recorded in a branch manifest (nil: no expansion).
	FanOut *FanOutSpec
	// FanIn names an earlier fan-out step whose manifest and children this
	// step waits for. The fan-out step must also be listed in DependsOn or
	// OptionalDependsOn.
	FanIn string
}

// NewJob is an accepted job request with its bound immutable plan.
type NewJob struct {
	WritebackOptOut bool
	// Principal and Scope identify the caller and endpoint the idempotency
	// key belongs to.
	Principal      string
	Scope          string
	IdempotencyKey string
	// RequestHash binds the key to the request content (see RequestHash).
	RequestHash [32]byte

	AssetID       string
	AssetRevision int

	// PlanVersion names the fixed execution plan; Plan is its JSON document
	// including profile bindings. Both are immutable once accepted.
	PlanVersion string
	Plan        json.RawMessage
	Steps       []StepSpec

	// TraceID optionally correlates the job with the accepting request
	// (lowercase UUID). Empty: the database assigns a random one. It is
	// immutable and carried by every dispatch envelope of the job.
	TraceID string

	// AnyStagedOwner lets the job bind a staged_mock input uploaded by
	// another principal (admin callers). Without it, a job may bind a
	// fixture asset or a staged_mock input uploaded by Principal; any other
	// asset is reported as ErrNotFound, exactly like an unknown one. It is
	// an authorization decision, not part of the request hash.
	AnyStagedOwner bool

	// UploadBatch is the optional client batch label of an upload (S7a,
	// POST /v1/uploads?batch=). It is metadata, not part of the request
	// identity: a replay returns the original job and its batch.
	UploadBatch string
	// OriginalFilename is display metadata only, never a path or identity.
	OriginalFilename string
}

// Validate checks the request and its plan.
func (j NewJob) Validate() error {
	for name, v := range map[string]string{"principal": j.Principal, "scope": j.Scope, "idempotency key": j.IdempotencyKey} {
		if !identityRe.MatchString(v) {
			return fmt.Errorf("%w: %s must be 1..%d printable ASCII characters without spaces", ErrInvalidArgument, name, MaxIdentityLen)
		}
	}
	if j.RequestHash == ([32]byte{}) {
		return fmt.Errorf("%w: request hash is missing", ErrInvalidArgument)
	}
	if j.AssetID == "" {
		return fmt.Errorf("%w: asset id is required", ErrInvalidArgument)
	}
	if j.AssetRevision < 1 {
		return fmt.Errorf("%w: asset revision must be positive", ErrInvalidArgument)
	}
	if !planVersionRe.MatchString(j.PlanVersion) {
		return fmt.Errorf("%w: plan version %q must match %s", ErrInvalidArgument, j.PlanVersion, planVersionRe)
	}
	if len(j.Plan) == 0 || len(j.Plan) > MaxPlanBytes || !json.Valid(j.Plan) {
		return fmt.Errorf("%w: plan must be a valid JSON document of at most %d bytes", ErrInvalidArgument, MaxPlanBytes)
	}
	if j.TraceID != "" && !ValidTraceID(j.TraceID) {
		return fmt.Errorf("%w: trace id must be a lowercase UUID", ErrInvalidArgument)
	}
	if !ValidOriginalFilename(j.OriginalFilename){return fmt.Errorf("%w: original filename",ErrInvalidArgument)}
	return ValidateSteps(j.Steps)
}

// ValidateSteps checks step names, uniqueness, attempt bounds and that every
// dependency refers to an earlier step.
func ValidateSteps(steps []StepSpec) error {
	if len(steps) == 0 || len(steps) > MaxStepsPerJob {
		return fmt.Errorf("%w: a plan needs 1..%d steps", ErrInvalidArgument, MaxStepsPerJob)
	}
	seen := make(map[string]bool, len(steps))
	for _, s := range steps {
		if !stepNameRe.MatchString(s.Name) {
			return fmt.Errorf("%w: step name %q must match %s", ErrInvalidArgument, s.Name, stepNameRe)
		}
		if seen[s.Name] {
			return fmt.Errorf("%w: duplicate step %q", ErrInvalidArgument, s.Name)
		}
		if s.MaxAttempts < 1 || s.MaxAttempts > MaxMaxAttempts {
			return fmt.Errorf("%w: step %q max attempts must be 1..%d", ErrInvalidArgument, s.Name, MaxMaxAttempts)
		}
		if s.ProfileID != "" && !profileIDRe.MatchString(s.ProfileID) {
			return fmt.Errorf("%w: step %q profile id %q is invalid", ErrInvalidArgument, s.Name, s.ProfileID)
		}
		if s.ProfileID == "" && StepRequiresProfile(s.Name) {
			return fmt.Errorf("%w: step %q requires a provider profile", ErrInvalidArgument, s.Name)
		}
		deps := make(map[string]bool, len(s.DependsOn))
		for _, d := range s.DependsOn {
			if !seen[d] || deps[d] {
				return fmt.Errorf("%w: step %q dependency %q must name a distinct earlier step", ErrInvalidArgument, s.Name, d)
			}
			deps[d] = true
		}
		seen[s.Name] = true
	}
	return validateBranches(steps)
}

// ValidateOwner checks a worker lease owner identity.
func ValidateOwner(owner string) error {
	if !identityRe.MatchString(owner) {
		return fmt.Errorf("%w: lease owner must be 1..%d printable ASCII characters without spaces", ErrInvalidArgument, MaxIdentityLen)
	}
	return nil
}

// ValidateLeaseDuration checks a lease or extension duration.
func ValidateLeaseDuration(d time.Duration) error {
	if d <= 0 || d > MaxLeaseDuration {
		return fmt.Errorf("%w: lease duration %s must be in (0, %s]", ErrInvalidArgument, d, MaxLeaseDuration)
	}
	return nil
}

// Job is the durable state of an accepted job.
type Job struct {
	WritebackOptOut   bool
	WritebackRevision *int64
	WritebackReason   string
	ID                string
	Principal         string
	Scope             string
	IdempotencyKey    string
	RequestHash       [32]byte
	AssetID           string
	AssetRevision     int
	AssetGeneration   int64
	PlanVersion       string
	Plan              json.RawMessage
	State             State
	TraceID           string
	// RetryCount counts explicit job retries (JobStore.Retry).
	RetryCount        int
	LastEventSeq      int64
	CreatedAt         time.Time
	UpdatedAt         time.Time
	CancelRequestedAt *time.Time
	FinishedAt        *time.Time
}

// Step is the durable state of one logical step.
type Step struct {
	ID          string
	JobID       string
	Name        string
	DependsOn   []string
	ProfileID   string
	State       State
	Attempt     int
	MaxAttempts int

	// Capacity deferrals count claims that did not consume the execution
	// retry budget. Attempt still identifies the physical claim.
	CapacityDeferrals int
	CapacityAccount   string
	CapacityWaitSince *time.Time

	LeaseOwner         string
	LeaseExpiresAt     *time.Time
	FencingToken       int64
	DispatchGeneration int64
	// DispatchedAt is when the current dispatch generation was created
	// (set while queued); DispatchMessageID is its outbox message ID.
	DispatchedAt      *time.Time
	DispatchMessageID string
	// RedispatchCount counts deliberate redispatches of lost dispatches
	// (queued -> queued); reset only by an explicit job retry.
	RedispatchCount int
	DueAt           *time.Time
	ErrorCategory   ErrorCategory
	ErrorCode       string
	ErrorMessage    string
	CreatedAt       time.Time
	UpdatedAt       time.Time
	StartedAt       *time.Time
	FinishedAt      *time.Time

	// Plan-extension identity (S2 runtime; migration 0010). Zero values
	// are the original meaning: required, no optional dependencies, no
	// fan-in, a static (non-child) step.
	Optional          bool
	OptionalDependsOn []string
	// FanInOf names the static fan-out step whose children this step
	// waits for ("" if none).
	FanInOf string
	// ParentStepID and BranchKey are set for a fan-out child (both or
	// neither); BranchInputRef is the child's opaque input reference
	// from the manifest.
	ParentStepID   string
	BranchKey      string
	BranchInputRef string
	// FailureClass is the typed class of the latest failure ("" when
	// unclassified or none).
	FailureClass FailureClass
}

// IsChild reports whether s is a fan-out child step.
func (s Step) IsChild() bool { return s.ParentStepID != "" }

// Lease is the proof of ownership a worker attempt presents for renewal,
// completion and failure. All fields are checked against durable state.
type Lease struct {
	JobID              string
	StepID             string
	Owner              string
	Attempt            int
	FencingToken       int64
	DispatchGeneration int64
	ExpiresAt          time.Time
	// RetryUsed is the charged claim count at the time of this lease.
	RetryUsed int
}

// Event is a persisted job event. Seq is a per-job cursor assigned in commit
// order without gaps, safe for replay (e.g. SSE Last-Event-ID).
type Event struct {
	JobID     string
	Seq       int64
	Type      string
	Payload   json.RawMessage
	CreatedAt time.Time
}

// Dispatch identifies one (re)dispatch of a queued step. Messages carry it;
// a worker may only claim the step for the same DispatchGeneration.
type Dispatch struct {
	MessageID          string
	JobID              string
	StepID             string
	StepName           string
	AssetID            string
	AssetRevision      int
	ProfileID          string
	DispatchGeneration int64
	// TraceID is the job's trace ID.
	TraceID string
}

// StepRequiresProfile reports whether a step with this name must bind a
// provider profile. It is the single rule shared by plan/step validation
// (ValidateSteps) and the dispatch envelope (messaging.Dispatch.Validate),
// so an accepted plan can always be dispatched.
func StepRequiresProfile(name string) bool {
	return name == P0EmbeddingStep || name == P2EmbedSemanticStep || name == P2EmbedAffectiveStep || name == P2EmbedSubjectStep || name == P2EmbedRegionStep || name == P2EmbedEnrichedStep || name == P2ContentRatingStep
}

// ValidStepName reports whether s is a valid step name.
func ValidStepName(s string) bool { return stepNameRe.MatchString(s) }

// ClaimRequest asks to start an attempt for a dispatched step (see the
// persistence adapter's StepStore.Claim).
type ClaimRequest struct {
	StepID             string
	DispatchGeneration int64
	Owner              string
	Lease              time.Duration
}

// EmbeddingResult describes a committed embedding completion.
type EmbeddingResult struct {
	EmbeddingID string
	// Reused is true when an effective embedding for the same asset
	// revision and profile already existed; it is kept unchanged (policy:
	// the first committed result is the effective one) and the step still
	// succeeds.
	Reused bool
}
