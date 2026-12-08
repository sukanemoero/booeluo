package writeback

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"sync"
)

// Service is the writeback domain service.
type Service struct {
	opts  Options
	store Store
	booru Booru // nil: no Booru configured (planning and sending refused)

	// postLocks serialise this process's sends per post (hygiene only: it
	// does not protect against other Booru writers).
	mu        sync.Mutex
	postLocks map[PostKey]*sync.Mutex
}

// New builds the service. booru may be nil (read-only ledger access).
func New(store Store, booru Booru, opts Options) (*Service, error) {
	if store == nil {
		return nil, errors.New("writeback: store is required")
	}
	opts.defaults()
	if err := opts.Validate(); err != nil {
		return nil, err
	}
	return &Service{opts: opts, store: store, booru: booru, postLocks: map[PostKey]*sync.Mutex{}}, nil
}

// Mode returns the configured mode.
func (s *Service) Mode() Mode { return s.opts.Mode }

// Options returns the effective options.
func (s *Service) Options() Options { return s.opts }

func (s *Service) lockPost(k PostKey) func() {
	s.mu.Lock()
	m, ok := s.postLocks[k]
	if !ok {
		m = &sync.Mutex{}
		s.postLocks[k] = m
	}
	s.mu.Unlock()
	m.Lock()
	return m.Unlock
}

func newToken() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	h := hex.EncodeToString(b[:])
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}

// ---- Planning ----------------------------------------------------------------

// PlanOutcome is the result of planning one asset.
type PlanOutcome struct {
	Mode      Mode
	Persisted bool
	// Proposals are the persisted proposals (export/review/guarded_auto).
	Proposals []Proposal
	// Planned are the computed proposals (always; dry_run returns only
	// these).
	Planned []NewProposal
	Skipped []Skip
}

// PlanAsset computes proposals for the asset's current revision from its
// adopted results and the post's current tags (read live from the Booru:
// that read is the expected snapshot). In dry_run nothing is persisted.
func (s *Service) PlanAsset(ctx context.Context, assetID string) (PlanOutcome, error) {
	if s.opts.Mode == ModeOff {
		return PlanOutcome{}, ErrDisabled
	}
	if s.booru == nil {
		return PlanOutcome{}, fmt.Errorf("%w: no booru configured", ErrDisabled)
	}
	sub, err := s.store.Subject(ctx, assetID)
	if err != nil {
		return PlanOutcome{}, err
	}
	if !sub.Eligible() {
		return PlanOutcome{}, fmt.Errorf("%w: lifecycle=%s storage=%s integrity=%s post=%t", ErrNotEligible,
			sub.Lifecycle, sub.StorageState, sub.Integrity, sub.HasPost)
	}
	if sub.Post.Instance != s.booru.Instance() {
		return PlanOutcome{}, fmt.Errorf("%w: post belongs to booru instance %q", ErrNotEligible, sub.Post.Instance)
	}
	post, err := s.booru.ReadPost(ctx, sub.Post.PostID)
	if err != nil {
		return PlanOutcome{}, err
	}
	if post.Status == "deleted" || post.Held {
		return PlanOutcome{}, fmt.Errorf("%w: booru post status=%s held=%t", ErrNotEligible, post.Status, post.Held)
	}
	ledger, err := s.store.Ledger(ctx, sub.Post)
	if err != nil {
		return PlanOutcome{}, err
	}
	desired, skips, err := DesiredFromSubject(sub)
	if s.opts.Automatic {
		desired, skips, err = automaticDesired(sub)
	}
	if err != nil {
		return PlanOutcome{}, err
	}
	res := Plan(PlanInput{Subject: sub, Post: post, Ledger: ledger, Desired: desired, Policy: s.opts.Policy, Mode: s.opts.Mode})
	out := PlanOutcome{Mode: s.opts.Mode, Planned: res.Proposals, Skipped: append(skips, res.Skipped...)}
	if s.opts.Automatic || !s.opts.Mode.Persists() || len(res.Proposals) == 0 {
		return out, nil
	}
	ps, err := s.store.InsertProposals(ctx, res.Proposals)
	if err != nil {
		return PlanOutcome{}, err
	}
	out.Persisted, out.Proposals = true, ps
	return out, nil
}

