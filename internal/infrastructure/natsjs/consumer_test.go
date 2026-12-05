package natsjs

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/sukanemoero/booeluo/internal/core/config"
)

// The worker configuration bounds must stay consistent with the provisioned
// embedding consumer (see config's worker bounds).
func TestWorkerBoundsMatchConsumerContract(t *testing.T) {
	c := EmbeddingConsumerConfig()
	if config.MaxWorkerConcurrency > c.MaxAckPending || config.MaxWorkerConcurrency > c.MaxRequestBatch {
		t.Fatalf("max worker concurrency %d exceeds MaxAckPending %d / MaxRequestBatch %d",
			config.MaxWorkerConcurrency, c.MaxAckPending, c.MaxRequestBatch)
	}
	if 2*config.MaxWorkerRenewInterval > c.AckWait {
		t.Fatalf("max renew interval %s must be at most half of AckWait %s", config.MaxWorkerRenewInterval, c.AckWait)
	}
	if config.MaxWorkerFetchMaxWait > c.MaxRequestExpires {
		t.Fatalf("max fetch wait %s exceeds MaxRequestExpires %s", config.MaxWorkerFetchMaxWait, c.MaxRequestExpires)
	}
	if config.WorkerConsumerAckWait != c.AckWait {
		t.Fatalf("config.WorkerConsumerAckWait %s != consumer AckWait %s", config.WorkerConsumerAckWait, c.AckWait)
	}
	if span := c.AckWait * 10; c.MaxDeliver != 10 || config.MaxWorkerHandlerTimeout > span {
		t.Fatalf("max handler timeout %s exceeds the redelivery span (AckWait x MaxDeliver %d)", config.MaxWorkerHandlerTimeout, c.MaxDeliver)
	}
}

func TestSafeReason(t *testing.T) {
	if got := safeReason(""); got != "terminated" {
		t.Fatalf("empty reason = %q", got)
	}
	if got := safeReason("bad\nline\x00"); strings.ContainsAny(got, "\n\x00") {
		t.Fatalf("control characters kept: %q", got)
	}
	long := strings.Repeat("é", 300)
	got := safeReason(long)
	if len(got) > maxTermReason || !utf8.ValidString(got) {
		t.Fatalf("long reason not bounded to valid UTF-8: %d bytes", len(got))
	}
	if got := safeReason("\xff\xfe"); !utf8.ValidString(got) {
		t.Fatalf("invalid UTF-8 kept: %q", got)
	}
}
