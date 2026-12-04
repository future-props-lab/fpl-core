package protocol

// UploadProgress is a public receipt, independent of a concrete SDK transport.
type UploadProgress struct {
	ID        string `json:"id"`
	Offset    int64  `json:"offset"`
	Completed bool   `json:"completed,omitempty"`
}