// ---- Review ------------------------------------------------------------------

// Decide approves or rejects a proposed proposal (review and guarded_auto
// only). Rejecting an add suppresses the tag for the post permanently.
func (s *Service) Decide(ctx context.Context, id string, approve bool, by, note string) (Proposal, error) {
	if s.opts.Automatic && approve {
		return Proposal{}, ErrDisabled
	}
	switch s.opts.Mode {
	case ModeReview, ModeGuardedAuto:
	case ModeExport:
		// Export mode never sends; the owner may still reject (suppress).
		if approve {
			return Proposal{}, ErrDisabled
		}
	default:
		return Proposal{}, ErrDisabled
	}
	if by == "" || len(by) > 64 || len(note) > 512 {
		return Proposal{}, fmt.Errorf("%w: decider and note", ErrInvalidArgument)
	}
	return s.store.Decide(ctx, id, approve, by, note)
}

// ---- Sending -----------------------------------------------------------------

// sendAllowed reports whether this configuration may send at all, and
// whether a verified capability is required.
func (s *Service) sendAllowed() (requireGuard bool, err error) {
	switch {
	case s.opts.Production && !s.opts.Automatic:
		return false, fmt.Errorf("%w: sending is refused in production", ErrDisabled)
	case s.booru == nil:
		return false, fmt.Errorf("%w: no booru configured", ErrDisabled)
	case s.opts.Mode == ModeGuardedAuto:
		return true, nil
	case s.opts.Mode == ModeReview:
		return !s.opts.AllowUnguardedReviewedSend, nil
	}
	return false, fmt.Errorf("%w: mode %s never sends", ErrDisabled, s.opts.Mode)
}

// EnsureCapability returns the instance's verified capability, re-verifying
// it when older than CapabilityTTL. probePost is a post the active probe
// may use (a refused conditional update changes nothing).
func (s *Service) EnsureCapability(ctx context.Context, probePost int64) (Capability, error) {
	if s.booru == nil {
		return Capability{}, fmt.Errorf("%w: no booru configured", ErrDisabled)
	}
	inst := s.booru.Instance()
	// Automatic mode actively verifies the currently bound endpoint. The
	// stored capability is a status observation, never a transferable grant.
	if s.opts.Automatic {
		return s.VerifyCapability(ctx, probePost)
	}
	c, err := s.store.Capability(ctx, inst)
	if err == nil && c.Verified && s.opts.Now().Sub(c.CheckedAt) < s.opts.CapabilityTTL {
		return c, nil
	}
	if err != nil && !errors.Is(err, ErrNotFound) {
		return Capability{}, err
	}
	return s.VerifyCapability(ctx, probePost)
}

// VerifyCapability checks the advertised guard and, only when advertised,
// actively verifies that a mismatching precondition is refused. The result
// is recorded either way.
func (s *Service) VerifyCapability(ctx context.Context, probePost int64) (Capability, error) {
	if s.booru == nil {
		return Capability{}, fmt.Errorf("%w: no booru configured", ErrDisabled)
	}
	c := Capability{Instance: s.booru.Instance(), CheckedAt: s.opts.Now()}
	v, err := s.booru.GuardCapability(ctx)
	switch {
	case err != nil:
		c.Detail = "capability read failed: " + errClass(err)
	case v < 1 || (s.opts.Automatic && v < 2):
		c.Detail = "no conditional-update capability advertised"
	case probePost <= 0:
		c.GuardVersion, c.Detail = v, "advertised; no probe post available for active verification"
	default:
		c.GuardVersion = v
		switch perr := s.booru.VerifyPrecondition(ctx, probePost); {
		case perr == nil:
			c.Verified, c.Detail = true, "precondition refused a mismatching expected set (409)"
		default:
			c.Detail = "active verification failed: " + errClass(perr)
		}
	}
	if serr := s.store.SetCapability(ctx, c); serr != nil {
		return c, serr
	}
	if !c.Verified {
		return c, fmt.Errorf("%w: %s", ErrCapabilityUnverified, c.Detail)
	}
	return c, nil
}

