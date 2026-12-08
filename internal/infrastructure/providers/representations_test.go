package providers

import "testing"

func TestRepresentationDefaultsAndOverrides(t *testing.T) {
	var d ProviderDefaults
	d.Connection = "openrouter"
	d.Embedding.Model = "example/model"
	d.Embedding.Dimensions = 1536
	p := Profiles{Embedding: &EmbeddingProfile{}}
	p.Embedding.Routing.DataCollection = "deny"
	applyProviderDefaults(&p, d)
	dims := 768
	opts := map[string]RepresentationOptions{"semantic": {Enabled: true}, "affective": {Enabled: true, Embedding: RepresentationOverride{Dimensions: &dims}}}
	reps, err := resolveRepresentations(p, opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(reps) != 2 || reps[0].Name != "semantic" || reps[0].Config.Dimensions != 1536 || reps[1].Config.Dimensions != 768 || reps[1].Connection != "openrouter" || reps[1].Config.Model != "example/model" {
		t.Fatalf("resolved: %+v", reps)
	}
	if p.Embedding.Dimensions != 1536 {
		t.Fatal("override mutated the visual profile")
	}
	opts["affective"] = RepresentationOptions{Enabled: true, Embedding: RepresentationOverride{Model: "other/model"}}
	if _, err := resolveRepresentations(p, opts); err == nil {
		t.Fatal("model override without routing/price policy accepted")
	}
	opts["affective"] = RepresentationOptions{Enabled: true, Embedding: RepresentationOverride{Routing: &Routing{}}}
	if _, err := resolveRepresentations(p, opts); err == nil {
		t.Fatal("weaker privacy accepted")
	}
}
