package messaging

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// OutboxRecord is a committed outbox row claimed for publishing.
type OutboxRecord struct {
	ID            int64
	MessageID     string
	Subject       string
	SchemaVersion int
	Payload       []byte
	// JobID and StepID are the row's references ("" when not set).
	JobID  string
	StepID string
	// Attempts counts failed publish attempts so far.
	Attempts int
	// Route is the backend and route revision the row was bound to at
	// creation (migration 0014; DefaultRoute for legacy rows).
	Route Route
	// ClaimExpiresAt is the claim expiry in database time.
	ClaimExpiresAt time.Time
}

// FailureOutcome is the result of recording a failed publish attempt.
type FailureOutcome struct {
	// Attempts is the failed attempt count including this one.
	Attempts int
	// Dead reports that the row reached the attempt limit and will not be
	// published again.
	Dead bool
	// NextAttemptAt is when the row becomes due again (zero when Dead).
	NextAttemptAt time.Time
}

// Publish error classes. A publisher wraps its errors with one of these so
// the outbox can react without knowing the broker client; any other error is
// transient (timeouts, lost connection, full stream) and is retried with
// backoff.
var (
	// ErrBrokerUnusable: the broker cannot accept any message because of a
	// configuration or topology problem (stream missing or not matching
	// the subject, JetStream unavailable or disabled, invalid subject).
	// Retrying rows cannot help; the publisher process must stop and fail
	// loudly so it is restarted and re-verifies the topology at startup.
	ErrBrokerUnusable = errors.New("broker unusable")
	// ErrMessageRejected: the broker permanently rejects this particular
	// message (for example it exceeds the maximum message size). The row
	// is dead; other rows are unaffected.
	ErrMessageRejected = errors.New("message permanently rejected by the broker")
)

// PublishAck is the broker's durable acknowledgement of a publish.
type PublishAck struct {
	Stream   string
	Sequence uint64
	// Duplicate reports that the broker already stored a message with the
	// same message ID within its duplicate window and dropped this one.
	Duplicate bool
}

// ValidateOutboxRecord checks that a row is publishable: its subject has a
// registered envelope schema, the payload decodes strictly on that subject,
// and the envelope agrees with the row's message ID, schema version and
// job/step references. Failures wrap ErrInvalidMessage or
// ErrUnsupportedVersion and are permanent (poison rows).
//
// P0 registers only the dispatch envelope on imagegraph.jobs.<step>; event
// envelopes for imagegraph.events.> are defined when they are introduced.
func ValidateOutboxRecord(r OutboxRecord) error {
	if !strings.HasPrefix(r.Subject, JobsSubjectPrefix) {
		return fmt.Errorf("%w: no envelope schema is registered for subject %q", ErrInvalidMessage, r.Subject)
	}
	if r.SchemaVersion != SchemaVersion {
		return fmt.Errorf("%w: row schema version %d", ErrUnsupportedVersion, r.SchemaVersion)
	}
	d, err := DecodeDispatch(r.Subject, r.Payload)
	if err != nil {
		return err
	}
	switch {
	case d.MessageID != r.MessageID:
		return fmt.Errorf("%w: envelope message_id does not match the outbox row", ErrInvalidMessage)
	case r.JobID == "" || d.JobID != r.JobID:
		return fmt.Errorf("%w: envelope job_id does not match the outbox row", ErrInvalidMessage)
	case r.StepID == "" || d.StepID != r.StepID:
		return fmt.Errorf("%w: envelope step_id does not match the outbox row", ErrInvalidMessage)
	}
	return nil
}
