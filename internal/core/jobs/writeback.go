package jobs

// WritebackOptions binds only explicit opt-out to request identity. Mutable
// global settings are admission policy, not request content.
func WritebackOptions(optOut bool) map[string]string {
	if optOut {
		return map[string]string{"writeback": "false"}
	}
	return nil
}

// UploadHashWithWriteback preserves the original hash for inherit/true.
func (p Plan) UploadHashWithWriteback(sum [32]byte, size int64, format string, optOut bool) ([32]byte, error) {
	return UploadRequest{SHA256: sum, Size: size, Format: format, PlanVersion: p.Version,
		ProfileBindings: ProfileBindings(p.Steps), Options: WritebackOptions(optOut)}.Hash()
}