func errClass(err error) string {
	for _, e := range []error{ErrPreconditionFailed, ErrAmbiguous, ErrUnauthorized, ErrRejected, ErrPostNotFound, ErrUnavailable} {
		if errors.Is(err, e) {
			return e.Error()
		}
	}
	return "error"
}

// RunReport summarises one Run.
type RunReport struct {
	Posts      int            `json:"posts"`
	Attempts   int            `json:"attempts"`
	Outcomes   map[string]int `json:"outcomes"`
	Stale      int            `json:"stale"`
	Blocked    int            `json:"blocked"`
	Superseded int            `json:"superseded"`
	Incidents  int            `json:"incidents"`
}

func (r *RunReport) count(o string) {
	if r.Outcomes == nil {
		r.Outcomes = map[string]int{}
	}
	r.Outcomes[o]++
}

// Run sends up to limit approved proposals, grouped per post and op, after
// all gates. It never sends in off/dry_run/export, in production, or —
// unless explicitly allowed for review — without a verified capability.
func (s *Service) Run(ctx context.Context, limit int) (RunReport, error) {
	if s.opts.Automatic {
		return s.runAutomatic(ctx, limit)
	}
	var rep RunReport
	requireGuard, err := s.sendAllowed()
	if err != nil {
		return rep, err
	}
	if limit <= 0 || limit > s.opts.MaxPage {
		limit = s.opts.MaxPage
	}
	approved, err := s.store.Proposals(ctx, ProposalFilter{States: []State{StateApproved}, Limit: limit})
	if err != nil {
		return rep, err
	}
	byPost := map[PostKey][]Proposal{}
	var keys []PostKey
	for _, p := range approved {
		if p.Post.Instance != s.booru.Instance() {
			continue
		}
		if _, ok := byPost[p.Post]; !ok {
			keys = append(keys, p.Post)
		}
		byPost[p.Post] = append(byPost[p.Post], p)
	}
	for _, k := range keys {
		if err := ctx.Err(); err != nil {
			return rep, err
		}
		rep.Posts++
		if err := s.runPost(ctx, k, byPost[k], requireGuard, &rep); err != nil {
			return rep, err
		}
	}
	return rep, nil
}

