package protocol

// SkillUploadMetadata never carries account IDs or filesystem locations.
type SkillUploadMetadata struct {
	ID               string   `json:"id"`
	ExpectedRevision *int64   `json:"expected_revision,omitempty"`
	Enabled          bool     `json:"enabled"`
	Tags             []string `json:"tags"`
}
