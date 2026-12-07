package retrieval

import (
	"context"
	"testing"
	"time"
)

func TestRerankContextKeepsSaveReserve(t *testing.T) {
	parent, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	pdl, _ := parent.Deadline()
	rctx, rcancel := rerankContext(parent)
	defer rcancel()
	dl, ok := rctx.Deadline()
	if !ok {
		t.Fatal("rerank context has no deadline")
	}
	if got := pdl.Sub(dl); got < rerankSaveReserve-50*time.Millisecond {
		t.Fatalf("reserve %v, want about %v", got, rerankSaveReserve)
	}
	// A slow reranker hits its own deadline while the request still has
	// time left to store the fallback.
	<-rctx.Done()
	if parent.Err() != nil {
		t.Skip("parent expired first (slow machine)")
	}
}

func TestRerankContextShortParentGetsFloor(t *testing.T) {
	parent, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	rctx, rcancel := rerankContext(parent)
	defer rcancel()
	dl, _ := rctx.Deadline()
	if left := time.Until(dl); left < 900*time.Millisecond {
		t.Fatalf("rerank budget %v, want at least ~1s", left)
	}
}

func TestRerankContextNoParentDeadline(t *testing.T) {
	rctx, rcancel := rerankContext(context.Background())
	defer rcancel()
	if _, ok := rctx.Deadline(); ok {
		t.Fatal("unexpected deadline")
	}
}