// runPost applies the gates and sends one post's approved proposals.
func (s *Service) runPost(ctx context.Context, k PostKey, ps []Proposal, requireGuard bool, rep *RunReport) error {
	unlock := s.lockPost(k)
	defer unlock()
	ids := func(list []Proposal) []string {
		out := make([]string, len(list))
		for i, p := range list {
			out[i] = p.ID
		}
		return out
	}
	block := func(list []Proposal, code string) error {
		n, err := s.store.SetStates(ctx, ids(list), []State{StateApproved}, ProposalUpdate{State: StateBlocked, ErrorCode: code})
		rep.Blocked += n
		return err
	}
	var guarded bool
	ledger, err := s.store.Ledger(ctx, k)
	if err != nil {
		return err
	}
	if ledger.OpenIncident {
		return nil // frozen until an operator resolves the incident; stays approved
	}
	for _, p := range ledger.Open {
		if p.State == StateSending || p.State == StateAmbiguous {
			return nil // an unsettled attempt: reconcile it before any new send
		}
	}
	// Subject gates per asset (generation, lifecycle, integrity, storage).
	var live []Proposal
	subjects := map[string]Subject{}
	for _, p := range ps {
		if s.opts.Automatic {
			if p.Op != OpAdd || p.RequestID == "" {
				if err := block([]Proposal{p}, "not_authorized"); err != nil {
					return err
				}
				continue
			}
			if err := s.authorizeAutomatic(ctx, []string{p.ID}); err != nil {
				if errors.Is(err, ErrFenced) {
					if err := block([]Proposal{p}, "fenced"); err != nil {
						return err
					}
					continue
				}
				return err
			}
		}
		sub, ok := subjects[p.AssetID]
		if !ok {
			sub, err = s.store.Subject(ctx, p.AssetID)
			if err != nil && !errors.Is(err, ErrNotFound) {
				return err
			}
			subjects[p.AssetID] = sub
		}
		if !sub.Eligible() || sub.Generation != p.AssetGeneration || sub.Revision != p.AssetRevision {
			if err := block([]Proposal{p}, "fenced"); err != nil {
				return err
			}
			continue
		}
		live = append(live, p)
	}
	if len(live) == 0 {
		return nil
	}
	post, err := s.booru.ReadPost(ctx, k.PostID)
	if err != nil {
		if errors.Is(err, ErrPostNotFound) {
			return block(live, "post_not_found")
		}
		if errors.Is(err, ErrUnauthorized) {
			return block(live, "unauthorized")
		}
		return nil // unavailable: retry on a later run
	}
	if post.Status == "deleted" {
		return block(live, "post_deleted")
	}
	if post.Held {
		return block(live, "post_held")
	}
	if requireGuard {
		if _, err := s.EnsureCapability(ctx, k.PostID); err != nil {
			if errors.Is(err, ErrCapabilityUnverified) {
				return nil // stays approved; nothing sent
			}
			return err
		}
		guarded = true
	}
	present := tagSet(post.Tags)
	if s.opts.Automatic {
		var gone []string
		for tag, origin := range ledger.Origins {
			if origin.State == OriginPresent && !present[tag] {
				gone = append(gone, tag)
			}
		}
		if len(gone) > 0 {
			if err := s.store.ObserveExternalRemovals(ctx, k, gone); err != nil {
				return err
			}
			ledger, err = s.store.Ledger(ctx, k)
			if err != nil {
				return err
			}
		}
	}
	var adds, removes []Proposal
	for _, p := range live {
		switch {
		case !expectationHolds(p.ExpectedTags, post.Tags, ledger.Origins):
			// A change appeared since planning: re-plan, never send on a
			// stale expectation.
			n, err := s.store.SetStates(ctx, []string{p.ID}, []State{StateApproved}, ProposalUpdate{State: StateStale, ErrorCode: "post_changed"})
			if err != nil {
				return err
			}
			rep.Stale += n
		case p.Op == OpAdd && ledger.Suppressed[p.Tag] != "":
			n, err := s.store.SetStates(ctx, []string{p.ID}, []State{StateApproved}, ProposalUpdate{State: StateSuperseded, ErrorCode: "suppressed"})
			if err != nil {
				return err
			}
			rep.Superseded += n
		case p.Op == OpAdd && present[p.Tag]:
			n, err := s.store.SetStates(ctx, []string{p.ID}, []State{StateApproved}, ProposalUpdate{State: StateSuperseded, ErrorCode: "already_present"})
			if err != nil {
				return err
			}
			rep.Superseded += n
		case p.Op == OpRemove && (ledger.Origins[p.Tag].State != OriginPresent || !present[p.Tag]):
			// Only tags booeluo added and that are still there.
			n, err := s.store.SetStates(ctx, []string{p.ID}, []State{StateApproved}, ProposalUpdate{State: StateSuperseded, ErrorCode: "not_booeluo_origin"})
			if err != nil {
				return err
			}
			rep.Superseded += n
		case p.Attempt >= s.opts.MaxAttempts:
			if _, err := s.store.SetStates(ctx, []string{p.ID}, []State{StateApproved}, ProposalUpdate{State: StateFailed, ErrorCode: "max_attempts"}); err != nil {
				return err
			}
		case p.Op == OpAdd:
			adds = append(adds, p)
		default:
			removes = append(removes, p)
		}
	}
	for _, group := range []struct {
		op Op
		ps []Proposal
	}{{OpAdd, adds}, {OpRemove, removes}} {
		for len(group.ps) > 0 {
			n := min(len(group.ps), s.opts.MaxTagsPerSend)
			batch := group.ps[:n]
			group.ps = group.ps[n:]
			cur, err := s.send(ctx, k, group.op, batch, post, guarded, rep)
			if err != nil {
				return err
			}
			if cur == nil {
				return nil // the post changed or the outcome is unsettled: stop for this post
			}
			post = *cur
		}
	}
	return nil
}

