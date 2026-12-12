package views

import (
	"encoding/json"
	"time"
)

type RelationshipPage struct {
	AssetID string `json:"asset_id"`
	Revision int `json:"asset_revision"`
	AnalysisState string `json:"analysis_state"`
	Relationships []ImageRelationship `json:"relationships"`
	NextCursor string `json:"next_cursor,omitempty"`
}
type ImageRelationship struct {
	ID string `json:"id"`
	Relation string `json:"relation"`
	Direction string `json:"direction"`
	Verdict string `json:"verdict"`
	Algorithm string `json:"algorithm"`
	RelatedAssetID string `json:"related_asset_id"`
	RelatedRevision int `json:"related_asset_revision"`
	RelatedLink string `json:"related_asset_link"`
	Evidence json.RawMessage `json:"evidence"`
	CreatedAt time.Time `json:"created_at"`
}
