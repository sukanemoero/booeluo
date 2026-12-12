package airegistry

import (
	"context"
	"errors"
	"regexp"
	"time"
)

var (
	ErrTestCapacity=errors.New("test_capacity_exhausted")
	ErrTestNotFound=errors.New("test_not_found")
	ErrTestMode=errors.New("test_mode_unsupported")
	ErrTestNotRunning=errors.New("test_not_running")
	ErrAIConfigDisabled=errors.New("ai_disabled")
)

var testKeyPattern=regexp.MustCompile("^[!-~]{1,128}$")

type TestRequest struct {
	Actor,Key string
	Kind Kind
	Resource Ref
	Mode string
	AllowExternal bool
	Discovery bool
	FixtureID string
	AllowBillable bool
	TestProfile Ref
}

func(t TestRequest) Validate()error{
	if len(t.Actor)==0||len(t.Actor)>128||!testKeyPattern.MatchString(t.Key)||!t.Resource.Valid()||!ValidID(t.Kind,t.Resource.ID){
		return ErrInvalidDraft
	}
	if t.Mode!="validate"&&t.Mode!="probe"&&t.Mode!="inference"{return ErrTestMode}
	if (t.Mode!="validate")!=t.AllowExternal{return ErrInvalidDraft}
	if t.Mode=="inference"{
		if t.Kind==Connections || !validFixture(t.FixtureID){return ErrInvalidDraft}
		if t.Kind==Models{if !t.TestProfile.Valid(){return ErrInvalidDraft}}else if t.TestProfile!=(Ref{}){return ErrInvalidDraft}
	}else if t.FixtureID!=""||t.AllowBillable||t.TestProfile!=(Ref{}){return ErrInvalidDraft}
	if t.Discovery&&(t.Kind!=Connections||t.Mode!="probe"){return ErrInvalidDraft}
	return nil
}

func validFixture(s string)bool{
	for _,b:=range []string{"vision","content_rating","regions","compare","embedding","semantic","affective","subject","region_embedding","enriched","rerank"}{
		if s==b+"-standard-v1"{return true}
	}
	return false
}

type TestRecord struct {
	FixtureID string `json:"fixture_id,omitempty"`
	AllowBillable bool `json:"allow_billable"`
	TestProfile Ref `json:"test_profile"`
	ProviderRecordID string `json:"provider_record_id,omitempty"`
	ReservationID string `json:"reservation_id,omitempty"`
	EstimatedUSD string `json:"estimated_usd,omitempty"`
	CostUSD string `json:"cost_usd,omitempty"`
	CostStatus string `json:"cost_status,omitempty"`
	Settlement string `json:"settlement,omitempty"`
	ObservedModel string `json:"observed_model,omitempty"`
	DurationMS int64 `json:"duration_ms,omitempty"`
	ID int64 `json:"test_id"`
	Actor string `json:"actor"`
	Kind Kind `json:"resource_type"`
	Resource Ref `json:"resource"`
	Connection Ref `json:"connection"`
	CredentialGeneration int64 `json:"credential_generation"`
	Mode string `json:"mode"`
	AllowExternal bool `json:"allow_external"`
	Discovery bool `json:"discovery"`
	Status string `json:"status"`
	Code string `json:"code,omitempty"`
	Models []string `json:"models,omitempty"`
	Stale bool `json:"stale"`
	CreatedAt time.Time `json:"created_at"`
	StartedAt *time.Time `json:"started_at,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	Lease string `json:"-"`
}

type TestResult struct {
	Status,Code string
	Models []string
}

type TestPage struct {
	Items []TestRecord `json:"items"`
	NextBefore int64 `json:"next_before,omitempty"`
}

// TestStore is the durable, bounded test queue. A claimed probe is never
// automatically replayed after an uncertain outcome or process failure.
type TestStore interface {
	EnqueueTest(context.Context,TestRequest)(TestRecord,bool,error)
	GetTest(context.Context,int64)(TestRecord,error)
	ListTests(context.Context,int64,int)(TestPage,error)
	CancelTest(context.Context,int64)(TestRecord,error)
	ClaimTest(context.Context)(TestRecord,bool,error)
	CheckTestRunning(context.Context,int64,string)error
	FinishTest(context.Context,int64,string,TestResult)error
	PruneTests(context.Context)error
}
