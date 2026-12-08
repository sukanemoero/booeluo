package writeback

import (
	"context"
	"errors"
	"time"
)

// Settings is the durable singleton shared by API and workers. Revision is an
// authorization epoch, not an optimistic UI revision.
type Settings struct {
	Enabled   bool      `json:"enabled"`
	Revision  int64     `json:"revision"`
	UpdatedAt time.Time `json:"updated_at"`
	UpdatedBy string    `json:"updated_by"`
}

type Request struct {
	ID, AssetID, SnapshotID, Actor, ClaimToken string
	Revision                                   int
	Generation, SettingsRevision               int64
	Post                                       PostKey
	Failures                                   int
}

// AutomationStore extends the audit ledger with bounded durable requests.
// It does not introduce another broker or a replacement job scheduler.
type AutomationStore interface {
	Store
	Bootstrap(context.Context, bool) error
	Settings(context.Context) (Settings, error)
	SetEnabled(context.Context, bool, string) (Settings, error)
	ClaimRequest(context.Context, time.Duration) (Request, error)
	FinishRequest(context.Context, Request, string, string, bool, time.Duration) error
	RequestSubject(context.Context, Request) (Subject, error)
	RequestProposals(context.Context, string) ([]Proposal, error)
	AuthorizeProposals(context.Context, []string) (bool, error)
	RequestCounts(context.Context) (map[string]int, error)
}

func UnionPolicy() Policy {
	return Policy{Version: "writeback.union.v2", Technical: DomainPolicy{Enabled: true, Auto: true},
		Semantic: DomainPolicy{Enabled: true, Auto: true}, Identity: DomainPolicy{Enabled: true, Auto: true}}
}

func (s *Service) automaticStore() (AutomationStore, error) {
	a, ok := s.store.(AutomationStore)
	if !s.opts.Automatic || !ok {
		return nil, ErrDisabled
	}
	return a, nil
}

func (s *Service) Bootstrap(ctx context.Context, enabled bool) error {
	a, err := s.automaticStore()
	if err != nil {
		return err
	}
	return a.Bootstrap(ctx, enabled)
}
func (s *Service) SetEnabled(ctx context.Context, enabled bool, actor string) (Settings, error) {
	a, err := s.automaticStore()
	if err != nil {
		return Settings{}, err
	}
	return a.SetEnabled(ctx, enabled, actor)
}

func (s *Service) runAutomatic(ctx context.Context, limit int) (RunReport, error) {
	var report RunReport
	a, err := s.automaticStore()
	if err != nil {
		return report, err
	}
	if limit <= 0 || limit > s.opts.MaxPage {
		limit = s.opts.MaxPage
	}
	for i := 0; i < limit; i++ {
		if err := ctx.Err(); err != nil {
			return report, err
		}
		r, err := a.ClaimRequest(ctx, s.opts.SendingTimeout)
		if errors.Is(err, ErrNotFound) {
			break
		}
		if err != nil {
			return report, err
		}
		state, reason, failure := s.processRequest(ctx, a, r, &report)
		if failure && r.Failures+1 >= s.opts.MaxAttempts {
			state = "failed"
			reason = "max_attempts"
		}
		delay := time.Duration(1<<min(r.Failures+1, 6)) * time.Second
		if err := a.FinishRequest(ctx, r, state, reason, failure, delay); err != nil {
			return report, err
		}
	}
	return report, nil
}

