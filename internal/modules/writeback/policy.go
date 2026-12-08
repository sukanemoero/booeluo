package writeback

import (
	"errors"
	"fmt"
	"time"
)

// DomainPolicy is the eligibility of one domain.
type DomainPolicy struct {
	// Enabled: the domain produces proposals.
	Enabled bool
	// Auto: in guarded_auto, proposals are approved by policy (otherwise
	// they wait for review).
	Auto bool
	// AllowRemove: booeluo may propose removing tags it added for this
	// domain once they are no longer desired.
	AllowRemove bool
}

// Policy is the per-domain writeback policy.
type Policy struct {
	Version   string
	Technical DomainPolicy
	Semantic  DomainPolicy
	Identity  DomainPolicy
}

// Domain returns the policy of d (zero = disabled for unknown domains).
func (p Policy) Domain(d Domain) DomainPolicy {
	switch d {
	case DomainTechnical:
		return p.Technical
	case DomainSemantic:
		return p.Semantic
	case DomainIdentity:
		return p.Identity
	}
	return DomainPolicy{}
}

// DefaultPolicy: technical and semantic proposals enabled, identity
// disabled (character/work claims need stronger evidence), nothing auto,
// no removals.
func DefaultPolicy() Policy {
	return Policy{Version: "writeback.v1",
		Technical: DomainPolicy{Enabled: true},
		Semantic:  DomainPolicy{Enabled: true},
	}
}

// Options configures the Service.
type Options struct {
	// Automatic is used by application composition; legacy constructors are
	// retained only for diagnostic/test compatibility, never config-selected.
	Automatic bool
	Mode      Mode
	Policy    Policy
	// Production restricts legacy sends; automatic sends always require guard v2.
	Production bool
	// AllowUnguardedReviewedSend lets review mode send human-approved
	// proposals to a Booru without a verified conditional-update
	// capability (accepting the documented lost-update race). Default
	// false; refused in production.
	AllowUnguardedReviewedSend bool
	// CapabilityTTL: a capability verification older than this is redone
	// before guarded sending. Default 10 minutes.
	CapabilityTTL time.Duration
	// MaxAttempts bounds sends per proposal (default 3).
	MaxAttempts int
	// SendingTimeout: a proposal still "sending" after this is treated as
	// ambiguous by reconciliation (crashed sender). Default 5 minutes.
	SendingTimeout time.Duration
	// MaxTagsPerSend bounds one attempt (default 16, max 64).
	MaxTagsPerSend int
	// MaxPage bounds list/export pages (default 500).
	MaxPage int
	// Now is the clock (tests).
	Now func() time.Time
}

func (o *Options) defaults() {
	if o.Mode == "" {
		o.Mode = ModeOff
	}
	if o.Policy.Version == "" {
		v := o.Policy
		o.Policy = DefaultPolicy()
		if v != (Policy{}) {
			o.Policy.Technical, o.Policy.Semantic, o.Policy.Identity = v.Technical, v.Semantic, v.Identity
		}
	}
	if o.CapabilityTTL <= 0 {
		o.CapabilityTTL = 10 * time.Minute
	}
	if o.MaxAttempts <= 0 {
		o.MaxAttempts = 3
	}
	if o.SendingTimeout <= 0 {
		o.SendingTimeout = 5 * time.Minute
	}
	if o.MaxTagsPerSend <= 0 {
		o.MaxTagsPerSend = 16
	}
	if o.MaxPage <= 0 {
		o.MaxPage = 500
	}
	if o.Now == nil {
		o.Now = time.Now
	}
}

// Validate checks the options (after defaults).
func (o Options) Validate() error {
	var errs []error
	if !o.Mode.Valid() {
		errs = append(errs, fmt.Errorf("writeback: unknown mode %q", o.Mode))
	}
	if !o.Automatic && o.Production && o.Mode == ModeGuardedAuto {
		errs = append(errs, errors.New("writeback: guarded_auto is refused in production"))
	}
	if o.Production && o.AllowUnguardedReviewedSend {
		errs = append(errs, errors.New("writeback: allow_unguarded_reviewed_send is refused in production"))
	}
	if o.AllowUnguardedReviewedSend && o.Mode != ModeReview {
		errs = append(errs, errors.New("writeback: allow_unguarded_reviewed_send applies to review mode only"))
	}
	if o.MaxTagsPerSend > 64 {
		errs = append(errs, errors.New("writeback: max tags per send must be <= 64"))
	}
	if o.Mode == ModeGuardedAuto {
		for _, d := range []Domain{DomainTechnical, DomainSemantic, DomainIdentity} {
			if dp := o.Policy.Domain(d); dp.Auto && !dp.Enabled {
				errs = append(errs, fmt.Errorf("writeback: domain %s is auto but not enabled", d))
			}
		}
	}
	return errors.Join(errs...)
}
