package jobs

import "time"

// RetryPolicy computes capped exponential backoff with full jitter.
type RetryPolicy struct {
	// Base is the delay before the first retry (attempt 1 failed).
	Base time.Duration
	// Max caps the delay.
	Max time.Duration
}

// Delay returns the delay before the next attempt after attempt (1-based)
// failed. rnd must return a value in [0, 1); it is injected so callers and
// tests control randomness. The result is in [0, min(Max, Base*2^(attempt-1))].
func (p RetryPolicy) Delay(attempt int, rnd func() float64) time.Duration {
	if p.Base <= 0 || p.Max <= 0 {
		return 0
	}
	if attempt < 1 {
		attempt = 1
	}
	d := p.Base
	for i := 1; i < attempt && d < p.Max; i++ {
		d *= 2
	}
	if d > p.Max {
		d = p.Max
	}
	if rnd == nil {
		return d
	}
	r := rnd()
	if r < 0 || r >= 1 {
		r = 0
	}
	return time.Duration(float64(d) * r)
}

// ShouldRetry reports whether a failure in the given category after attempt
// attempts out of maxAttempts schedules another attempt. Permanent failures
// and exhausted attempts are terminal.
func ShouldRetry(category ErrorCategory, attempt, maxAttempts int) bool {
	return category == CategoryTransient && attempt < maxAttempts
}
