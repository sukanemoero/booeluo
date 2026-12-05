// Package logging builds the structured log/slog logger used by every role.
//
// Logs carry the process role on every record. Callers attach correlation
// fields (job_id, step_id, attempt, trace_id, ...) with Logger.With; secret
// values must be wrapped in types that implement slog.LogValuer with
// redaction (see config.Secret) and image contents must never be logged.
package logging

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
)

// Options configures New.
type Options struct {
	// Level is the minimum enabled level.
	Level slog.Level
	// Format is "json" (default for containers) or "text".
	Format string
	// Role is attached to every record as the "role" attribute.
	Role string
	// Version is attached as "version" when non-empty.
	Version string
}

// New returns a logger writing to w. It does not modify slog.Default; the
// composition root decides whether to install it globally.
func New(w io.Writer, opts Options) (*slog.Logger, error) {
	if w == nil {
		return nil, errors.New("logging: writer is required")
	}
	if opts.Role == "" {
		return nil, errors.New("logging: role is required")
	}
	ho := &slog.HandlerOptions{Level: opts.Level}
	var h slog.Handler
	switch opts.Format {
	case "json", "":
		h = slog.NewJSONHandler(w, ho)
	case "text":
		h = slog.NewTextHandler(w, ho)
	default:
		return nil, fmt.Errorf("logging: unknown format %q", opts.Format)
	}
	attrs := []any{slog.String("role", opts.Role)}
	if opts.Version != "" {
		attrs = append(attrs, slog.String("version", opts.Version))
	}
	return slog.New(h).With(attrs...), nil
}
