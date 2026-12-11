package jobs

import "testing"

func TestCapacityDeferralRetryBudget(t *testing.T) {
	s := Step{Attempt: 12, MaxAttempts: 3, CapacityDeferrals: 10}
	if s.RetryUsed() != 2 || !ShouldRetry(CategoryTransient, s.RetryUsed(), s.MaxAttempts) {
		t.Fatalf("retry count: %+v", s)
	}
	s.Attempt++
	if ShouldRetry(CategoryTransient, s.RetryUsed(), s.MaxAttempts) {
		t.Fatal("genuine attempts must still exhaust the budget")
	}
}
