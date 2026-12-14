// Package jobs holds the processing domain contracts shared by every role:
// job and step states with their legal transitions, aggregate job status,
// error categories and typed errors, provider profiles, input asset content
// references, embedding vector validation and request idempotency hashing.
//
// The package has no infrastructure dependencies. Adapters (for example the
// PostgreSQL adapter) enforce these rules transactionally; this package is
// the single definition they are checked against.
package jobs

import "fmt"

// State is the lifecycle state of a job step. The aggregate state of a job
// uses the same vocabulary (see Aggregate).
type State string

// Step states. See the state machine in the P0 runtime contract.
const (
	StatePending         State = "pending"
	StateQueued          State = "queued"
	StateRunning         State = "running"
	StateRetryWait       State = "retry_wait"
	StateCancelRequested State = "cancel_requested"
	StateSucceeded       State = "succeeded"
	StateFailed          State = "failed"
	StateCanceled        State = "canceled"
	StateSuperseded      State = "superseded"
)

// States lists every state in a stable order.
var States = []State{
	StatePending, StateQueued, StateRunning, StateRetryWait, StateCancelRequested,
	StateSucceeded, StateFailed, StateCanceled, StateSuperseded,
}

// Valid reports whether s is a known state.
func (s State) Valid() bool {
	_, ok := transitions[s]
	return ok
}

// Terminal reports whether s is final. A terminal step is never revived by
// the runtime; an explicit, authorized retry creates new durable state.
func (s State) Terminal() bool {
	switch s {
	case StateSucceeded, StateFailed, StateCanceled, StateSuperseded:
		return true
	}
	return false
}

// Leased reports whether a step in state s is owned by a worker attempt and
// therefore carries a lease owner, expiry and fencing token.
func (s State) Leased() bool {
	return s == StateRunning || s == StateCancelRequested
}

// transitions is the explicit legal transition table. Anything not listed is
// illegal.
//
//	pending          -> queued | canceled | failed | superseded
//	queued           -> running | queued | canceled | failed | superseded
//	running          -> succeeded | retry_wait | failed | cancel_requested | superseded
//	retry_wait       -> queued | canceled | failed | superseded
//	cancel_requested -> canceled
//
// running -> retry_wait/failed is also the path taken when a lease expires
// and the attempt is reclaimed. cancel_requested -> canceled happens when the
// owning attempt acknowledges cancellation or its lease expires.
//
// Coordinator transitions added with the scheduler (P0 branch 04):
//
//   - queued -> queued: deliberate redispatch of a queued step whose dispatch
//     was lost (dead outbox row, or published but never claimed within the
//     stale threshold). It bumps the dispatch generation, so the old message
//     is fenced at claim time (ErrStaleDispatch).
//   - queued -> failed: the redispatch budget is exhausted
//     (CodeRedispatchExhausted).
//   - pending | retry_wait | queued -> failed: the step's dispatch message
//     cannot be built or fails validation deterministically
//     (CodeDispatchInvalid), so retrying every tick could never succeed.
//   - pending -> canceled: also used for dependents of a failed, canceled or
//     superseded step (CodeDependencyFailed / CodeDependencyCanceled).
//   - pending | queued | retry_wait -> superseded: the bound input revision is
//     no longer active (CodeInputInvalidated), detected when scheduling,
//     redispatching or claiming; pending -> superseded also propagates a
//     superseded dependency. running -> superseded is reported by the owning
//     attempt (StepStore.Supersede).
//
// An explicit job retry (see CanRetryReset) is not part of this table: it is
// an authorized operation outside the runtime, never taken automatically.
var transitions = map[State][]State{
	StatePending:         {StateQueued, StateCanceled, StateFailed, StateSuperseded},
	StateQueued:          {StateRunning, StateQueued, StateCanceled, StateFailed, StateSuperseded},
	StateRunning:         {StateSucceeded, StateRetryWait, StateFailed, StateCancelRequested, StateSuperseded},
	StateRetryWait:       {StateQueued, StateCanceled, StateFailed, StateSuperseded},
	StateCancelRequested: {StateCanceled},
	StateSucceeded:       nil,
	StateFailed:          nil,
	StateCanceled:        nil,
	StateSuperseded:      nil,
}

// CanTransition reports whether from -> to is legal.
func CanTransition(from, to State) bool {
	for _, s := range transitions[from] {
		if s == to {
			return true
		}
	}
	return false
}

// CheckTransition returns an error wrapping ErrInvalidTransition when
// from -> to is illegal.
func CheckTransition(from, to State) error {
	if !CanTransition(from, to) {
		return fmt.Errorf("%w: %s -> %s", ErrInvalidTransition, from, to)
	}
	return nil
}

// Aggregate derives a job's status from its step states. Rules, in order:
//
//  1. No steps: pending.
//  2. All steps terminal: failed if any failed, else canceled if any canceled,
//     else superseded if any superseded, else succeeded.
//  3. Any cancel_requested: cancel_requested.
//  4. Any running: running.
//  5. Any queued: queued.
//  6. Any retry_wait: retry_wait.
//  7. Only pending and terminal steps remain: failed if any step failed
//     (dependents cannot proceed; the coordinator settles them), running if
//     some step already finished (the job is in progress), else pending.
//
// It never invents progress: the result is always one of the step states.
func Aggregate(steps []State) State {
	if len(steps) == 0 {
		return StatePending
	}
	var n = map[State]int{}
	terminal := 0
	for _, s := range steps {
		n[s]++
		if s.Terminal() {
			terminal++
		}
	}
	if terminal == len(steps) {
		switch {
		case n[StateFailed] > 0:
			return StateFailed
		case n[StateCanceled] > 0:
			return StateCanceled
		case n[StateSuperseded] > 0:
			return StateSuperseded
		}
		return StateSucceeded
	}
	switch {
	case n[StateCancelRequested] > 0:
		return StateCancelRequested
	case n[StateRunning] > 0:
		return StateRunning
	case n[StateQueued] > 0:
		return StateQueued
	case n[StateRetryWait] > 0:
		return StateRetryWait
	case n[StateFailed] > 0:
		return StateFailed
	case terminal > 0:
		return StateRunning
	}
	return StatePending
}

// StepOutcome is the aggregation input of one step: its state, whether
// the plan marks it optional, and its error code.
type StepOutcome struct {
	State    State
	Optional bool
	Code     string
}

// optionalShortfall reports whether an optional step in state s with
// error code code ended without success in a way that must not fail the
// job: failed, or canceled because a dependency failed or was canceled.
// A job cancel request (canceled without such a code) and supersession
// keep their meaning.
func optionalShortfall(s State, code string) bool {
	return s == StateFailed || s == StateCanceled && (code == CodeDependencyFailed || code == CodeDependencyCanceled)
}

// AggregateOutcomes is Aggregate with optional steps (plan_branches.go):
// an optional step that failed, or was canceled because a dependency
// failed or was canceled, counts as finished for the job, so a job whose
// only failures are optional ends succeeded with partial results
// (MissingEvidence) instead of failed. Without optional steps it equals
// Aggregate.
func AggregateOutcomes(steps []StepOutcome) State {
	states := make([]State, len(steps))
	for i, s := range steps {
		states[i] = s.State
		if s.State == StateCanceled && s.Code == CodeExactDuplicate || s.Optional && optionalShortfall(s.State, s.Code) {
			states[i] = StateSucceeded
		}
	}
	return Aggregate(states)
}
