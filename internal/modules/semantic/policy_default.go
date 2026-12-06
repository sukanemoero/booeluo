package semantic

import "github.com/sukanemoero/booeluo/internal/core/evidence"

// DefaultPolicyVersion names DefaultPolicy.
const DefaultPolicyVersion = "fusion.v1"

// DefaultPolicy is the provisional fusion policy shared by the snapshot
// step (worker-attributes) and the API (cmd/api): computed unscored
// technical facts are adopted; a scored kind adopts only above its
// threshold; unscored model tags (vision) stay candidates until a human
// confirms them. Changing it is a new version (Reconcile re-fuses).
func DefaultPolicy() Policy {
	return Policy{Version: DefaultPolicyVersion, AcceptComputedUnscored: true, Thresholds: map[evidence.ScoreKind]Threshold{
		evidence.ScoreTaggerProbability: {Value: 0.7},
		evidence.ScoreModelConfidence:   {Value: 0.8},
	}}
}
