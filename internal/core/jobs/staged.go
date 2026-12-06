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

// StagingUsage is what one principal holds in staging: the bytes and the
// number of its staged inputs whose files are retained (not released or
// discarded).
type StagingUsage struct {
	Bytes int64
	Files int
}

// StagingQuota bounds one principal's StagingUsage. A zero field is
// unlimited; the zero value bounds nothing (e.g. an admin).
type StagingQuota struct {
	MaxBytes int64
	MaxFiles int
}

// Unlimited reports whether q bounds nothing.
func (q StagingQuota) Unlimited() bool { return q.MaxBytes <= 0 && q.MaxFiles <= 0 }

// Admits reports whether one more input of size bytes fits next to u.
func (q StagingQuota) Admits(u StagingUsage, size int64) bool {
	if q.MaxBytes > 0 && u.Bytes+size > q.MaxBytes {
		return false
	}
	if q.MaxFiles > 0 && u.Files+1 > q.MaxFiles {
		return false
	}
	return true
}
