package jobs

// CapacityWait is emitted only by native budget admission before a reservation
// was made or any provider call was sent. It is not a provider failure.
// The account is an internal scheduling key, not a client-facing diagnostic.
type CapacityWait struct{ Account string }

func (*CapacityWait) Error() string { return "waiting for provider capacity" }

// RetryUsed returns execution claims charged to the retry budget during the
// current job retry epoch. Never use it as an attempt identity or fence.
func (s Step) RetryUsed() int { return s.Attempt - s.CapacityDeferrals }