// send persists one attempt, sends it, reads back and records the result.
// It returns the post's readback state when the next batch may proceed.
func (s *Service) send(ctx context.Context, k PostKey, op Op, batch []Proposal, before PostState, guarded bool, rep *RunReport) (*PostState, error) {
	if s.opts.Automatic && (op != OpAdd || !guarded) {
		return nil, ErrDisabled
	}
	tags := make([]string, len(batch))
	pids := make([]string, len(batch))
	for i, p := range batch {
		tags[i], pids[i] = p.Tag, p.ID
	}
	expected := append([]string{}, before.Tags...)
	sort.Strings(expected)
	a := Attempt{Token: newToken(), Post: k, ProposalIDs: pids, Mode: s.opts.Mode, Guarded: guarded, Op: op,
		Tags: tags, ExpectedTags: expected, Automatic: s.opts.Automatic}
	if err := s.store.BeginAttempt(ctx, a); err != nil {
		if errors.Is(err, ErrFenced) || errors.Is(err, ErrConflict) {
			return nil, nil
		}
		return nil, err
	}
	rep.Attempts++
	var pre []string
	if guarded {
		pre = expected
	}
	var serr error
	if s.opts.Automatic {
		if err := s.authorizeAutomatic(ctx, pids); err != nil {
			res := AttemptResult{Token: a.Token, Outcome: OutcomeRejected, ErrorCode: "not_sent", States: map[string]ProposalUpdate{}}
			for _, id := range pids {
				res.States[id] = ProposalUpdate{State: StateSuperseded, ErrorCode: "not_sent"}
			}
			return nil, s.store.FinishAttempt(ctx, res)
		}
	}
	if op == OpAdd {
		serr = s.booru.AddTags(ctx, k.PostID, tags, pre)
	} else {
		serr = s.booru.RemoveTags(ctx, k.PostID, tags, pre)
	}
	res := AttemptResult{Token: a.Token, States: map[string]ProposalUpdate{}}
	setAll := func(st State, code string) {
		for _, id := range pids {
			res.States[id] = ProposalUpdate{State: st, ErrorCode: code}
		}
	}
	switch {
	case serr == nil:
		// Settled by the readback below.
	case errors.Is(serr, ErrPreconditionFailed):
		res.Outcome, res.HTTPStatus = OutcomePreconditionFailed, 409
		setAll(StateStale, "precondition_failed")
		rep.count(res.Outcome)
		return nil, s.store.FinishAttempt(ctx, res)
	case errors.Is(serr, ErrUnauthorized):
		res.Outcome, res.ErrorCode = OutcomeUnauthorized, "unauthorized"
		setAll(StateBlocked, "unauthorized")
		rep.count(res.Outcome)
		return nil, s.store.FinishAttempt(ctx, res)
	case errors.Is(serr, ErrRejected), errors.Is(serr, ErrPostNotFound):
		res.Outcome, res.ErrorCode = OutcomeRejected, "booru_rejected"
		setAll(StateFailed, "booru_rejected")
		rep.count(res.Outcome)
		return nil, s.store.FinishAttempt(ctx, res)
	default:
		// Ambiguous (5xx, timeout, reset, malformed): persist and
		// reconcile; never resend blindly.
		res.Outcome, res.ErrorCode = OutcomeAmbiguous, "ambiguous"
		setAll(StateAmbiguous, "ambiguous")
		rep.count(res.Outcome)
		if err := s.store.FinishAttempt(ctx, res); err != nil {
			return nil, err
		}
		return nil, nil
	}
	after, rerr := s.booru.ReadPost(ctx, k.PostID)
	if rerr != nil {
		// The Booru reported success but the readback failed: keep it
		// ambiguous so reconciliation confirms it.
		res.Outcome, res.ErrorCode = OutcomeAmbiguous, "readback_failed"
		setAll(StateAmbiguous, "readback_failed")
		rep.count(res.Outcome)
		return nil, s.store.FinishAttempt(ctx, res)
	}
	s.settle(&res, a, batch, after, false)
	rep.count(res.Outcome)
	rep.Incidents += len(res.Incidents)
	if err := s.store.FinishAttempt(ctx, res); err != nil {
		return nil, err
	}
	if len(res.Incidents) > 0 {
		return nil, nil
	}
	return &after, nil
}

