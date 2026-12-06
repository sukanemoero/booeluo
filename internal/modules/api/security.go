package api

// S2 security-image: the separate status dimensions of an upload job
// (knowledge/10 section 2): durable acceptance, security, ingestion,
// computed attributes and AI are reported side by side; none of them is
// folded into another or into a percentage.

import (
	"context"
	"errors"

	"github.com/sukanemoero/booeluo/internal/core/jobs"
	"github.com/sukanemoero/booeluo/internal/core/storage"
	"github.com/sukanemoero/booeluo/internal/core/uploadsec"
)

// securityView is the upload security dimension. State is "pending" until
// the gate decided, then the latest verdict's state (passed, rejected_*,
// blocked_*). No scan progress is invented.
type securityView struct {
	State            string  `json:"state"`
	Code             *string `json:"code"`
	Message          string  `json:"message"`
	DecidedAt        *string `json:"decided_at"`
	Engine           *string `json:"engine"`
	SignatureVersion *int64  `json:"signature_version"`
	PreviewAvailable bool    `json:"preview_available"`
}

// dimensionsView reports each status dimension of the job.
type dimensionsView struct {
	// Acceptance is "staged": the job exists only after the durable
	// receipt (staged file + job + outbox) committed.
	Acceptance string        `json:"acceptance"`
	Security   *securityView `json:"security,omitempty"`
	// Ingestion: queued, running, retry_wait, needs_reconciliation,
	// duplicate, failed, stored, canceled (storage plans only).
	Ingestion *string `json:"ingestion,omitempty"`
	// Attributes is the computed-attributes step state (attributes plans).
	Attributes *string `json:"attributes,omitempty"`
	// AI is "disabled" when the plan has no AI step, else the AI step state.
	AI string `json:"ai"`
}

func (s *Server) jobDimensions(ctx context.Context, j jobs.Job, steps []jobs.Step, rec *storage.Record) (*dimensionsView, error) {
	// Only staged uploads stored permanently have all dimensions (a P0
	// job may be a fixture job without any receipt).
	if !jobs.StoresPermanently(j.PlanVersion) {
		return nil, nil
	}
	d := &dimensionsView{Acceptance: "staged", AI: "disabled"}
	for _, st := range steps {
		state := string(st.State)
		switch st.Name {
		case jobs.P1IngestionStep:
			v := ingestionState(st, rec)
			d.Ingestion = &v
		case jobs.P2AttributesStep:
			d.Attributes = &state
		case jobs.P0EmbeddingStep:
			d.AI = state
		}
	}
	if s.st.Security != nil {
		v, err := s.st.Security.Latest(ctx, j.AssetID, j.AssetRevision)
		switch {
		case errors.Is(err, jobs.ErrNotFound):
			d.Security = &securityView{State: "pending", Message: "waiting for the security check"}
		case err != nil:
			return nil, err
		default:
			sv := &securityView{State: string(v.State), Code: optString(v.Code), Message: v.State.Message(),
				DecidedAt: optTimestamp(&v.DecidedAt), Engine: optString(v.Engine.Name)}
			if v.Engine.SignatureVersion > 0 {
				n := v.Engine.SignatureVersion
				sv.SignatureVersion = &n
			}
			if v.State == uploadsec.StatePassed {
				_, perr := s.st.Security.Preview(ctx, v.ID)
				sv.PreviewAvailable = perr == nil
			}
			d.Security = sv
		}
	}
	return d, nil
}

// ingestionState maps the ingestion step and storage record to the
// ingestion dimension.
func ingestionState(st jobs.Step, rec *storage.Record) string {
	if rec != nil {
		switch rec.State {
		case storage.StateStored:
			if rec.Provenance == storage.ProvenanceDuplicate {
				return "duplicate"
			}
			return "stored"
		case storage.StateUnresolved, storage.StateUncertain:
			return "needs_reconciliation"
		}
	}
	switch st.State {
	case jobs.StatePending, jobs.StateQueued:
		return "queued"
	case jobs.StateRunning, jobs.StateCancelRequested:
		return "running"
	case jobs.StateRetryWait:
		return "retry_wait"
	case jobs.StateFailed:
		return "failed"
	case jobs.StateCanceled, jobs.StateSuperseded:
		return "canceled"
	}
	return string(st.State)
}
