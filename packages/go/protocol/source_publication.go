package protocol

// SourcePublication confirms a completed application scope. Whole-account
// migration readiness is deliberately separate.
type SourcePublication struct {
	Version             int    `json:"version"`
	Scope               string `json:"scope"`
	State               string `json:"state"`
	CoreInstance        string `json:"core_instance"`
	ApplicationID       string `json:"application_id"`
	ApplicationInstance string `json:"application_instance"`
	AccountID           string `json:"account_id"`
	CoreOrigin          string `json:"core_origin"`
	ApplicationOrigin   string `json:"application_origin"`
	ProviderSHA256      string `json:"provider_sha256"`
	IdentitySHA256      string `json:"identity_sha256"`
	ManifestSHA256      string `json:"manifest_sha256"`
}
