package jobs

import "time"

// StagedRevision is the durable state of a staged mock input (an asset of
// source type staged_mock and its revision), as seen by staging cleanup.
type StagedRevision struct {
	AssetID    string
	Revision   int
	StorageRef string
	// Active is true while both the asset and the revision are active
	// (jobs may still be created for or retried on it).
	Active bool
	// Referenced is true while a job bound to the revision is not terminal
	// (pending, queued, running, retry_wait or cancel_requested).
	Referenced bool
	// CreatedAt is the revision's creation time (database time).
	CreatedAt time.Time
}

// StagedCursor continues a listing of releasable staged revisions after
// the given (creation time, asset ID).
type StagedCursor struct {
	CreatedAt time.Time
	AssetID   string
}
