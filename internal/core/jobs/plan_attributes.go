package jobs

// S2 security-image: storage followed by source metadata and objective
// image attributes (lead merge note: additive; plan.go switch statements
// list this version too).
const (
	// P1StorageAttributesPlanVersion names ingestion -> {metadata,
	// attributes}: both run only after verified permanent storage and do
	// not depend on each other.
	P1StorageAttributesPlanVersion = "p1-storage-attributes-v1"
	// P1AttributesStep measures objective attributes (geometry, brightness,
	// transparency) of the verified stored revision and records bounded
	// technical tag proposals (no Booru writeback).
	P1AttributesStep = "attributes"
	// P1AttributesMaxAttempts bounds worker attempts of the attributes step.
	P1AttributesMaxAttempts = 5
)

// P1StorageAttributesPlan returns p1-storage-attributes-v1. The attributes
// step is required in this version (optional-step runtime semantics are
// not implemented yet); a later version may mark it optional.
func P1StorageAttributesPlan() Plan {
	return Plan{
		Version: P1StorageAttributesPlanVersion,
		Steps: []StepSpec{
			{Name: P1IngestionStep, MaxAttempts: P1IngestionMaxAttempts},
			{Name: P1MetadataStep, DependsOn: []string{P1IngestionStep}, MaxAttempts: P1MetadataMaxAttempts},
			{Name: P1AttributesStep, DependsOn: []string{P1IngestionStep}, MaxAttempts: P1AttributesMaxAttempts},
		},
	}
}

// MeasuresAttributes reports whether plan v has the attributes step.
func MeasuresAttributes(v string) bool { return v == P1StorageAttributesPlanVersion }
