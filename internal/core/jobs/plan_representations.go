package jobs

const (
	P2RepresentationPlanVersion        = "p2-semantic-v4"
	P2RepresentationRefreshPlanVersion = "p2-semantic-v4-refresh"
	P2EmbedSemanticStep                = "embed_semantic"
	P2EmbedAffectiveStep               = "embed_affective"
)

// p2RepresentationPlan keeps the v3 DAG and adds two independent optional
// text documents after the immutable snapshot. Existing plans are unchanged.
func p2RepresentationPlan(b SemanticBindings) Plan {
	p := p2SemanticV3(b)
	p.Version = P2RepresentationPlanVersion
	p.Steps = append(p.Steps,
		StepSpec{Name: P2EmbedSemanticStep, DependsOn: []string{P2SnapshotStep}, ProfileID: b.Semantic, Optional: true, MaxAttempts: 4},
		StepSpec{Name: P2EmbedAffectiveStep, DependsOn: []string{P2SnapshotStep}, ProfileID: b.Affective, Optional: true, MaxAttempts: 4},
	)
	return p
}

// A refresh re-embeds the current snapshot, without resending the original
// or rerunning vision. Missing evidence is recorded on optional steps.
func p2RepresentationRefresh(b SemanticBindings) Plan {
	return Plan{Version: P2RepresentationRefreshPlanVersion, Steps: []StepSpec{
		{Name: P2VerifyStoredStep, MaxAttempts: P2VerifyStoredMaxAttempts},
		{Name: P2EmbedSemanticStep, DependsOn: []string{P2VerifyStoredStep}, ProfileID: b.Semantic, Optional: true, MaxAttempts: 4},
		{Name: P2EmbedAffectiveStep, DependsOn: []string{P2VerifyStoredStep}, ProfileID: b.Affective, Optional: true, MaxAttempts: 4},
	}}
}
