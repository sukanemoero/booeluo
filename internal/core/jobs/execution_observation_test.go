package jobs

import (
	"context"
	"testing"
)

func TestExecutionObservationContext(t *testing.T) {
	ctx := context.Background()
	ReportPhase(ctx, PhaseHandlerRunning) // no reporter: no-op
	var got []PhaseCheckpoint
	ctx = WithPhaseReporter(ctx, func(_ context.Context, p PhaseCheckpoint) { got = append(got, p) })
	ReportPhase(ctx, PhaseProviderHTTP)
	ReportPhase(ctx, Phase("unsafe arbitrary text"))
	ReportBatchProgress(ctx, PhaseBatchPrepare, 2, 3)
	ReportBatchProgress(ctx, PhaseBatchPrepare, 4, 3)
	ReportBatchProgress(ctx, PhaseProviderHTTP, 1, 2)
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	ReportPhase(canceled, PhaseResultCommit)
	if len(got) != 2 || got[0].Phase != PhaseProviderHTTP || got[1].Progress == nil || got[1].Progress.Completed != 2 {
		t.Fatalf("checkpoints = %+v", got)
	}
}

func TestExecutionObservationAttemptFence(t *testing.T) {
	s := Step{Attempt: 1, DispatchGeneration: 2, FencingToken: 3}
	e := StepExecution{Attempt: 1, DispatchGeneration: 2, FencingToken: 3}
	if !e.Matches(s) {
		t.Fatal("same attempt did not match")
	}
	s.FencingToken++
	if e.Matches(s) {
		t.Fatal("stale token matched")
	}
	s.FencingToken--
	s.DispatchGeneration++
	if e.Matches(s) {
		t.Fatal("stale dispatch matched")
	}
	s.DispatchGeneration--
	s.Attempt = 0
	if e.Matches(s) {
		t.Fatal("reset attempt matched")
	}
}
