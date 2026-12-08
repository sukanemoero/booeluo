package writeback

import (
	"encoding/json"
	"fmt"
	"sort"
)

// Desired is a tag the adopted results want on the post.
type Desired struct {
	Domain   Domain
	Tag      string // raw (sanitized by Plan)
	Source   string // e.g. "snapshot:accepted_by_policy", "classification"
	Evidence []string
}

// Skip is a desired tag that produced no proposal, with the reason.
type Skip struct {
	Domain Domain `json:"domain"`
	Tag    string `json:"tag"`
	Reason string `json:"reason"`
}

// Skip reasons.
const (
	SkipUnsafe          = "unsafe_tag"
	SkipDomainDisabled  = "domain_disabled"
	SkipAlreadyPresent  = "already_present"
	SkipSuppressed      = "suppressed"
	SkipOpenProposal    = "open_proposal"
	SkipDeniedNamespace = "denied_namespace"
)

// deniedNamespaces never produce proposals: artist and source claims need
// reliable provenance, and rating/meta are not tags.
var deniedNamespaces = map[string]bool{
	"artist": true, "circle": true, "source": true, "rating": true, "meta": true, "metadata": true, "faults": true,
}

// identityNamespaces are identity claims (stronger evidence, own policy).
var identityNamespaces = map[string]bool{"character": true, "copyright": true, "work": true}

// snapshotContent is the subset of semantic.Content writeback reads.
type snapshotContent struct {
	Tags []struct {
		Namespace string `json:"namespace"`
		Tag       string `json:"tag"`
		State     string `json:"state"`
		Evidence  []struct {
			ObservationID string `json:"observation_id"`
		} `json:"evidence"`
	} `json:"tags"`
	Entities []struct {
		Ref struct {
			EntityType string `json:"entity_type"`
			Namespace  string `json:"namespace"`
			Name       string `json:"name"`
		} `json:"ref"`
		State          string   `json:"state"`
		ObservationIDs []string `json:"observation_ids"`
	} `json:"entities"`
}

// adopted semantic states that may become proposals (booru_source tags are
// already Booru facts; candidates, readback-only and rejected never are).
var proposableStates = map[string]bool{"accepted_by_policy": true, "human_confirmed": true}

// DesiredFromSubject extracts desired tags from the subject's adopted
// results: technical tags of the latest classification, adopted snapshot
// tags (general namespaces -> semantic, character/copyright/work ->
// identity, denied namespaces skipped) and human-confirmed character/work
// entities (identity).
func DesiredFromSubject(s Subject) ([]Desired, []Skip, error) {
	var out []Desired
	var skips []Skip
	for _, t := range s.TechnicalTags {
		out = append(out, Desired{Domain: DomainTechnical, Tag: t, Source: "classification:" + s.TechnicalPolicy})
	}
	if len(s.SnapshotContent) > 0 {
		var c snapshotContent
		if err := json.Unmarshal(s.SnapshotContent, &c); err != nil {
			return nil, nil, fmt.Errorf("%w: snapshot content: %v", ErrInvalidArgument, err)
		}
		for _, t := range c.Tags {
			if !proposableStates[t.State] {
				continue
			}
			ev := make([]string, 0, len(t.Evidence))
			for _, e := range t.Evidence {
				ev = append(ev, e.ObservationID)
			}
			switch {
			case deniedNamespaces[t.Namespace]:
				skips = append(skips, Skip{Domain: DomainSemantic, Tag: t.Tag, Reason: SkipDeniedNamespace})
			case identityNamespaces[t.Namespace]:
				out = append(out, Desired{Domain: DomainIdentity, Tag: t.Tag, Source: "snapshot:" + t.State, Evidence: ev})
			default:
				out = append(out, Desired{Domain: DomainSemantic, Tag: t.Tag, Source: "snapshot:" + t.State, Evidence: ev})
			}
		}
		for _, e := range c.Entities {
			if e.State != "human_confirmed" || e.Ref.Name == "" {
				continue
			}
			if e.Ref.EntityType != "character" && e.Ref.EntityType != "work" {
				if e.Ref.EntityType == "artist" {
					skips = append(skips, Skip{Domain: DomainIdentity, Tag: e.Ref.Name, Reason: SkipDeniedNamespace})
				}
				continue
			}
			out = append(out, Desired{Domain: DomainIdentity, Tag: e.Ref.Name, Source: "entity:human_confirmed", Evidence: e.ObservationIDs})
		}
	}
	return out, skips, nil
}

// PlanInput is everything Plan needs; Plan itself is pure.
type PlanInput struct {
	Subject Subject
	Post    PostState
	Ledger  PostLedger
	Desired []Desired
	Policy  Policy
	Mode    Mode
}

// PlanResult is the planner's output.
type PlanResult struct {
	Proposals []NewProposal
	Skipped   []Skip
}