// settle fills res from a readback of attempt a. reconciling is true for a
// delayed reconciliation of an ambiguous attempt (missing intended effects
// then return the proposal to approved for a fresh, gated attempt).
func (s *Service) settle(res *AttemptResult, a Attempt, batch []Proposal, after PostState, reconciling bool) {
	res.ReadbackTags, res.ReadbackChange, res.HasReadback = after.Tags, after.Change, true
	if reconciling {
		res.Outcome = OutcomeReconciled
	} else {
		res.Outcome = OutcomeApplied
	}
	rc := Reconcile(a.ExpectedTags, a.Op, a.Tags, after.Tags)
	applied := tagSet(rc.Applied)
	for _, p := range batch {
		switch {
		case applied[p.Tag]:
			res.States[p.ID] = ProposalUpdate{State: StateApplied}
			if a.Op == OpAdd {
				res.AddedOrigins = append(res.AddedOrigins, Origin{Tag: p.Tag, ProposalID: p.ID, Domain: p.Domain, State: OriginPresent})
			} else {
				res.RemovedOrigins = append(res.RemovedOrigins, p.Tag)
			}
		case reconciling:
			// Confirmed not applied: eligible for a new gated attempt.
			res.States[p.ID] = ProposalUpdate{State: StateApproved, ErrorCode: "reconciled_not_applied"}
		default:
			res.States[p.ID] = ProposalUpdate{State: StateFailed, ErrorCode: "not_applied"}
		}
	}
	if len(rc.Missing) > 0 && !reconciling {
		res.Incidents = append(res.Incidents, Incident{Post: a.Post, Kind: IncidentIntendedTagMissing, AttemptToken: a.Token, Tags: rc.Missing})
	}
	// With a verified, sent precondition the Booru applied the update only
	// on the expected set under its row lock, and an additive merge cannot
	// remove tags: later removals are other writers' edits, not lost
	// updates. Without it, any disappearance is a possible lost update.
	if len(rc.UnexpectedRemovals) > 0 && !a.Guarded {
		res.Incidents = append(res.Incidents, Incident{Post: a.Post, Kind: IncidentUnexpectedRemoval, AttemptToken: a.Token, Tags: rc.UnexpectedRemovals})
	}
}

// ---- Reconciliation ---------------------------------------------------------

// ReconcileReport summarises one reconciliation pass.
type ReconcileReport struct {
	Attempts         int `json:"attempts"`
	Settled          int `json:"settled"`
	Unreachable      int `json:"unreachable"`
	PostsChecked     int `json:"posts_checked"`
	ExternalRemovals int `json:"external_removals"`
	Incidents        int `json:"incidents"`
}

