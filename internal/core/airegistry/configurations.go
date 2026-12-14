package airegistry

import (
	"context"
	"time"
)

// Configuration is a sealed candidate snapshot, not runtime readiness.
// Both defaults and bindings read the same canonical snapshot.
type Configuration struct {
	Revision int64 `json:"revision"`
	Profiles []ConfigurationProfile `json:"profiles"`
	Strategies []Ref `json:"strategies"`
	Bindings []ConfigurationBinding `json:"bindings"`
	Actor string `json:"actor,omitempty"`
	CreatedAt *time.Time `json:"created_at,omitempty"`
}

type ConfigurationProfile struct {
	Profile Ref `json:"profile"`
	Priority int `json:"priority"`
}

type ConfigurationBinding struct {
	Binding string `json:"capability"`
	DefaultProfile *Ref `json:"default_profile,omitempty"`
	DefaultStrategy *Ref `json:"default_strategy,omitempty"`
	AutoFirst bool `json:"auto_first_eligible"`
}

type ConfigurationEdit struct {
	ExpectedRevision int64 `json:"expected_revision"`
	Profiles []ConfigurationProfile `json:"profiles"`
	Strategies []Ref `json:"strategies"`
	Bindings []ConfigurationBinding `json:"bindings"`
}

type ConfigurationPage struct {
	Items []Configuration `json:"items"`
	NextBefore int64 `json:"next_before,omitempty"`
}

type ConfigurationValidation struct {
	Revision int64 `json:"revision"`
	Valid bool `json:"valid"`
	ExecutionProfiles []string `json:"execution_profiles"`
	// Offline checks cannot establish provider/model availability.
	RuntimeVerified bool `json:"runtime_verified"`
}

type ConfigurationPreview struct {
	Revision int64 `json:"revision"`
	Requirement Requirement `json:"requirement"`
	Requested Selection `json:"requested"`
}

type ConfigurationManager interface {
	DraftConfiguration(context.Context)(Configuration,error)
	SaveConfiguration(context.Context,ConfigurationEdit,bool,string)(Configuration,error)
	ValidateConfiguration(context.Context,int64)(ConfigurationValidation,error)
	PreviewConfiguration(context.Context,ConfigurationPreview)(Resolution,error)
	ListConfigurations(context.Context,int64,int)(ConfigurationPage,error)
}
