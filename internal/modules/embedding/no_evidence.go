package embedding

import "errors"

// These describe observed eligibility at the current input boundary, not the
// cause of an upstream failure. In particular, absent retained impressions
// do not prove that the image has no affective content or that repair ran.
type representationNoEvidence struct{ reason string }

func (e representationNoEvidence) Error() string {
	return ErrNoRepresentationEvidence.Error() + ": " + noEvidenceReason(e)
}
func (e representationNoEvidence) Unwrap() error { return ErrNoRepresentationEvidence }

func noEvidence(reason string) error { return representationNoEvidence{reason: reason} }

func noEvidenceReason(err error) string {
	var e representationNoEvidence
	if errors.As(err, &e) {
		switch e.reason {
		case "no_valid_understanding", "no_retained_impressions", "impressions_not_eligible",
			"no_retrieval_text", "no_matching_subject_source", "no_retained_subjects",
			"no_eligible_subject_facets", "no_job_region_artifacts":
			return e.reason
		}
	}
	return "unknown_no_evidence"
}

func noEvidenceMessage(err error) string {
	return "no applicable representation evidence; nothing sent (" + noEvidenceReason(err) + ")"
}
