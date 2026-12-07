package budget

import (
	"errors"
	"fmt"
	"regexp"
)

// Defaults of a native budget account.
const (
	DefaultMaxAttempts        = 10000
	DefaultMaxLogicalAttempts = 5
	DefaultMaxConcurrentPaid  = 1
	MaxConcurrentPaidLimit    = 64
)

var (
	accountIDRe = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,62}$`)
	// capRe is a plain decimal that fits numeric(14, 9).
	capRe = regexp.MustCompile(`^[0-9]{1,5}(\.[0-9]{1,9})?$`)
	refRe = regexp.MustCompile(`^[!-~]{1,128}$`)
)

// ValidAccountID reports whether id is a budget account id.
func ValidAccountID(id string) bool { return accountIDRe.MatchString(id) }

// AccountSpec is the configured policy of one native budget account
// (provider file, budget.accounts.<id>). The account identity is the id:
// it is independent of provider connections and of their credentials, so
// rotating a key or pointing several connections at one account never
// creates a fresh allowance.
type AccountSpec struct {
	// CapUSD is the total spending cap (plain decimal string).
	CapUSD string `yaml:"cap_usd"`
	// MaxAttempts bounds the reservations ever admitted.
	MaxAttempts int `yaml:"max_attempts"`
	// MaxLogicalAttempts bounds the reservations of one logical request
	// (one job step across its retries).
	MaxLogicalAttempts int `yaml:"max_logical_attempts"`
	// MaxConcurrentPaid bounds the open paid reservations across every
	// process sharing the account.
	MaxConcurrentPaid int `yaml:"max_concurrent_paid"`
	// Opening is the explicit import of spending that happened before the
	// native ledger (for example under the legacy campaign ledger).
	Opening *Opening `yaml:"opening"`
}

// Opening is an operator statement of earlier spending. It is applied once,
// when the account is created, and recorded with the account.
type Opening struct {
	Ref      string `yaml:"ref"`
	SpentUSD string `yaml:"spent_usd"`
	Attempts int    `yaml:"attempts"`
}

// WithDefaults fills unset limits.
func (a AccountSpec) WithDefaults() AccountSpec {
	if a.MaxAttempts == 0 {
		a.MaxAttempts = DefaultMaxAttempts
	}
	if a.MaxLogicalAttempts == 0 {
		a.MaxLogicalAttempts = DefaultMaxLogicalAttempts
	}
	if a.MaxConcurrentPaid == 0 {
		a.MaxConcurrentPaid = DefaultMaxConcurrentPaid
	}
	return a
}

// Validate checks the spec (after WithDefaults).
func (a AccountSpec) Validate() error {
	var errs []error
	if !capRe.MatchString(a.CapUSD) {
		errs = append(errs, errors.New(`cap_usd must be a plain decimal string such as "5.00" (at most 99999.999999999)`))
	}
	if a.MaxAttempts < 1 {
		errs = append(errs, errors.New("max_attempts must be at least 1"))
	}
	if a.MaxLogicalAttempts < 1 {
		errs = append(errs, errors.New("max_logical_attempts must be at least 1"))
	}
	if a.MaxConcurrentPaid < 1 || a.MaxConcurrentPaid > MaxConcurrentPaidLimit {
		errs = append(errs, fmt.Errorf("max_concurrent_paid must be between 1 and %d", MaxConcurrentPaidLimit))
	}
	if o := a.Opening; o != nil {
		if !refRe.MatchString(o.Ref) {
			errs = append(errs, errors.New("opening.ref must be 1..128 printable characters without spaces"))
		}
		if !capRe.MatchString(o.SpentUSD) {
			errs = append(errs, errors.New("opening.spent_usd must be a plain decimal string"))
		}
		if o.Attempts < 0 {
			errs = append(errs, errors.New("opening.attempts must not be negative"))
		}
	}
	return errors.Join(errs...)
}
