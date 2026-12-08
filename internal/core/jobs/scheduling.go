package jobs

import (
	"fmt"
	"time"
)

// StepChange reports one durable step transition made by a scheduling
// primitive (coordinator tick). It is a log/metrics record; the database is
// the source of truth.
type StepChange struct {
	JobID   string
	StepID  string
	Step    string
	TraceID string
	From    State
	To      State
	// Code is the error code recorded with a terminal or retry outcome, ""
	// otherwise.
	Code string
	// Reason qualifies the change, e.g. "dead" or "stale" for a redispatch.
	Reason             string
	Attempt            int
	DispatchGeneration int64
}

// Settlement is the outcome SettleDependents assigns to a pending step that
// can never run because of a dependency.
type Settlement struct {
	StepID string
	Step   string
	To     State
	Code   string
}

// SettleDependents returns the settlements for the pending steps of one job
// whose dependencies reached a terminal state other than succeeded. Rules,
// applied transitively until nothing changes (a chain a <- b <- c settles b
// and c with the root cause):
//
//  1. a dependency failed, or was canceled with CodeDependencyFailed:
//     canceled, CodeDependencyFailed;
//  2. otherwise a dependency superseded: superseded, CodeInputInvalidated;
//  3. otherwise a dependency canceled: canceled, CodeDependencyCanceled.
//
// Only required dependencies (DependsOn, resolved among the static steps)
// settle a step; optional dependencies never do (OptionalDependsOn). Steps
// whose dependencies are still in progress are left alone. Fan-in
// membership is not evaluated (see SettleJob).
func SettleDependents(steps []Step) []Settlement { return settle(steps, nil, false) }

// BranchState is the committed manifest summary of one fan-out step, keyed
// by the fan-out (parent) step ID in SettleJob and FanInReady.
type BranchState struct {
	Outcome          BranchOutcome
	ChildCount       int
	ChildrenOptional bool
}

// CodeFanInInconsistent fails a fan-in step whose fan-out parent succeeded
// without a manifest, or whose persisted children do not match the
// manifest (FanInInconsistent): a data-integrity condition that must never
// be treated as complete.
const CodeFanInInconsistent = "fan_in_inconsistent"

// SettleJob is SettleDependents plus fan-in settlement (plan_branches.go):
// a pending step with FanInOf whose parent succeeded is
//
//   - failed with CodeFanInInconsistent when the parent has no manifest or
//     the number of children differs from the manifest;
//   - settled like a failed/superseded/canceled required dependency when a
//     required (non-optional manifest) child ended in that state.
//
// A fan-in whose parent did not succeed is handled by the dependency
// rules: a required parent settles it, an optional parent lets it run
// without children (missing evidence). branches maps parent step IDs to
// their committed manifests.
func SettleJob(steps []Step, branches map[string]BranchState) []Settlement {
	return settle(steps, branches, true)
}

func settle(steps []Step, branches map[string]BranchState, fanIn bool) []Settlement {
	type eff struct {
		state State
		code  string
	}
	cur := make(map[string]eff, len(steps))       // by step ID
	static := make(map[string]string, len(steps)) // static name -> ID
	children := map[string][]string{}             // parent ID -> child IDs
	for _, s := range steps {
		cur[s.ID] = eff{s.State, s.ErrorCode}
		if s.ParentStepID == "" {
			static[s.Name] = s.ID
		} else {
			children[s.ParentStepID] = append(children[s.ParentStepID], s.ID)
		}
	}
	classify := func(e eff) (failed, superseded, canceled bool) {
		switch {
		case e.state == StateFailed, e.state == StateCanceled && e.code == CodeDependencyFailed:
			return true, false, false
		case e.state == StateSuperseded:
			return false, true, false
		case e.state == StateCanceled:
			return false, false, true
		}
		return
	}
	var out []Settlement
	for changed := true; changed; {
		changed = false
		for _, s := range steps {
			if cur[s.ID].state != StatePending {
				continue
			}
			var failed, superseded, canceled, inconsistent bool
			for _, d := range s.DependsOn {
				id, ok := static[d]
				if !ok {
					continue
				}
				f, sp, c := classify(cur[id])
				failed, superseded, canceled = failed || f, superseded || sp, canceled || c
			}
			if fanIn && s.FanInOf != "" && !failed && !superseded && !canceled {
				if pid, ok := static[s.FanInOf]; ok && cur[pid].state == StateSucceeded {
					b, ok := branches[pid]
					switch {
					case !ok || len(children[pid]) != b.ChildCount:
						inconsistent = true
					case !b.ChildrenOptional:
						for _, cid := range children[pid] {
							f, sp, c := classify(cur[cid])
							failed, superseded, canceled = failed || f, superseded || sp, canceled || c
						}
					}
				}
			}
			var to State
			var code string
			switch {
			case inconsistent:
				to, code = StateFailed, CodeFanInInconsistent
			case failed:
				to, code = StateCanceled, CodeDependencyFailed
			case superseded:
				to, code = StateSuperseded, CodeInputInvalidated
			case canceled:
				to, code = StateCanceled, CodeDependencyCanceled
			default:
				continue
			}
			cur[s.ID] = eff{to, code}
			changed = true
			out = append(out, Settlement{StepID: s.ID, Step: s.Name, To: to, Code: code})
		}
	}
	return out
}

