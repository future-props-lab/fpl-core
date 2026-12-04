package protocol

// ResourceImportReceipt preserves public associations of an already installed
// snapshot. It contains no downloadable content or execution credentials.
type ResourceImportReceipt struct {
	ID         string                      `json:"id"`
	SourceID   string                      `json:"source_id"`
	Repository string                      `json:"repository"`
	Revision   string                      `json:"revision"`
	ResourceID string                      `json:"resource_id"`
	Digest     string                      `json:"digest"`
	CreatedAt  string                      `json:"created_at"`
	Resources  []ResourceImportAssociation `json:"resources"`
}
type ResourceImportAssociation struct {
	Key           string   `json:"key"`
	ResourceID    string   `json:"resource_id"`
	Targets       []string `json:"targets"`
	Version       string   `json:"version"`
	Digest        string   `json:"digest"`
	Kind          string   `json:"kind"`
	Name          string   `json:"name"`
	IntegrationID string   `json:"integration_id"`
	Enabled       bool     `json:"enabled"`
}
