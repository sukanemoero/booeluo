package jobs

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"strings"
	"testing"
)

// Golden values computed from the fixed constructors before bindings
// became configurable: sha256 of the plan document, the upload request
// hash of (sum{1}, 10, "png") and the job request hash of goldenAsset/1.
const goldenAsset = "11111111-1111-4111-8111-111111111111"

var goldenPlans = map[string][3]string{
	P2SemanticV2PlanVersion:        {"8c1c5a28a76d271cef990034bc9defb929ab86696d0a8dd509ceb85a46121a62", "b7b3e76ee7d1adc912666c2c7e0493676a5d57f67498d82f165939c1067777b5", "19d0f02794f4c1285bea692d16b638f77dfbc61f76e85b89b2727abc72002bc5"},
	P2SemanticV3PlanVersion:        {"09810a1d6516aaa0776f083677a1006ac191f9e868bd4afd87398e530386df79", "a8996c9b3f428f3417812cc4bc1dfc8ae38679e772d4fa00b4cfbed09d448eef", "e480207be1a6aab22ceca50fbb81e760849549feb566b094df6a09f9a613aec5"},
	P2SemanticV3RefreshPlanVersion: {"05c33fdd6471e1a84cd003b6c1ee21c47084f830fcdacda00330da7c137cea4a", "c89fc6a38fa1d5b3de77b7baea94c8f193e9b2cb562b075900c2d46b0994c348", "80951f6c4dece6f7d6ba2fa284f59d28466c6c65e5015e17c0ab05d3feb12b8c"},
}

func planDigests(t *testing.T, p Plan) [3]string {
	t.Helper()
	doc, err := p.Document()
	if err != nil {
		t.Fatal(err)
	}
	up, err := p.UploadHash([32]byte{1}, 10, "png")
	if err != nil {
		t.Fatal(err)
	}
	nj, err := p.NewJob(Submission{Principal: "dev", Scope: "POST/v1/jobs", IdempotencyKey: "k", AssetID: goldenAsset, AssetRevision: 1})
	if err != nil {
		t.Fatal(err)
	}
	d := sha256.Sum256(doc)
	return [3]string{hex.EncodeToString(d[:]), hex.EncodeToString(up[:]), hex.EncodeToString(nj.RequestHash[:])}
}

func TestDefaultBindingsKeepPlanIdentity(t *testing.T) {
	fixed := map[string]Plan{P2SemanticV2PlanVersion: P2SemanticV2Plan(), P2SemanticV3PlanVersion: P2SemanticV3Plan(),
		P2SemanticV3RefreshPlanVersion: P2SemanticV3RefreshPlan()}
	for v, want := range goldenPlans {
		p, err := PlanWithBindings(v, DefaultSemanticBindings())
		if err != nil {
			t.Fatal(err)
		}
		if got := planDigests(t, p); got != want {
			t.Errorf("%s: digests = %q, want golden %q", v, got, want)
		}
		if got := planDigests(t, fixed[v]); got != want {
			t.Errorf("%s: fixed constructor digests = %q, want golden %q", v, got, want)
		}
		byVersion, err := PlanByVersion(v)
		if err != nil || planDigests(t, byVersion) != want {
			t.Errorf("%s: PlanByVersion differs: %v", v, err)
		}
	}
	if DefaultSemanticBindings() != (SemanticBindings{Vision: "or-qwen4-vision-v1", Embedding: "or-gemini-embed2-1536-v1",
		Detect: "or-qwen4-detect-v1", Compare: "or-qwen4-compare-v2"}) {
		t.Fatalf("defaults = %+v", DefaultSemanticBindings())
	}
	if (SemanticBindings{}).OrDefault() != DefaultSemanticBindings() ||
		(SemanticBindings{Vision: "x-v1"}).OrDefault() != (SemanticBindings{Vision: "x-v1"}) {
		t.Fatal("OrDefault")
	}
}

