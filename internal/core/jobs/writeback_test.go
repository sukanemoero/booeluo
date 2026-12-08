package jobs

import (
	"crypto/sha256"
	"testing"
)

func TestWritebackOptOutHashCompatibility(t *testing.T) {
	p := P2SemanticV3Plan()
	sum := sha256.Sum256([]byte("test"))
	old, e := p.UploadHash(sum, 4, "png")
	if e != nil {
		t.Fatal(e)
	}
	inherit, e := p.UploadHashWithWriteback(sum, 4, "png", false)
	if e != nil || old != inherit {
		t.Fatalf("inherit changed legacy hash: %v", e)
	}
	optedOut, e := p.UploadHashWithWriteback(sum, 4, "png", true)
	if e != nil || old == optedOut {
		t.Fatalf("opt-out not bound to hash: %v", e)
	}
}
