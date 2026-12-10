package protocol

type Account struct {
	ID                 string  `json:"id"`
	Username           string  `json:"username"`
	DisplayName        string  `json:"display_name"`
	Role               string  `json:"role"`
	Active             bool    `json:"active"`
	Revision           int64   `json:"revision"`
	Legacy             bool    `json:"legacy"`
	MustChangePassword bool    `json:"must_change_password"`
	Email              *string `json:"email,omitempty"`
	AvatarPath         string  `json:"avatar_relative_path,omitempty"`
	AvatarMIME         string  `json:"avatar_content_type,omitempty"`
	AvatarSHA          string  `json:"avatar_content_sha256,omitempty"`
	Status             string  `json:"status,omitempty"`
	CreatedAt          string  `json:"created_at,omitempty"`
	UpdatedAt          string  `json:"updated_at,omitempty"`
}
