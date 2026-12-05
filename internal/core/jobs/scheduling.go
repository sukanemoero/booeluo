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
// Steps whose dependencies are still in progress are left alone.
func SettleDependents(steps []Step) []Settlement {
	type eff struct {
		state State
		code  string
	}
	cur := make(map[string]eff, len(steps))
	for _, s := range steps {
		cur[s.Name] = eff{s.State, s.ErrorCode}
	}
	var out []Settlement
	done := map[string]bool{}
	for changed := true; changed; {
		changed = false
		for _, s := range steps {
			if done[s.Name] || cur[s.Name].state != StatePending {
				continue
			}
			var failed, superseded, canceled bool
			for _, d := range s.DependsOn {
				e, ok := cur[d]
				if !ok {
					continue
				}
				switch {
				case e.state == StateFailed, e.state == StateCanceled && e.code == CodeDependencyFailed:
					failed = true
				case e.state == StateSuperseded:
					superseded = true
				case e.state == StateCanceled:
					canceled = true
				}
			}
			var to State
			var code string
			switch {
			case failed:
				to, code = StateCanceled, CodeDependencyFailed
			case superseded:
				to, code = StateSuperseded, CodeInputInvalidated
			case canceled:
				to, code = StateCanceled, CodeDependencyCanceled
			default:
				continue
			}
			cur[s.Name] = eff{to, code}
			done[s.Name] = true
			changed = true
			out = append(out, Settlement{StepID: s.ID, Step: s.Name, To: to, Code: code})
		}
	}
	return out
}

// DependenciesSucceeded reports whether every dependency of s is succeeded
// in steps (the steps of the same job).
func DependenciesSucceeded(s Step, steps []Step) bool {
	state := make(map[string]State, len(steps))
	for _, x := range steps {
		state[x.Name] = x.State
	}
	for _, d := range s.DependsOn {
		if state[d] != StateSucceeded {
			return false
		}
	}
	return true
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