// DependenciesSucceeded reports whether every required dependency of s is
// succeeded in steps (the steps of the same job; dependencies name static
// steps).
func DependenciesSucceeded(s Step, steps []Step) bool {
	state := make(map[string]State, len(steps))
	for _, x := range steps {
		if x.ParentStepID == "" {
			state[x.Name] = x.State
		}
	}
	for _, d := range s.DependsOn {
		if state[d] != StateSucceeded {
			return false
		}
	}
	return true
}

// Ready reports whether pending step s may be queued (the rule the
// persistence adapter's SQL readiness predicate implements; kept here as
// the single documented definition and for tests):
//
//   - every required dependency (static step) succeeded;
//   - every optional dependency is terminal, whatever its outcome;
//   - for a fan-in step whose parent succeeded: the parent's manifest
//     exists, the children match it, every child is terminal and, unless
//     the manifest's children are optional, every child succeeded. A
//     fan-in whose (optional) parent ended without success is ready
//     without children.
func Ready(s Step, steps []Step, branches map[string]BranchState) bool {
	if s.State != StatePending || !DependenciesSucceeded(s, steps) {
		return false
	}
	static := make(map[string]Step, len(steps))
	for _, x := range steps {
		if x.ParentStepID == "" {
			static[x.Name] = x
		}
	}
	for _, d := range s.OptionalDependsOn {
		if x, ok := static[d]; ok && !x.State.Terminal() {
			return false
		}
	}
	if s.FanInOf == "" {
		return true
	}
	p, ok := static[s.FanInOf]
	if !ok || !p.State.Terminal() {
		return false
	}
	if p.State != StateSucceeded {
		return true
	}
	b, ok := branches[p.ID]
	if !ok {
		return false
	}
	n := 0
	for _, x := range steps {
		if x.ParentStepID != p.ID {
			continue
		}
		n++
		if !x.State.Terminal() || (!b.ChildrenOptional && x.State != StateSucceeded) {
			return false
		}
	}
	return n == b.ChildCount
}

// MissingEvidence returns the names of optional steps that ended without
// success (failed, or canceled because a dependency failed or was
// canceled): their outputs are missing evidence, never an empty success.
func MissingEvidence(steps []Step) []string {
	var out []string
	for _, s := range steps {
		if s.Optional && optionalShortfall(s.State, s.ErrorCode) {
			out = append(out, s.Name)
		}
	}
	return out
}

// MaxJobRetries bounds explicit retries of one job (JobStore.Retry).
const MaxJobRetries = 10

// CanRetryReset reports whether an explicit job retry resets step s to
// pending with a fresh attempt and redispatch budget: failed steps and steps
// canceled only because a dependency failed or was canceled. Succeeded steps
// keep their result; superseded steps (invalidated input) and steps canceled
// by a cancel request are never revived.
func CanRetryReset(s Step) bool {
	switch s.State {
	case StateFailed:
		return true
	case StateCanceled:
		return s.ErrorCode == CodeDependencyFailed || s.ErrorCode == CodeDependencyCanceled
	}
	return false
}

// OutboxStatus is the publish status of a dispatch's outbox row.
type OutboxStatus string

// Outbox row statuses (outbox.status). OutboxMissing means the step has no
// recorded dispatch row (only possible for rows queued before migration
// 0003 recorded dispatch_message_id).
const (
	OutboxMissing   OutboxStatus = ""
	OutboxPending   OutboxStatus = "pending"
	OutboxPublished OutboxStatus = "published"
	OutboxDead      OutboxStatus = "dead"
)

// Redispatch policy bounds.
const (
	// MaxRedispatches bounds RedispatchPolicy.MaxRedispatches (and the
	// job_steps.redispatch_count CHECK constraint).
	MaxRedispatches = 100
	// MaxStaleBackoffExponent caps the exponential growth of the stale
	// threshold: stale_after * 2^min(redispatch_count, 4).
	MaxStaleBackoffExponent = 4
	// MaxStaleDispatchAfter bounds RedispatchPolicy.StaleAfter.
	MaxStaleDispatchAfter = 24 * time.Hour
)

