package api

import (
	"bytes"
	"errors"
	"net/http"

	"github.com/sukanemoero/booeluo/internal/core/jobs"
)

type healthBody struct {
	Status string `json:"status"`
	// Reason is a fixed code when not ready: database_unavailable or
	// schema_not_ready (run migrate).
	Reason string `json:"reason,omitempty"`
}

// live reports process liveness; it never touches a dependency.
func (s *Server) live(w http.ResponseWriter, r *http.Request, _ *principal) {
	s.writeJSON(w, r, http.StatusOK, healthBody{Status: "ok"})
}

// ready reports whether the database is reachable and its schema verified.
// The broker is not a dependency of the API role.
func (s *Server) ready(w http.ResponseWriter, r *http.Request, _ *principal) {
	if err := s.st.Readiness.Ready(r.Context()); err != nil {
		reason := "database_unavailable"
		if errors.Is(err, ErrSchemaNotReady) {
			reason = "schema_not_ready"
		}
		s.log.Warn("not ready", "request_id", requestID(r.Context()), "reason", reason, "error", err)
		s.writeJSON(w, r, http.StatusServiceUnavailable, healthBody{Status: "not_ready", Reason: reason})
		return
	}
	s.writeJSON(w, r, http.StatusOK, healthBody{Status: "ready"})
}

// metricsHandler serves the Prometheus text exposition. Durable state
// gauges are read from the database at scrape time; when that fails the
// process metrics are still served with booeluo_api_database_stats_up 0.
func (s *Server) metricsHandler(w http.ResponseWriter, r *http.Request, _ *principal) {
	var stats *jobs.Stats
	st, err := s.st.Status.Stats(r.Context())
	if err != nil {
		s.log.Warn("metrics: reading statistics failed", "request_id", requestID(r.Context()), "error", err)
	} else {
		stats = &st
	}
	var buf bytes.Buffer
	err = s.metrics.write(&buf, stats)
	for _, extra := range s.opts.ExtraMetrics {
		if err == nil {
			err = extra(&buf)
		}
	}
	if err != nil {
		s.writeError(w, r, errInternal)
		return
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(buf.Bytes())
}

// maxWorkersListed bounds GET /v1/workers.
const maxWorkersListed = 100

type workerView struct {
	Owner           string `json:"owner"`
	ActiveSteps     int    `json:"active_steps"`
	OldestStartedAt string `json:"oldest_started_at"`
	LeaseExpiresAt  string `json:"lease_expires_at"`
}

type workersBody struct {
	// Source explains where the data comes from: P0 has no worker
	// heartbeat table, so workers are derived from active step leases.
	Source  string       `json:"source"`
	Note    string       `json:"note"`
	Workers []workerView `json:"workers"`
	// API is this API process's own status.
	API apiStatus `json:"api"`
}

type apiStatus struct {
	Role  string `json:"role"`
	Ready bool   `json:"ready"`
}

// workers lists the worker processes currently holding step leases
// (admin only).
func (s *Server) workers(w http.ResponseWriter, r *http.Request, _ *principal) {
	ws, err := s.st.Status.ActiveWorkers(r.Context(), maxWorkersListed)
	if err != nil {
		s.storeError(w, r, "list workers", err)
		return
	}
	out := workersBody{
		Source: "active_step_leases",
		Note: "derived from durable step leases; there is no heartbeat registry in P0, so idle workers are not listed " +
			"and an expired lease is listed until the coordinator reclaims it",
		Workers: make([]workerView, 0, len(ws)),
		API:     apiStatus{Role: "api", Ready: s.st.Readiness.Ready(r.Context()) == nil},
	}
	for _, x := range ws {
		out.Workers = append(out.Workers, workerView{Owner: x.Owner, ActiveSteps: x.ActiveSteps,
			OldestStartedAt: timestamp(x.OldestStartedAt), LeaseExpiresAt: timestamp(x.LeaseExpiresAt)})
	}
	s.writeJSON(w, r, http.StatusOK, out)
}