// Plans without provider steps of the p2 family ignore the bindings.
func TestBindingsIgnoredByUnboundPlans(t *testing.T) {
	for _, v := range []string{P0PlanVersion, P1StoragePlanVersion, P1StorageMetadataPlanVersion, P1MetadataRefreshPlanVersion, P2SemanticPlanVersion} {
		a, err := PlanWithBindings(v, SemanticBindings{})
		if err != nil {
			t.Fatalf("%s with empty bindings: %v", v, err)
		}
		b, err := PlanWithBindings(v, SemanticBindings{Vision: "a-v1", Embedding: "b-v1", Detect: "c-v1", Compare: "d-v1"})
		if err != nil {
			t.Fatal(err)
		}
		c, _ := PlanByVersion(v)
		if planDigests(t, a) != planDigests(t, b) || planDigests(t, a) != planDigests(t, c) {
			t.Errorf("%s depends on bindings", v)
		}
	}
	if _, err := PlanWithBindings("p9-unknown", DefaultSemanticBindings()); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown plan: %v", err)
	}
}

func TestCustomBindings(t *testing.T) {
	custom := SemanticBindings{Vision: "local-vision-v1", Embedding: "local-embed-768-v1", Detect: "local-detect-v1", Compare: "local-compare-v1"}
	for _, v := range []string{P2SemanticV2PlanVersion, P2SemanticV3PlanVersion, P2SemanticV3RefreshPlanVersion} {
		p, err := PlanWithBindings(v, custom)
		if err != nil {
			t.Fatal(err)
		}
		def, _ := PlanByVersion(v)
		if p.Version != v || len(p.Steps) != len(def.Steps) {
			t.Fatalf("%s: shape changed", v)
		}
		for i, s := range p.Steps {
			d := def.Steps[i]
			if s.Name != d.Name || s.MaxAttempts != d.MaxAttempts || s.Optional != d.Optional || !slices.Equal(s.DependsOn, d.DependsOn) ||
				!slices.Equal(s.OptionalDependsOn, d.OptionalDependsOn) || (s.FanOut == nil) != (d.FanOut == nil) {
				t.Fatalf("%s step %s differs beyond its profile", v, s.Name)
			}
		}
		doc, err := p.Document()
		if err != nil {
			t.Fatal(err)
		}
		want := SemanticBindings{}
		for _, c := range custom.Requires(v) {
			id := custom.get(c)
			if !bytes.Contains(doc, []byte(`"`+id+`"`)) {
				t.Errorf("%s: document lacks %s", v, id)
			}
			switch c {
			case BindingVision:
				want.Vision = id
			case BindingEmbedding:
				want.Embedding = id
			case BindingRegions:
				want.Detect = id
			case BindingCompare:
				want.Compare = id
			}
		}
		for _, id := range []string{P2VisionProfileID, P2EmbeddingProfileID, P2DetectProfileID, P2CompareProfileID} {
			if bytes.Contains(doc, []byte(id)) {
				t.Errorf("%s: document still carries pinned %s", v, id)
			}
		}
		got, gold := planDigests(t, p), goldenPlans[v]
		for i := range got {
			if got[i] == gold[i] {
				t.Errorf("%s: digest %d did not change with the bindings", v, i)
			}
		}
		// Document -> ParseDocument -> BindingsOf, and rebuilding from the
		// recovered bindings gives the same document.
		parsed, err := ParseDocument(doc)
		if err != nil {
			t.Fatal(err)
		}
		if b := BindingsOf(parsed); b != want {
			t.Errorf("%s: BindingsOf = %+v, want %+v", v, b, want)
		}
		again, err := PlanWithBindings(v, BindingsOf(parsed))
		if err != nil {
			t.Fatal(err)
		}
		doc2, _ := again.Document()
		if !bytes.Equal(doc, doc2) {
			t.Errorf("%s: rebuilt document differs", v)
		}
		// A job keeps its own plan whatever the defaults are.
		own, err := BoundPlan(Job{PlanVersion: v, Plan: doc})
		if err != nil || planDigests(t, own) != got {
			t.Errorf("%s: BoundPlan differs: %v", v, err)
		}
	}
	if b := BindingsOf(P2SemanticV3Plan()); b != DefaultSemanticBindings() {
		t.Fatalf("BindingsOf(v3) = %+v", b)
	}
	if b := BindingsOf(P2SemanticPlan()); !b.IsZero() {
		t.Fatalf("BindingsOf(v1) = %+v", b)
	}
	if b := BindingsOf(P0EmbeddingPlan()); !b.IsZero() {
		t.Fatalf("BindingsOf(p0) = %+v", b)
	}
}

