package airegistry

import (
	"errors"
	"testing"
	"time"
)

func TestResolve(t *testing.T) {
	now := time.Unix(100, 0)
	refA, refB := Ref{"alpha", 1}, Ref{"beta", 2}
	strategy := Ref{"fixed", 1}
	a := Candidate{Ref: refA, ExecutionID: "alpha-v1", Binding: "embedding",
		Contract: "embedding-v1", Space: "space-a", Role: "both",
		Scopes: []string{"text", "full"}, Priority: 10, RegisteredAt: now,
		Enabled: true, PolicyAllowed: true}
	b := a
	b.Ref, b.ExecutionID = refB, "beta-v2"
	req := Requirement{Binding: "embedding", Contract: "embedding-v1",
		Space: "space-a", Scope: "text", Role: "query"}

	for _, tt := range []struct {
		name string
		selection Selection
		change func(*View)
		want Ref
		source string
		err error
	}{
		{name: "stable ID tie break", want: refA, source: "first_eligible"},
		{name: "priority", change: func(v *View) { v.Profiles[0].Priority = 1 }, want: refB, source: "first_eligible"},
		{name: "registration time", change: func(v *View) { v.Profiles[0].RegisteredAt = now.Add(-time.Second) }, want: refB, source: "first_eligible"},
		{name: "explicit", selection: Selection{Profile: &refB}, want: refB, source: "explicit"},
		{name: "default", change: func(v *View) { v.Default.Profile = &refB }, want: refB, source: "default"},
		{name: "strategy", selection: Selection{Strategy: &strategy}, want: refB, source: "strategy"},
		{name: "default strategy", change: func(v *View) { v.Default.Strategy = &strategy }, want: refB, source: "strategy"},
		{name: "conflicting explicit", selection: Selection{Profile: &refA, Strategy: &strategy}, err: ErrConflict},
		{name: "disabled explicit", selection: Selection{Profile: &refB}, change: func(v *View) { v.Profiles[0].Enabled = false }, err: ErrNotConfigured},
		{name: "denied default never falls through", change: func(v *View) { v.Default.Profile = &refB; v.Profiles[0].PolicyAllowed = false }, err: ErrNotAllowed},
		{name: "incompatible default never falls through", change: func(v *View) { v.Default.Profile = &refB; v.Profiles[0].Space = "other" }, err: ErrIncompatible},
		{name: "strategy primary incompatible", selection: Selection{Strategy: &strategy}, change: func(v *View) { v.Profiles[0].Role = "document" }, err: ErrIncompatible},
		{name: "auto excludes denied candidate", change: func(v *View) { v.Profiles[1].PolicyAllowed = false }, want: refB, source: "first_eligible"},
		{name: "auto excludes wrong space", change: func(v *View) { v.Profiles[1].Space = "other" }, want: refB, source: "first_eligible"},
		{name: "auto excludes wrong scope", change: func(v *View) { v.Profiles[1].Scopes = []string{"full"} }, want: refB, source: "first_eligible"},
		{name: "no fallback by default", change: func(v *View) { v.AutoFirst = false }, err: ErrNotConfigured},
		{name: "empty registry", change: func(v *View) { v.Profiles = nil }, err: ErrNotConfigured},
		{name: "partial page", change: func(v *View) { v.Complete = false }, err: ErrIncompleteView},
		{name: "duplicate candidate", change: func(v *View) { v.Profiles = append(v.Profiles, v.Profiles[0]) }, err: ErrConflict},
	} {
		t.Run(tt.name, func(t *testing.T) {
			v := View{Revision: 7, Binding: "embedding", AutoFirst: true, Complete: true,
				Profiles: []Candidate{b, a}, Strategies: []Strategy{{Ref: strategy,
					Binding: "embedding", Primary: refB, Enabled: true}}}
			if tt.change != nil {
				tt.change(&v)
			}
			got, err := Resolve(req, tt.selection, v)
			if !errors.Is(err, tt.err) {
				t.Fatalf("error = %v, want %v", err, tt.err)
			}
			if tt.err != nil {
				if got != (Resolution{}) {
					t.Fatalf("failed resolution returned identity: %+v", got)
				}
				return
			}
			if got.Profile != tt.want || got.Source != tt.source || got.Release != 7 {
				t.Fatalf("resolution = %+v, want %v %s", got, tt.want, tt.source)
			}
			if got.ExecutionID != map[Ref]string{refA: "alpha-v1", refB: "beta-v2"}[tt.want] {
				t.Fatalf("wrong execution identity: %+v", got)
			}
			if (tt.source == "strategy" && got.Strategy != strategy) ||
				(tt.source != "strategy" && got.Strategy != (Ref{})) {
				t.Fatalf("wrong strategy identity: %+v", got)
			}
		})
	}
}
