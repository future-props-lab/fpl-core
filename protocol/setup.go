package protocol

// Installation grants are delivered only to the Host holding the request proof.
// Browser summaries never contain a client credential or bridge token.
type SetupApplication struct {
	ID              string  `json:"id"`
	Origin          string  `json:"origin"`
	ExpectedAccount *string `json:"expected_account"`
}
type SetupRequest struct {
	Profile         string             `json:"profile"`
	Challenge       string             `json:"challenge"`
	Applications    []SetupApplication `json:"applications"`
	ExpectedAccount *string            `json:"expected_account"`
}
type SetupSummary struct {
	ID           string             `json:"id"`
	Profile      string             `json:"profile"`
	Applications []SetupApplication `json:"applications"`
	Expires      int64              `json:"expires"`
	Status       string             `json:"status"`
}
type SetupCreated struct {
	ID      string `json:"id"`
	URL     string `json:"url"`
	Expires int64  `json:"expires"`
}
type InstallationClient struct {
	ID       string `json:"id"`
	Origin   string `json:"origin"`
	Callback string `json:"callback"`
	Token    string `json:"token"`
}
type InstallationBridge struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Token string `json:"token"`
}
type InstallationGrant struct {
	Version           int                 `json:"version"`
	Origin            string              `json:"origin"`
	AccountID         string              `json:"account_id"`
	ApplicationOrigin string              `json:"application_origin"`
	Client            *InstallationClient `json:"client"`
	Bridge            InstallationBridge  `json:"bridge"`
}
type SetupResult struct {
	Status       string                       `json:"status"`
	AccountID    string                       `json:"account_id,omitempty"`
	Applications map[string]InstallationGrant `json:"applications,omitempty"`
	Bridge       *InstallationBridge          `json:"bridge,omitempty"`
}
type InstallationProof struct {
	ApplicationID     string `json:"application_id"`
	AccountID         string `json:"account_id"`
	ApplicationOrigin string `json:"application_origin"`
	BridgeToken       string `json:"bridge_token"`
}
type InstallationBinding struct {
	ApplicationID     string `json:"application_id"`
	AccountID         string `json:"account_id"`
	ApplicationOrigin string `json:"application_origin"`
	BridgeID          string `json:"bridge_id"`
}