// RedispatchPolicy decides what to do with a queued step whose dispatch may
// have been lost. Messages are notifications only; a step that stays queued
// is recovered from database state:
//
//   - The current dispatch's outbox row is dead (the outbox gave up): the
//     step is redispatched at once.
//   - The row was published but the step is still queued (never claimed:
//     broker MaxDeliver or retention dropped it, stream loss) StaleThreshold
//     after the publish: the step is redispatched.
//   - No row is recorded (legacy rows): judged like a published row, from
//     the dispatch time.
//   - The row is still pending: the outbox is still retrying it with its own
//     bounded attempts (it ends published or dead), so the step waits.
//
// A redispatch bumps the dispatch generation and writes a new outbox row
// (the old message is fenced at claim). It does not consume a worker
// attempt. Each step may be redispatched at most MaxRedispatches times
// (counted across attempts, reset only by an explicit job retry); a lost
// dispatch beyond the budget fails the step with CodeRedispatchExhausted.
type RedispatchPolicy struct {
	// StaleAfter is the base time a published dispatch may stay unclaimed.
	// It should exceed the broker's redelivery span (AckWait * MaxDeliver)
	// plus normal queueing delay.
	StaleAfter time.Duration
	// MaxRedispatches is the redispatch budget per step (0..MaxRedispatches).
	MaxRedispatches int
}

// Validate checks the policy bounds.
func (p RedispatchPolicy) Validate() error {
	if p.StaleAfter <= 0 || p.StaleAfter > MaxStaleDispatchAfter {
		return fmt.Errorf("%w: stale dispatch threshold must be in (0, %s]", ErrInvalidArgument, MaxStaleDispatchAfter)
	}
	if p.MaxRedispatches < 0 || p.MaxRedispatches > MaxRedispatches {
		return fmt.Errorf("%w: max redispatches must be 0..%d", ErrInvalidArgument, MaxRedispatches)
	}
	return nil
}

// StaleThreshold returns how long a published dispatch of a step that was
// already redispatched redispatchCount times may stay unclaimed:
// StaleAfter * 2^min(redispatchCount, MaxStaleBackoffExponent).
func (p RedispatchPolicy) StaleThreshold(redispatchCount int) time.Duration {
	n := min(max(redispatchCount, 0), MaxStaleBackoffExponent)
	return p.StaleAfter << n
}

// DispatchState is the durable state of a queued step's current dispatch.
type DispatchState struct {
	Outbox          OutboxStatus
	DispatchedAt    time.Time
	PublishedAt     *time.Time
	RedispatchCount int
	Attempt         int
	MaxAttempts     int
}

// DispatchAction is a RedispatchPolicy decision.
type DispatchAction int

// Dispatch actions.
const (
	// DispatchWait: the dispatch is not (yet) considered lost.
	DispatchWait DispatchAction = iota
	// DispatchRedispatch: redispatch with a new generation.
	DispatchRedispatch
	// DispatchExhausted: the dispatch is lost and the budget is used up;
	// fail the step with CodeRedispatchExhausted.
	DispatchExhausted
)

// Redispatch reasons reported by Decide.
const (
	RedispatchReasonDead    = "dead"
	RedispatchReasonStale   = "stale"
	RedispatchReasonMissing = "missing"
)

// Decide applies the policy at database time now. It returns the action and
// the reason the dispatch is considered lost ("" for DispatchWait).
func (p RedispatchPolicy) Decide(d DispatchState, now time.Time) (DispatchAction, string) {
	var reason string
	switch d.Outbox {
	case OutboxDead:
		reason = RedispatchReasonDead
	case OutboxPublished:
		since := d.DispatchedAt
		if d.PublishedAt != nil {
			since = *d.PublishedAt
		}
		if now.Sub(since) >= p.StaleThreshold(d.RedispatchCount) {
			reason = RedispatchReasonStale
		}
	case OutboxMissing:
		if now.Sub(d.DispatchedAt) >= p.StaleThreshold(d.RedispatchCount) {
			reason = RedispatchReasonMissing
		}
	}
	if reason == "" {
		return DispatchWait, ""
	}
	if d.RedispatchCount >= p.MaxRedispatches || d.Attempt >= d.MaxAttempts {
		return DispatchExhausted, reason
	}
	return DispatchRedispatch, reason
}

// StepFailure is one row of a job's append-only safe failure history
// (job_step_failures): the public SafeError of an attempt failure with its
// history ID (a cursor) and step.
type StepFailure struct {
	ID     int64
	StepID string
	SafeError
}
