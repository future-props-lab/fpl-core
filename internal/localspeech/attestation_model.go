package localspeech

// ModelID identifies the immutable model bound by Attest. It does not validate
// files, grant readiness, load a model or revive a closed attestation.
func (a *Attestation) ModelID() string {
	if a == nil {
		return ""
	}
	return a.model
}