// Plan computes proposals: an add for every eligible desired tag that is
// not on the post, not suppressed and has no open proposal; a remove only
// for a tag booeluo added (present origin), that is still on the post, that
// no domain desires any more, and only when the origin domain allows
// removals. Manual and unknown-origin tags are never touched.
func Plan(in PlanInput) PlanResult {
	var res PlanResult
	present := tagSet(in.Post.Tags)
	open := map[string]bool{}
	for _, p := range in.Ledger.Open {
		open[string(p.Op)+"\x00"+p.Tag] = true
	}
	expected := append([]string(nil), in.Post.Tags...)
	sort.Strings(expected)
	desiredAny := map[string]bool{}
	seen := map[string]bool{}
	type cand struct {
		d   Desired
		tag string
	}
	var adds []cand
	for _, d := range in.Desired {
		tag, err := SanitizeTag(d.Tag)
		if err != nil {
			res.Skipped = append(res.Skipped, Skip{Domain: d.Domain, Tag: clip(d.Tag), Reason: SkipUnsafe})
			continue
		}
		desiredAny[tag] = true
		if seen[tag] {
			continue
		}
		seen[tag] = true
		dp := in.Policy.Domain(d.Domain)
		switch {
		case !dp.Enabled:
			res.Skipped = append(res.Skipped, Skip{Domain: d.Domain, Tag: tag, Reason: SkipDomainDisabled})
		case present[tag]:
			res.Skipped = append(res.Skipped, Skip{Domain: d.Domain, Tag: tag, Reason: SkipAlreadyPresent})
		case in.Ledger.Suppressed[tag] != "":
			res.Skipped = append(res.Skipped, Skip{Domain: d.Domain, Tag: tag, Reason: SkipSuppressed})
		case open[string(OpAdd)+"\x00"+tag]:
			res.Skipped = append(res.Skipped, Skip{Domain: d.Domain, Tag: tag, Reason: SkipOpenProposal})
		default:
			adds = append(adds, cand{d, tag})
		}
	}
	for _, c := range adds {
		dp := in.Policy.Domain(c.d.Domain)
		ev, _ := json.Marshal(map[string]any{"source": c.d.Source, "observations": c.d.Evidence})
		res.Proposals = append(res.Proposals, NewProposal{
			Post: in.Subject.Post, AssetID: in.Subject.AssetID, AssetRevision: in.Subject.Revision,
			AssetGeneration: in.Subject.Generation, SnapshotID: in.Subject.SnapshotID, Domain: c.d.Domain,
			Op: OpAdd, Tag: c.tag, PolicyVersion: in.Policy.Version, ExpectedTags: expected,
			ExpectedChange: in.Post.Change, HasChange: true, Evidence: ev,
			AutoApprove: in.Mode == ModeGuardedAuto && dp.Auto,
		})
	}
	origins := make([]string, 0, len(in.Ledger.Origins))
	for t := range in.Ledger.Origins {
		origins = append(origins, t)
	}
	sort.Strings(origins)
	for _, t := range origins {
		o := in.Ledger.Origins[t]
		dp := in.Policy.Domain(o.Domain)
		if o.State != OriginPresent || !present[t] || desiredAny[t] || !dp.Enabled || !dp.AllowRemove ||
			open[string(OpRemove)+"\x00"+t] {
			continue
		}
		ev, _ := json.Marshal(map[string]any{"source": "no_longer_desired", "origin_proposal": o.ProposalID})
		res.Proposals = append(res.Proposals, NewProposal{
			Post: in.Subject.Post, AssetID: in.Subject.AssetID, AssetRevision: in.Subject.Revision,
			AssetGeneration: in.Subject.Generation, SnapshotID: in.Subject.SnapshotID, Domain: o.Domain,
			Op: OpRemove, Tag: t, PolicyVersion: in.Policy.Version, ExpectedTags: expected,
			ExpectedChange: in.Post.Change, HasChange: true, Evidence: ev,
			AutoApprove: in.Mode == ModeGuardedAuto && dp.Auto,
		})
	}
	return res
}

// Reconciliation is the classification of a readback against an attempt.
type Reconciliation struct {
	Applied []string // intended tags whose effect is visible
	Missing []string // intended tags whose effect is not visible
	// UnexpectedRemovals are tags that were on the post before the send
	// and are gone now although no intent removed them (possible lost
	// update; never restored automatically).
	UnexpectedRemovals []string
}

// Reconcile classifies a readback: before is the post's tag set read just
// before the send (the attempt's expected tags), op/tags the intent, after
// the readback.
func Reconcile(before []string, op Op, tags []string, after []string) Reconciliation {
	var r Reconciliation
	now := tagSet(after)
	intended := tagSet(tags)
	for _, t := range tags {
		if (op == OpAdd) == now[t] {
			r.Applied = append(r.Applied, t)
		} else {
			r.Missing = append(r.Missing, t)
		}
	}
	for _, t := range before {
		if !now[t] && !(op == OpRemove && intended[t]) {
			r.UnexpectedRemovals = append(r.UnexpectedRemovals, t)
		}
	}
	sort.Strings(r.UnexpectedRemovals)
	return r
}
