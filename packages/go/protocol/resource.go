package protocol

type Resource struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	MIMEType      string `json:"mime_type"`
	ByteSize      int64  `json:"byte_size"`
	ApplicationID string `json:"application_id"`
	SHA256        string `json:"sha256"`
}
