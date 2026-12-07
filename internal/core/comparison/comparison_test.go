package comparison

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/sukanemoero/booeluo/internal/core/transfer"
)

const (
	o  = "00000000-0000-4000-8000-000000000001"
	c1 = "00000000-0000-4000-8000-000000000002"
	c2 = "00000000-0000-4000-8000-000000000003"
	c3 = "00000000-0000-4000-8000-000000000004"
)

func TestPlanPairsBoundedNoSelfNoDuplicates(t *testing.T) {
	origin := ImageRef{AssetID: o, Revision: 1}
	cands := []Candidate{
		{CandidateID: "x1", Image: ImageRef{AssetID: o, Revision: 1}}, // self
		{CandidateID: "x2", Image: ImageRef{AssetID: c1, Revision: 1}},
		{CandidateID: "x3", Image: ImageRef{AssetID: c1, Revision: 1}}, // duplicate
		{CandidateID: "x4", Image: ImageRef{AssetID: "bad", Revision: 1}},
		{CandidateID: "x5", Image: ImageRef{AssetID: c2, Revision: 2}},
		{CandidateID: "x6", Image: ImageRef{AssetID: c3, Revision: 1}},
	}
	pairs, skipped, err := PlanPairs(origin, cands, 2)
	if err != nil || len(pairs) != 2 || skipped != 4 {
		t.Fatalf("%+v %d %v", pairs, skipped, err)
	}
	if pairs[0].Key != "p01" || pairs[0].B.AssetID != c1 || pairs[1].B.AssetID != c2 || pairs[1].CandidateID != "x5" {
		t.Fatalf("%+v", pairs)
	}
	for _, p := range pairs {
		if p.A != origin {
			t.Fatal("every pair starts at the origin (no candidate-candidate pairs)")
		}
	}
	if _, _, err := PlanPairs(origin, cands, MaxPairs+1); err == nil {
		t.Fatal("pair bound")
	}
}

func j(d Dimension, v Verdict) Judgment { return Judgment{Dimension: d, Verdict: v} }

func TestApplyPolicy(t *testing.T) {
	styleOnly := Result{Character: j(DimCharacter, LikelySame), Work: j(DimWork, LikelySame), Evidence: []Evidence{
		{Dimension: DimCharacter, Relation: Supporting, Cue: "art_style", Image: "both"},
		{Dimension: DimWork, Relation: Supporting, Cue: "background", Image: "both"},
	}}
	p := ApplyPolicy(styleOnly)
	if p.Character.Verdict != Inconclusive || p.Character.Adjustment != "style_or_background_only" || p.Character.ModelVerdict != LikelySame ||
		p.Work.Verdict != Inconclusive || p.Work.Adjustment != "no_work_specific_support" {
		t.Fatalf("%+v", p)
	}
	// Same character via hair does not make the same work.
	charOnly := Result{Character: j(DimCharacter, LikelySame), Work: j(DimWork, LikelySame), Evidence: []Evidence{
		{Dimension: DimCharacter, Relation: Supporting, Cue: "hair", Image: "both"},
		{Dimension: DimWork, Relation: Supporting, Cue: "outfit", Image: "both"},
	}}
	p = ApplyPolicy(charOnly)
	if p.Character.Verdict != LikelySame || p.Work.Verdict != Inconclusive {
		t.Fatalf("%+v", p)
	}
	conflict := Result{Character: j(DimCharacter, LikelySame), Work: j(DimWork, LikelySame), Evidence: []Evidence{
		{Dimension: DimCharacter, Relation: Supporting, Cue: "hair", Image: "both"},
		{Dimension: DimCharacter, Relation: Conflicting, Cue: "eyes", Image: "b"},
		{Dimension: DimWork, Relation: Supporting, Cue: "franchise_marker", Image: "both"},
	}}
	p = ApplyPolicy(conflict)
	if p.Character.Adjustment != "conflicting_evidence" || p.Work.Verdict != LikelySame {
		t.Fatalf("%+v", p)
	}
	diff := ApplyPolicy(Result{Character: j(DimCharacter, LikelyDifferent), Work: j(DimWork, Inconclusive)})
	if diff.Character.Verdict != LikelyDifferent || diff.Character.Adjustment != "" {
		t.Fatalf("%+v", diff)
	}
	if err := ValidateResult(p); err != nil {
		t.Fatal(err)
	}
	bad := p
	bad.Evidence = append(bad.Evidence, Evidence{Dimension: "artist", Relation: Supporting, Cue: "hair", Image: "a"})
	if ValidateResult(bad) == nil {
		t.Fatal("unknown dimension")
	}
}

func TestCleanNote(t *testing.T) {
	n := CleanNote("a\nb\x00c " + strings.Repeat("x", 300))
	if strings.ContainsAny(n, "\n\x00") || len([]rune(n)) != MaxNoteRunes {
		t.Fatalf("%q", n)
	}
}

func TestTransferRequire(t *testing.T) {
	ctx := context.Background()
	if err := transfer.Require(ctx, transfer.Static{o: true, c1: true}, o, c1); err != nil {
		t.Fatal(err)
	}
	if err := transfer.Require(ctx, transfer.Static{o: true}, o, c1); !errors.Is(err, transfer.ErrNotApproved) {
		t.Fatal(err)
	}
	if err := transfer.Require(ctx, nil, o); !errors.Is(err, transfer.ErrNotApproved) {
		t.Fatal("nil checker denies")
	}
}
