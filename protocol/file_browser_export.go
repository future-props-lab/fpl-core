package protocol

// Export plans expose immutable receipts and portable names, never local paths.
type LibraryExportQuery struct {
	FolderID string `json:"folder_id,omitempty"`
}
type LibraryExportMember struct {
	Path     string    `json:"path"`
	ID       string    `json:"id"`
	Revision int64     `json:"revision"`
	Original *Resource `json:"original,omitempty"`
}
type LibraryExportPlan struct {
	FolderID    string                `json:"folder_id,omitempty"`
	Members     []LibraryExportMember `json:"members"`
	Fingerprint string                `json:"fingerprint"`
}
