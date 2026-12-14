package jobs

// CodeExactDuplicate marks work deliberately not executed because a verified
// canonical asset already exists for the same owner and identical bytes.
// It is not a failure, nor evidence that an AI result was generated.
const CodeExactDuplicate = "exact_duplicate_reused"
