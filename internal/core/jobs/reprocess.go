package jobs

import (
	"errors"
	"strconv"
)

const ReprocessScope = "POST/v1/assets/reprocess"

var ErrRepairIneligible = errors.New("repair source or capability is not eligible")

// ReprocessRequest describes an explicit current-revision repair or
// reprocess. The caller cannot submit an arbitrary plan document.
type ReprocessRequest struct {
	Principal    string
	Admin        bool
	AssetID      string
	Revision     int
	Generation   int64
	Target       string
	SourceJobID  string
	SourceStepID string
	Key          string
	TraceID      string
	Bindings     SemanticBindings
}

// IntentHash excludes current configuration; a replay always returns the
// original bound plan and cannot silently become a different request.
func (r ReprocessRequest) IntentHash() [32]byte {
	return RequestHash("asset-reprocess.v1", r.AssetID, strconv.Itoa(r.Revision),
		strconv.FormatInt(r.Generation, 10), r.Target, r.SourceJobID, r.SourceStepID)
}