func TestBoundPlanFallback(t *testing.T) {
	def, _ := P2SemanticV2Plan().Document()
	// No document, an invalid one, or one of another version: the default
	// plan of the job's version.
	for _, doc := range [][]byte{nil, []byte(`{`), def} {
		p, err := BoundPlan(Job{PlanVersion: P1StoragePlanVersion, Plan: doc})
		if err != nil || p.Version != P1StoragePlanVersion {
			t.Fatalf("fallback: %v %v", p.Version, err)
		}
	}
	if _, err := BoundPlan(Job{PlanVersion: "p9-unknown", Plan: def}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown version: %v", err)
	}
}

func TestMissingBinding(t *testing.T) {
	full := DefaultSemanticBindings()
	cases := []struct {
		version, capability string
		mut                 func(*SemanticBindings)
	}{
		{P2SemanticV2PlanVersion, "vision", func(b *SemanticBindings) { b.Vision = "" }},
		{P2SemanticV2PlanVersion, "embedding", func(b *SemanticBindings) { b.Embedding = "" }},
		{P2SemanticV3PlanVersion, "vision", func(b *SemanticBindings) { b.Vision = "" }},
		{P2SemanticV3PlanVersion, "regions", func(b *SemanticBindings) { b.Detect = "" }},
		{P2SemanticV3PlanVersion, "compare", func(b *SemanticBindings) { b.Compare = "" }},
		{P2SemanticV3RefreshPlanVersion, "regions", func(b *SemanticBindings) { b.Detect = "" }},
		{P2SemanticV3RefreshPlanVersion, "compare", func(b *SemanticBindings) { b.Compare = "" }},
	}
	for _, c := range cases {
		b := full
		c.mut(&b)
		_, err := PlanWithBindings(c.version, b)
		if !errors.Is(err, ErrInvalidArgument) || !strings.Contains(err.Error(), `"`+c.capability+`"`) {
			t.Errorf("%s without %s: %v", c.version, c.capability, err)
		}
		if m := b.Missing(c.version); !slices.Equal(m, []string{c.capability}) {
			t.Errorf("Missing(%s) = %v", c.version, m)
		}
	}
	// The refresh plan binds neither vision nor embedding.
	if _, err := PlanWithBindings(P2SemanticV3RefreshPlanVersion, SemanticBindings{Detect: "d-v1", Compare: "c-v1"}); err != nil {
		t.Fatal(err)
	}
	// v2 needs neither regions nor compare.
	if _, err := PlanWithBindings(P2SemanticV2PlanVersion, SemanticBindings{Vision: "v-v1", Embedding: "e-v1"}); err != nil {
		t.Fatal(err)
	}
	bad := full
	bad.Vision = "Not A Profile"
	if _, err := PlanWithBindings(P2SemanticV2PlanVersion, bad); !errors.Is(err, ErrInvalidArgument) || !strings.Contains(err.Error(), `"vision"`) {
		t.Fatalf("invalid id: %v", err)
	}
	if full.Missing(P2SemanticV3PlanVersion) != nil || (SemanticBindings{}).Missing(P0PlanVersion) != nil {
		t.Fatal("Missing reports a bound plan")
	}
}

func TestBindingsRequires(t *testing.T) {
	want := map[string][]string{
		P2SemanticV2PlanVersion:        {"vision", "embedding"},
		P2SemanticV3PlanVersion:        {"vision", "embedding", "regions", "compare"},
		P2SemanticV3RefreshPlanVersion: {"regions", "compare"},
		P0PlanVersion:                  nil, P1StoragePlanVersion: nil, P1StorageMetadataPlanVersion: nil,
		P1MetadataRefreshPlanVersion: nil, P2SemanticPlanVersion: nil, "p9-unknown": nil,
	}
	for v, w := range want {
		for _, b := range []SemanticBindings{{}, DefaultSemanticBindings()} {
			got := b.Requires(v)
			if !slices.Equal(got, w) || (w == nil) != (got == nil) {
				t.Errorf("Requires(%s) = %v, want %v", v, got, w)
			}
		}
	}
}