func (s *Service) processRequest(ctx context.Context, a AutomationStore, r Request, report *RunReport) (string, string, bool) {
	settings, err := a.Settings(ctx)
	if err != nil {
		return "blocked", "settings_unavailable", true
	}
	if !settings.Enabled || settings.Revision != r.SettingsRevision {
		return "skipped", "settings_changed", false
	}
	if s.booru == nil {
		return "blocked", "booru_unconfigured", true
	}
	if r.Post.Instance != s.booru.Instance() {
		return "blocked", "instance_mismatch", true
	}
	sub, err := a.RequestSubject(ctx, r)
	if errors.Is(err, ErrFenced) || errors.Is(err, ErrNotFound) {
		return "stale", "snapshot_or_asset_changed", false
	}
	if err != nil {
		return "blocked", "store_unavailable", true
	}
	if !sub.Eligible() {
		return "blocked", "not_eligible", true
	}
	post, err := s.booru.ReadPost(ctx, r.Post.PostID)
	if err != nil {
		return "blocked", "booru_unavailable", true
	}
	if post.Status == "deleted" || post.Held {
		return "blocked", "post_unavailable", true
	}
	ledger, err := a.Ledger(ctx, r.Post)
	if err != nil {
		return "blocked", "store_unavailable", true
	}
	if ledger.OpenIncident {
		return "blocked", "open_incident", true
	}
	for _, p := range ledger.Open {
		if p.State == StateSending || p.State == StateAmbiguous {
			return "blocked", "reconciliation_pending", false
		}
	}
	// Use the same fresh native read for external-removal suppression and
	// planning. A second read can miss a removal between observations.
	var gone []string
	present := tagSet(post.Tags)
	for tag, origin := range ledger.Origins {
		if origin.State == OriginPresent && !present[tag] {
			gone = append(gone, tag)
		}
	}
	if len(gone) > 0 {
		if err := a.ObserveExternalRemovals(ctx, r.Post, gone); err != nil {
			return "blocked", "suppression_failed", true
		}
		ledger, err = a.Ledger(ctx, r.Post)
		if err != nil {
			return "blocked", "store_unavailable", true
		}
	}
	filtered, _, err := automaticDesired(sub)
	if err != nil {
		return "failed", "invalid_snapshot", false
	}
	plan := Plan(PlanInput{Subject: sub, Post: post, Ledger: ledger, Desired: filtered, Policy: UnionPolicy(), Mode: ModeGuardedAuto})
	for i := range plan.Proposals {
		plan.Proposals[i].RequestID = r.ID
	}
	if _, err := a.InsertProposals(ctx, plan.Proposals); err != nil {
		return "blocked", "plan_failed", true
	}
	ps, err := a.RequestProposals(ctx, r.ID)
	if err != nil {
		return "blocked", "store_unavailable", true
	}
	var ready []Proposal
	for _, p := range ps {
		if p.State == StateApproved && p.Op == OpAdd {
			ready = append(ready, p)
		}
		if p.State == StateSending || p.State == StateAmbiguous {
			return "blocked", "reconciliation_pending", false
		}
	}
	if len(ready) > 0 {
		report.Posts++
		if err := s.runPost(ctx, r.Post, ready, true, report); err != nil {
			return "blocked", "dispatch_failed", true
		}
		ps, err = a.RequestProposals(ctx, r.ID)
		if err != nil {
			return "blocked", "store_unavailable", true
		}
	}
	// Ignore historical stale attempts if a replacement intent has settled.
	latest := map[string]Proposal{}
	applied := false
	for _, p := range ps {
		latest[p.Tag] = p
		if p.State == StateApplied {
			applied = true
		}
	}
	for _, p := range latest {
		switch p.State {
		case StateSending, StateAmbiguous:
			return "blocked", "reconciliation_pending", false
		case StateApproved:
			return "blocked", "capability_or_dispatch_blocked", true
		case StateStale:
			if !present[p.Tag] && ledger.Suppressed[p.Tag] == "" {
				return "queued", "replan_required", true
			}
		case StateBlocked, StateFailed:
			return "failed", p.ErrorCode, false
		}
	}
	// A competing request can take the open slot between read and insert.
	for _, p := range plan.Proposals {
		if _, ok := latest[p.Tag]; !ok {
			return "queued", "other_request_pending", true
		}
	}
	for _, skip := range plan.Skipped {
		if skip.Reason == SkipOpenProposal {
			if _, ok := latest[skip.Tag]; !ok {
				return "queued", "other_request_pending", true
			}
		}
	}

	if applied {
		return "applied", "", false
	}
	return "no_change", "", false
}

// Authorize immediately before network dispatch as well as transactionally in
// BeginAttempt. The durable sending transition is the admission boundary: an
// already-started call is reconciled, never falsely reported as undone.
func (s *Service) authorizeAutomatic(ctx context.Context, ids []string) error {
	a, err := s.automaticStore()
	if err != nil {
		return err
	}
	ok, err := a.AuthorizeProposals(ctx, ids)
	if err != nil {
		return err
	}
	if !ok {
		return ErrFenced
	}
	return nil
}

// automaticDesired retains evidence acceptance and excludes unconfirmed identity.
func automaticDesired(sub Subject) ([]Desired, []Skip, error) {
	// Technical evidence is pinned in the adopted snapshot, not read from an
	// unrelated later classification.
	sub.TechnicalTags = nil
	desired, skips, err := DesiredFromSubject(sub)
	if err != nil {
		return nil, skips, err
	}
	out := desired[:0]
	for _, d := range desired {
		if d.Domain == DomainIdentity && d.Source != "snapshot:human_confirmed" && d.Source != "entity:human_confirmed" {
			continue
		}
		out = append(out, d)
	}
	return out, skips, nil
}
