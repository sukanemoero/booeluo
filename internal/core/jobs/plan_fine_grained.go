package jobs

const (
	P2FineGrainedPlanVersion        = "p2-semantic-v5"
	P2FineGrainedRefreshPlanVersion = "p2-semantic-v5-refresh"
	P2EmbedSubjectStep              = "embed_subject"
	P2EmbedRegionStep               = "embed_region"
	P2EmbedEnrichedStep             = "embed_enriched"
)

func fineGrainedSteps(b SemanticBindings, snapshotDependency string) []StepSpec {
	return []StepSpec{
		{Name: P2EmbedSubjectStep, DependsOn: []string{snapshotDependency}, ProfileID: b.Subject, Optional: true, MaxAttempts: 4},
		{Name: P2EmbedRegionStep, DependsOn: []string{P2RegionDetectStep}, FanIn: P2RegionDetectStep, ProfileID: b.RegionEmbedding, Optional: true, MaxAttempts: 4},
		{Name: P2EmbedEnrichedStep, DependsOn: []string{snapshotDependency}, ProfileID: b.Enriched, Optional: true, MaxAttempts: 4},
	}
}

func p2FineGrainedPlan(b SemanticBindings) Plan {
	p := p2RepresentationPlan(b)
	p.Version = P2FineGrainedPlanVersion
	p.Steps = append(p.Steps, fineGrainedSteps(b, P2SnapshotStep)...)
	return p
}

// Refresh uses existing semantic evidence and whole derivative; it runs
// region detection/crops again but does not rerun vision or comparison.
func p2FineGrainedRefresh(b SemanticBindings) Plan {
	p := p2RepresentationRefresh(b)
	p.Version = P2FineGrainedRefreshPlanVersion
	p.Steps = append(p.Steps, p2V3BranchSteps(P2VerifyStoredStep, P2VerifyStoredStep, "", b)[0])
	p.Steps = append(p.Steps, fineGrainedSteps(b, P2VerifyStoredStep)...)
	return p
}
