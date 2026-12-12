package jobs

// p2-semantic-v3 (S4 integration): p2-semantic-v2 plus the optional region
// and ACG comparison branches, each a bounded fan-out (at most
// P2V3MaxRegions regions and P2V3MaxComparePairs pairs). Nothing in the
// whole-image path waits for them: snapshot keeps exactly the v2
// dependencies, so a failed, skipped or unapproved region/comparison
// branch only records missing evidence.
//
//	ingestion ──► metadata (optional) ───────────────────────────────────┐
//	    └──► verify_stored ──► attributes ──► vision (optional) ─────────┤
//	                                │   ├──► embed_image (opt) ──► index ├──► snapshot
//	                                │   │                          (opt) │
//	                                │   └──► region_detect (optional, fan-out region ≤ 8)
//	                                │          └──► region_analyze × N (optional children, local crop)
//	                                └ index ──► compare_select (optional, fan-out comparison ≤ 8)
//	                                              └──► compare_pair × N (optional children)
//
// region_detect and compare_select also wait for vision as an optional
// dependency (the "characters" selection mode reads its classification).
// region_detect needs the whole-image derivative attributes writes;
// compare_select needs the origin vector index makes searchable.
//
// p2-semantic-v3-refresh runs the same region and comparison steps for a
// revision that is already stored and analysed (its whole-image
// derivative and indexed vector exist): verify_stored, then both branches.
// It is created by the analysis refresh endpoint, never by an upload, and
// repeats no whole-image provider call.
const (
	// P2SemanticV3PlanVersion names the upload plan with regions and
	// comparison.
	P2SemanticV3PlanVersion = "p2-semantic-v3"
	// P2SemanticV3RefreshPlanVersion names the region/comparison refresh
	// of an already stored revision.
	P2SemanticV3RefreshPlanVersion = "p2-semantic-v3-refresh"

	// P2RegionDetectStep detects regions and fans out region_analyze.
	P2RegionDetectStep = "region_detect"
	// P2RegionAnalyzeStep crops one region (child of region_detect).
	P2RegionAnalyzeStep = "region_analyze"
	// P2CompareSelectStep plans origin-candidate pairs and fans out
	// compare_pair.
	P2CompareSelectStep = "compare_select"
	// P2ComparePairStep compares one pair (child of compare_select).
	P2ComparePairStep = "compare_pair"

	// P2DetectProfileID is the pinned VLM region detector profile
	// (OpenRouter Qwen, structured output, reasoning off).
	P2DetectProfileID = "or-qwen4-detect-v1"
	// P2CompareProfileID is the pinned ACG comparison profile (v2: max_tokens
	// 1536; v1 truncated live at 640 and stays in the registry unchanged).
	P2CompareProfileID = "or-qwen4-compare-v2"

	// P2V3MaxRegions bounds the region fan-out.
	P2V3MaxRegions = 8
	// P2V3MaxComparePairs bounds the comparison fan-out.
	P2V3MaxComparePairs = 8

	P2RegionDetectMaxAttempts  = 4
	P2RegionAnalyzeMaxAttempts = 4
	P2CompareSelectMaxAttempts = 4
	P2ComparePairMaxAttempts   = 3
)

// p2V3BranchSteps returns region_detect (after detectAfter) and
// compare_select (after compareAfter); vision is the optional dependency
// ("" for none). The region children carry no profile: region embedding
// is not enabled in v3 (crops and region observations only, nothing sent).
// region_detect binds b.Detect and the compare_pair children b.Compare.
func p2V3BranchSteps(detectAfter, compareAfter, vision string, b SemanticBindings) []StepSpec {
	det := StepSpec{Name: P2RegionDetectStep, DependsOn: []string{detectAfter}, ProfileID: b.Detect,
		MaxAttempts: P2RegionDetectMaxAttempts, Optional: true,
		FanOut: &FanOutSpec{Kind: BranchRegion, MaxChildren: P2V3MaxRegions, ChildrenOptional: true,
			Child: ChildTemplate{Name: P2RegionAnalyzeStep, MaxAttempts: P2RegionAnalyzeMaxAttempts}}}
	cmp := StepSpec{Name: P2CompareSelectStep, DependsOn: []string{compareAfter}, MaxAttempts: P2CompareSelectMaxAttempts,
		Optional: true,
		FanOut: &FanOutSpec{Kind: BranchComparison, MaxChildren: P2V3MaxComparePairs, ChildrenOptional: true,
			Child: ChildTemplate{Name: P2ComparePairStep, ProfileID: b.Compare, MaxAttempts: P2ComparePairMaxAttempts}}}
	if vision != "" {
		det.OptionalDependsOn = []string{vision}
		cmp.OptionalDependsOn = []string{vision}
	}
	return []StepSpec{det, cmp}
}

// P2SemanticV3Plan returns p2-semantic-v3: the p2-semantic-v2 steps
// unchanged, followed by the region and comparison branches, with the
// pinned profiles (DefaultSemanticBindings).
func P2SemanticV3Plan() Plan { return p2SemanticV3(DefaultSemanticBindings()) }

func p2SemanticV3(b SemanticBindings) Plan {
	steps := p2SemanticV2(b).Steps
	steps = append(steps, p2V3BranchSteps(P2AttributesStep, P2IndexStep, P2VisionStep, b)...)
	return Plan{Version: P2SemanticV3PlanVersion, Steps: steps}
}

// P2SemanticV3RefreshPlan returns p2-semantic-v3-refresh: verify_stored,
// then the region and comparison branches of an analysed revision, with
// the pinned profiles (DefaultSemanticBindings).
func P2SemanticV3RefreshPlan() Plan { return p2SemanticV3Refresh(DefaultSemanticBindings()) }

func p2SemanticV3Refresh(b SemanticBindings) Plan {
	steps := []StepSpec{{Name: P2VerifyStoredStep, MaxAttempts: P2VerifyStoredMaxAttempts}}
	steps = append(steps, p2V3BranchSteps(P2VerifyStoredStep, P2VerifyStoredStep, "", b)...)
	return Plan{Version: P2SemanticV3RefreshPlanVersion, Steps: steps}
}

// VerifiesStored reports whether plan v has the verify_stored step: every
// semantic upload plan and stored-revision refresh plan.
func VerifiesStored(v string) bool {
	if _, ok := ReprocessTarget(v); ok {
		return true
	}
	return StoresPermanently(v) || v == P2SemanticV3RefreshPlanVersion || v == P2RepresentationRefreshPlanVersion || v == P2FineGrainedRefreshPlanVersion || v == P2ContentRatingRefreshPlanVersion || v == P2IndependentRatingRefreshVersion
}

// HasRegionBranches reports whether plan v has region or comparison
// steps.
func HasRegionBranches(v string) bool {
	if target, ok := ReprocessTarget(v); ok {
		return target == P2RegionDetectStep || target == P2EmbedRegionStep || target == P2CompareSelectStep
	}
	return v == P2SemanticV3PlanVersion || v == P2SemanticV3RefreshPlanVersion || v == P2RepresentationPlanVersion || v == P2FineGrainedPlanVersion || v == P2FineGrainedRefreshPlanVersion || v == P2IndependentRatingPlanVersion
}
