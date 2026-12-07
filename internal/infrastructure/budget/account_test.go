package budget

import (
	"strings"
	"testing"
)

func TestAccountSpecDefaults(t *testing.T) {
	a := AccountSpec{CapUSD: "5.00"}.WithDefaults()
	if a.MaxAttempts != DefaultMaxAttempts || a.MaxLogicalAttempts != DefaultMaxLogicalAttempts ||
		a.MaxConcurrentPaid != DefaultMaxConcurrentPaid || a.CapUSD != "5.00" || a.Opening != nil {
		t.Fatalf("defaults %+v", a)
	}
	if DefaultMaxAttempts != 10000 || DefaultMaxLogicalAttempts != 5 || DefaultMaxConcurrentPaid != 1 {
		t.Fatal("documented defaults changed (provider file reference: 10000, 5, 1)")
	}
	if err := a.Validate(); err != nil {
		t.Fatal(err)
	}
	// Set values are kept, and WithDefaults is idempotent.
	b := AccountSpec{CapUSD: "1", MaxAttempts: 7, MaxLogicalAttempts: 2, MaxConcurrentPaid: 3,
		Opening: &Opening{Ref: "legacy-campaign-2026-12", SpentUSD: "1.25", Attempts: 40}}
	if got := b.WithDefaults(); got != b || got.WithDefaults() != got {
		t.Fatalf("WithDefaults changed set values: %+v", got)
	}
	if err := b.Validate(); err != nil {
		t.Fatal(err)
	}
	// No cap is never defaulted: an account without a cap is invalid.
	if err := (AccountSpec{}).WithDefaults().Validate(); err == nil || !strings.Contains(err.Error(), "cap_usd") {
		t.Fatalf("missing cap: %v", err)
	}
}

func TestAccountSpecValidate(t *testing.T) {
	ok := func() AccountSpec { return AccountSpec{CapUSD: "5.00"}.WithDefaults() }
	for _, capUSD := range []string{"0", "5", "5.00", "99999.999999999", "0.000000001"} {
		a := ok()
		a.CapUSD = capUSD
		if err := a.Validate(); err != nil {
			t.Errorf("cap %q: %v", capUSD, err)
		}
	}
	for name, tc := range map[string]struct {
		edit func(*AccountSpec)
		want string
	}{
		"empty cap":            {func(a *AccountSpec) { a.CapUSD = "" }, "cap_usd"},
		"negative cap":         {func(a *AccountSpec) { a.CapUSD = "-1" }, "cap_usd"},
		"exponent cap":         {func(a *AccountSpec) { a.CapUSD = "1e3" }, "cap_usd"},
		"currency cap":         {func(a *AccountSpec) { a.CapUSD = "$5" }, "cap_usd"},
		"too large cap":        {func(a *AccountSpec) { a.CapUSD = "100000" }, "cap_usd"},
		"too precise cap":      {func(a *AccountSpec) { a.CapUSD = "1.0000000001" }, "cap_usd"},
		"spaces in cap":        {func(a *AccountSpec) { a.CapUSD = " 5.00" }, "cap_usd"},
		"negative attempts":    {func(a *AccountSpec) { a.MaxAttempts = -1 }, "max_attempts"},
		"negative logical":     {func(a *AccountSpec) { a.MaxLogicalAttempts = -1 }, "max_logical_attempts"},
		"negative concurrency": {func(a *AccountSpec) { a.MaxConcurrentPaid = -1 }, "max_concurrent_paid"},
		"concurrency too high": {func(a *AccountSpec) { a.MaxConcurrentPaid = MaxConcurrentPaidLimit + 1 }, "max_concurrent_paid"},
		"opening without ref":  {func(a *AccountSpec) { a.Opening = &Opening{SpentUSD: "1"} }, "opening.ref"},
		"opening ref spaces":   {func(a *AccountSpec) { a.Opening = &Opening{Ref: "two words", SpentUSD: "1"} }, "opening.ref"},
		"opening bad amount":   {func(a *AccountSpec) { a.Opening = &Opening{Ref: "r", SpentUSD: "-1"} }, "opening.spent_usd"},
		"opening no amount":    {func(a *AccountSpec) { a.Opening = &Opening{Ref: "r"} }, "opening.spent_usd"},
		"opening attempts":     {func(a *AccountSpec) { a.Opening = &Opening{Ref: "r", SpentUSD: "1", Attempts: -1} }, "opening.attempts"},
	} {
		a := ok()
		tc.edit(&a)
		if err := a.Validate(); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want an error naming %s", name, err, tc.want)
		}
	}
	// Limits at their bounds.
	a := ok()
	a.MaxConcurrentPaid = MaxConcurrentPaidLimit
	if err := a.Validate(); err != nil {
		t.Error(err)
	}
	// Without WithDefaults the zero limits are invalid, and every problem
	// is reported at once.
	err := (AccountSpec{CapUSD: "x", Opening: &Opening{}}).Validate()
	if err == nil {
		t.Fatal("zero spec accepted")
	}
	for _, want := range []string{"cap_usd", "max_attempts", "max_logical_attempts", "max_concurrent_paid", "opening.ref", "opening.spent_usd"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("combined error does not name %s: %v", want, err)
		}
	}
}

func TestValidAccountID(t *testing.T) {
	for _, id := range []string{"default", "a", "local-gpu_2", "a" + strings.Repeat("b", 62)} {
		if !ValidAccountID(id) {
			t.Errorf("%q refused", id)
		}
	}
	for _, id := range []string{"", "Default", "1st", "-x", "a b", "a.b", "a" + strings.Repeat("b", 63), "a\n"} {
		if ValidAccountID(id) {
			t.Errorf("%q accepted", id)
		}
	}
}
