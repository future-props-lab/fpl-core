package protocol

// LibraryImportStatus is account-scoped; it contains no local paths or credentials.
type LibraryImportResult struct {
	Files     int    `json:"files"`
	Folders   int    `json:"folders"`
	RequestID string `json:"request_id"`
}
type LibraryImportStatus struct {
	Status string               `json:"status"`
	Result *LibraryImportResult `json:"result,omitempty"`
}