// Reconcile settles ambiguous (and crashed "sending") attempts by readback,
// then reads back up to limit posts with booeluo-added tags and records
// tags a user removed (origin closed, tag suppressed). It never sends a
// tag mutation.
func (s *Service) Reconcile(ctx context.Context, after PostKey, limit int) (ReconcileReport, PostKey, error) {
	var rep ReconcileReport
	if s.booru == nil {
		return rep, after, fmt.Errorf("%w: no booru configured", ErrDisabled)
	}
	if limit <= 0 || limit > s.opts.MaxPage {
		limit = s.opts.MaxPage
	}
	atts, err := s.store.Unfinished(ctx, s.opts.SendingTimeout, limit)
	if err != nil {
		return rep, after, err
	}
	for _, a := range atts {
		if a.Post.Instance != s.booru.Instance() {
			continue
		}
		rep.Attempts++
		if err := s.reconcileAttempt(ctx, a, &rep); err != nil {
			return rep, after, err
		}
	}
	posts, err := s.store.PostsWithOrigins(ctx, after, limit)
	if err != nil {
		return rep, after, err
	}
	next := after
	for _, k := range posts {
		next = k
		if k.Instance != s.booru.Instance() {
			continue
		}
		if err := s.observePost(ctx, k, &rep); err != nil {
			return rep, next, err
		}
	}
	if len(posts) < limit {
		next = PostKey{}
	}
	return rep, next, nil
}

func (s *Service) reconcileAttempt(ctx context.Context, a Attempt, rep *ReconcileReport) error {
	unlock := s.lockPost(a.Post)
	defer unlock()
	after, err := s.booru.ReadPost(ctx, a.Post.PostID)
	if err != nil {
		rep.Unreachable++
		return nil
	}
	var batch []Proposal
	for _, id := range a.ProposalIDs {
		p, err := s.store.Proposal(ctx, id)
		if err != nil {
			return err
		}
		if p.State == StateSending || p.State == StateAmbiguous {
			batch = append(batch, p)
		}
	}
	if len(batch) == 0 {
		return nil
	}
	res := AttemptResult{Token: a.Token, States: map[string]ProposalUpdate{}}
	s.settle(&res, a, batch, after, true)
	rep.Settled++
	rep.Incidents += len(res.Incidents)
	return s.store.FinishAttempt(ctx, res)
}

func (s *Service) observePost(ctx context.Context, k PostKey, rep *ReconcileReport) error {
	unlock := s.lockPost(k)
	defer unlock()
	ledger, err := s.store.Ledger(ctx, k)
	if err != nil {
		return err
	}
	for _, p := range ledger.Open {
		if p.State == StateSending || p.State == StateAmbiguous {
			return nil // settle the attempt first
		}
	}
	post, err := s.booru.ReadPost(ctx, k.PostID)
	if err != nil {
		rep.Unreachable++
		return nil
	}
	rep.PostsChecked++
	now := tagSet(post.Tags)
	var gone []string
	for t, o := range ledger.Origins {
		if o.State == OriginPresent && !now[t] {
			gone = append(gone, t)
		}
	}
	if len(gone) == 0 {
		return nil
	}
	sort.Strings(gone)
	rep.ExternalRemovals += len(gone)
	return s.store.ObserveExternalRemovals(ctx, k, gone)
}

// ---- Read side -----------------------------------------------------------------

// Status is the writeback status view.
type Status struct {
	Settings                 Settings
	EffectiveState           string
	BlockedReason            string
	Requests                 map[string]int
	Mode                     Mode
	Production               bool
	SendingAllowed           bool
	RequiresVerifiedCAS      bool
	AllowUnguardedReviewSend bool
	Instance                 string
	Capability               *Capability
	Stats                    Stats
	Policy                   Policy
}

