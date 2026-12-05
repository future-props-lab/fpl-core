package localspeech

import "testing"

func TestAttestationModelIDIsIdentityOnly(t *testing.T) {
	var absent *Attestation
	if absent.ModelID() != "" || new(Attestation).ModelID() != "" {
		t.Fatal("absent attestation has a model")
	}
	for _, model := range []string{QwenSmall, QwenLarge, Zonos} {
		a := &Attestation{model: model, closed: true}
		if a.ModelID() != model {
			t.Fatal("model identity changed on close")
		}
	}
}
