package airegistry

import (
    "context"
    "errors"
    "time"
)

var ErrRuntimeUnavailable = errors.New("managed_runtime_unavailable")

type PublicationRequest struct {
    SourceRevision int64 `json:"source_revision"`
    ExpectedActiveRevision int64 `json:"expected_active_revision"`
}
type Publication struct {
    Revision int64 `json:"revision"`
    SourceRevision int64 `json:"source_revision"`
    PreviousRevision int64 `json:"previous_revision"`
    Action string `json:"action"`
    RuntimeVerified bool `json:"runtime_verified"`
}
type RoleObservation struct {
    Role string `json:"role"`
    InstanceID string `json:"instance_id"`
    ObservedRevision int64 `json:"observed_revision"`
    SeenAt time.Time `json:"seen_at"`
    Clients map[string]int `json:"clients"`
}
type ActiveConfiguration struct {
    Configuration Configuration `json:"configuration"`
    DraftRevision int64 `json:"draft_revision"`
    Observations []RoleObservation `json:"observations"`
    RuntimeVerified bool `json:"runtime_verified"`
}
type Publisher interface {
    ActiveConfiguration(context.Context)(ActiveConfiguration,error)
    PublishConfiguration(context.Context,PublicationRequest,bool,string)(Publication,error)
}
