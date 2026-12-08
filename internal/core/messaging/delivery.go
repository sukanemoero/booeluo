package messaging

import (
	"context"
	"time"
)

// Delivery is one broker delivery of a dispatch message to a consumer, with
// the explicit acknowledgement operations the worker runtime uses. It is
// implemented by the broker adapter (natsjs).
//
// Semantics (JetStream terms):
//   - Ack removes the message for good; call it only after durable proof
//     (committed result, terminal state, application retry scheduling, or
//     an obsolete dispatch).
//   - Nak asks for redelivery after delay (0: as soon as possible); it counts
//     as a delivery towards the consumer's MaxDeliver.
//   - Term stops redelivery of a message that can never be processed
//     (malformed or poison); reason is recorded by the broker.
//   - InProgress resets the broker's ack timer while the message is being
//     worked on.
type Delivery interface {
	// Subject is the subject the message was published on.
	Subject() string
	// Data is the message payload.
	Data() []byte
	// NumDelivered is the 1-based delivery count, or 0 when unknown.
	NumDelivered() uint64
	Ack(ctx context.Context) error
	Nak(ctx context.Context, delay time.Duration) error
	Term(ctx context.Context, reason string) error
	InProgress(ctx context.Context) error
}
