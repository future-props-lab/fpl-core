package protocol

// GenerationModelRequest asks the owning model service for credential-free
// planning facts. It is not an execution, original access or activation grant.
type GenerationModelRequest struct {
	ModelID string `json:"model_id"`
	Kind    string `json:"kind"`
}
type GenerationReferenceRules struct {
	FrameConstraints    bool `json:"frame_constraints"`
	SupportsSubject     bool `json:"supports_subject"`
	FrameReferenceSlots bool `json:"frame_reference_slots"`
}
type GenerationModel struct {
	ModelID                   string                   `json:"model_id"`
	ProviderID                string                   `json:"provider_id"`
	ProviderKind              string                   `json:"provider_kind"`
	ProviderName              string                   `json:"provider_name"`
	ModelSlug                 string                   `json:"model_slug"`
	TemporaryUploadConfigured bool                     `json:"temporary_upload_configured"`
	ReferenceRules            GenerationReferenceRules `json:"reference_rules"`
}
