package jobs

import (
	"context"
	"time"
)

// Phase is a bounded, non-sensitive execution checkpoint. It describes
// work actually reached by an attempt, not an estimate of model progress.
type Phase string

const (
	PhaseHandlerRunning     Phase = "handler_running"
	PhaseProfileValidation  Phase = "profile_validation"
	PhaseInputPreparation   Phase = "input_preparation"
	PhaseTransferApproval   Phase = "transfer_approval"
	PhaseBatchPrepare       Phase = "batch_prepare"
	PhaseBatchValidate      Phase = "batch_validate"
	PhaseBudgetReservation  Phase = "budget_reservation"
	PhaseProviderRecord     Phase = "provider_request_record"
	PhaseProviderCall       Phase = "provider_call"
	PhaseProviderEncoding   Phase = "provider_request_encoding"
	PhaseProviderHTTP       Phase = "provider_http_exchange"
	PhaseProviderRead       Phase = "provider_response_read"
	PhaseProviderValidation Phase = "provider_response_validation"
	PhaseProviderSettlement Phase = "provider_settlement"
	PhaseHandlerFinalize    Phase = "handler_finalize"
	PhaseResultCommit       Phase = "result_commit"
)

const StepPhaseEvent = "step.phase_changed"

func (p Phase) Valid() bool {
	switch p {
	case PhaseHandlerRunning, PhaseProfileValidation, PhaseInputPreparation,
		PhaseTransferApproval, PhaseBatchPrepare, PhaseBatchValidate,
		PhaseBudgetReservation, PhaseProviderRecord, PhaseProviderCall,
		PhaseProviderEncoding, PhaseProviderHTTP, PhaseProviderRead,
		PhaseProviderValidation, PhaseProviderSettlement, PhaseHandlerFinalize,
		PhaseResultCommit:
		return true
	}
	return false
}

// PhaseUnits is a measured count within one local phase; it is never a
// job-wide percentage, a token prediction, or evidence of a committed result.
type PhaseUnits struct {
	Unit      string `json:"unit"`
	Completed int    `json:"completed"`
	Total     int    `json:"total"`
}

type PhaseCheckpoint struct {
	Phase    Phase       `json:"phase"`
	Progress *PhaseUnits `json:"progress,omitempty"`
}

func (p PhaseCheckpoint) Valid() bool {
	if !p.Phase.Valid() {
		return false
	}
	if p.Progress == nil {
		return true
	}
	u := p.Progress
	return (p.Phase == PhaseBatchPrepare || p.Phase == PhaseBatchValidate) &&
		u.Unit == "items" && u.Total > 0 && u.Total <= 64 &&
		u.Completed >= 0 && u.Completed <= u.Total
}

// PhaseReporter is deliberately best-effort. Business state, budget gates,
// result commits and acknowledgments remain authoritative and independent.
type PhaseReporter func(context.Context, PhaseCheckpoint)
type phaseReporterKey struct{}

// WithPhaseReporter binds a reporter to one attempt, never to a global worker.
func WithPhaseReporter(ctx context.Context, report PhaseReporter) context.Context {
	if report == nil {
		return ctx
	}
	return context.WithValue(ctx, phaseReporterKey{}, report)
}

func reportCheckpoint(ctx context.Context, p PhaseCheckpoint) {
	if ctx.Err() != nil || !p.Valid() {
		return
	}
	if report, ok := ctx.Value(phaseReporterKey{}).(PhaseReporter); ok {
		report(ctx, p)
	}
}

func ReportPhase(ctx context.Context, phase Phase) {
	reportCheckpoint(ctx, PhaseCheckpoint{Phase: phase})
}

func ReportBatchProgress(ctx context.Context, phase Phase, completed, total int) {
	reportCheckpoint(ctx, PhaseCheckpoint{Phase: phase,
		Progress: &PhaseUnits{Unit: "items", Completed: completed, Total: total}})
}

// RequestedRouting contains only operator-configured, typed routing fields.
// It is not the upstream response, a URL, or a claim of the resolved endpoint.
type RequestedRouting struct {
	Only              []string `json:"only,omitempty"`
	RequireParameters *bool    `json:"require_parameters,omitempty"`
	DataCollection    string   `json:"data_collection,omitempty"`
	ZDR               *bool    `json:"zdr,omitempty"`
	AllowFallbacks    *bool    `json:"allow_fallbacks,omitempty"`
}

// ProviderAttempt is the safe, latest recorded external request of a step
// attempt. A dispatched record is not proof the HTTP request reached a model.
// Unknown or unreported fields remain nil, not zero-valued success claims.
type ProviderAttempt struct {
	ID               string           `json:"id"`
	Capability       string           `json:"capability"`
	RequestClass     string           `json:"request_class"`
	Connection       string           `json:"connection"`
	Model            string           `json:"model"`
	RequestedRouting RequestedRouting `json:"requested_routing"`
	State            string           `json:"state"`
	HTTPStatus       *int             `json:"http_status"`
	DurationMS       *int64           `json:"duration_ms"`
	ErrorCode        string           `json:"error_code,omitempty"`
	FailureClass     string           `json:"failure_class,omitempty"`
	CostStatus       string           `json:"cost_status,omitempty"`
	Settlement       string           `json:"settlement,omitempty"`
	CreatedAt        *time.Time       `json:"created_at"`
	FinishedAt       *time.Time       `json:"finished_at"`
}

// StepExecution is an internal read model keyed by step ID and bound to
// the exact attempt/generation/token. Do not serialize the internal token.
type StepExecution struct {
	Attempt              int
	DispatchGeneration   int64
	FencingToken         int64
	Checkpoint           PhaseCheckpoint
	PhaseObservedAt      *time.Time
	FirstCheckpointAt    *time.Time
	PhaseEventSeq        *int64
	WorkerRole           string
	Provider             *ProviderAttempt
	ProviderRequestCount int64
}

func (e StepExecution) Matches(st Step) bool {
	return st.Attempt > 0 && e.Attempt == st.Attempt &&
		e.DispatchGeneration == st.DispatchGeneration && e.FencingToken == st.FencingToken
}