// Status reports the configuration, capability and ledger counts.
func (s *Service) Status(ctx context.Context) (Status, error) {
	st := Status{Mode: s.opts.Mode, Production: s.opts.Production, Policy: s.opts.Policy,
		AllowUnguardedReviewSend: s.opts.AllowUnguardedReviewedSend}
	guard, err := s.sendAllowed()
	st.SendingAllowed, st.RequiresVerifiedCAS = err == nil, guard
	if s.booru != nil {
		st.Instance = s.booru.Instance()
		c, err := s.store.Capability(ctx, st.Instance)
		switch {
		case err == nil:
			st.Capability = &c
		case !errors.Is(err, ErrNotFound):
			return Status{}, err
		}
	}
	stats, err := s.store.Stats(ctx)
	if err != nil {
		return Status{}, err
	}
	st.Stats = stats
	if s.opts.Automatic {
		a, err := s.automaticStore()
		if err != nil {
			return Status{}, err
		}
		st.Settings, err = a.Settings(ctx)
		if err != nil {
			return Status{}, err
		}
		st.Requests, err = a.RequestCounts(ctx)
		if err != nil {
			return Status{}, err
		}
		st.RequiresVerifiedCAS = true
		st.SendingAllowed = false
		switch {
		case !st.Settings.Enabled:
			st.Mode = ModeOff
			st.EffectiveState = "disabled"
		case s.booru == nil:
			st.EffectiveState = "blocked"
			st.BlockedReason = "booru_unconfigured"
		case st.Capability == nil:
			st.EffectiveState = "checking"
			st.BlockedReason = "capability_unverified"
		case !st.Capability.Verified || st.Capability.GuardVersion < 2:
			st.EffectiveState = "blocked"
			st.BlockedReason = "capability_unverified"
		case s.opts.Now().Sub(st.Capability.CheckedAt) >= s.opts.CapabilityTTL:
			st.EffectiveState = "checking"
			st.BlockedReason = "capability_expired"
		default:
			st.EffectiveState = "enabled"
			st.SendingAllowed = true
		}
	}
	return st, nil
}

// Proposals lists proposals.
func (s *Service) Proposals(ctx context.Context, f ProposalFilter) ([]Proposal, error) {
	if f.Limit <= 0 || f.Limit > s.opts.MaxPage {
		f.Limit = s.opts.MaxPage
	}
	for _, st := range f.States {
		if !st.Valid() {
			return nil, fmt.Errorf("%w: state %q", ErrInvalidArgument, st)
		}
	}
	return s.store.Proposals(ctx, f)
}

// Proposal returns one proposal.
func (s *Service) Proposal(ctx context.Context, id string) (Proposal, error) {
	return s.store.Proposal(ctx, id)
}

// Incidents lists incidents.
func (s *Service) Incidents(ctx context.Context, openOnly bool, limit int) ([]Incident, error) {
	if limit <= 0 || limit > s.opts.MaxPage {
		limit = s.opts.MaxPage
	}
	return s.store.Incidents(ctx, openOnly, limit)
}

// ResolveIncident closes an incident (unfreezing the post).
func (s *Service) ResolveIncident(ctx context.Context, id, by, note string) (Incident, error) {
	if by == "" || len(by) > 64 || len(note) > 512 {
		return Incident{}, fmt.Errorf("%w: resolver and note", ErrInvalidArgument)
	}
	return s.store.ResolveIncident(ctx, id, by, note)
}

// expectationHolds reports whether the post's tags still equal the expected
// snapshot, ignoring tags booeluo itself added (present origins): only a
// change by another writer invalidates an expectation.
func expectationHolds(expected, current []string, origins map[string]Origin) bool {
	strip := func(tags []string) []string {
		out := make([]string, 0, len(tags))
		for _, t := range tags {
			if o, ok := origins[t]; ok && o.State == OriginPresent {
				continue
			}
			out = append(out, t)
		}
		return out
	}
	return sameSet(strip(expected), strip(current))
}
