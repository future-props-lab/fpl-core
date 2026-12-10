package protocol

type ComponentAssertion struct {
	Name          string  `json:"name"`
	Service       string  `json:"service"`
	Method        string  `json:"method"`
	Path          string  `json:"path"`
	RequestSHA256 *string `json:"request_sha256"`
}
type PeerGrantRequest struct {
	ApplicationID string               `json:"application_id"`
	Actor         Actor                `json:"actor"`
	TargetService string               `json:"target_service"`
	Method        string               `json:"method"`
	Path          string               `json:"path"`
	BodySHA256    string               `json:"body_sha256"`
	Assertions    []ComponentAssertion `json:"assertions"`
	Headers       map[string]string    `json:"headers"`
	ParentGrant   *string              `json:"parent_grant"`
}
type PeerGrant struct {
	Purpose         string               `json:"purpose,omitempty"`
	Source          string               `json:"source"`
	Target          string               `json:"target"`
	TargetService   string               `json:"target_service"`
	Actor           Actor                `json:"actor"`
	Method          string               `json:"method"`
	Path            string               `json:"path"`
	BodySHA256      string               `json:"body_sha256"`
	Assertions      []ComponentAssertion `json:"assertions"`
	Headers         map[string]string    `json:"headers"`
	AuthoritySource string               `json:"authority_source"`
	Depth           int                  `json:"depth"`
	Expires         int64                `json:"expires"`
	ID              string               `json:"id"`
}
type PeerGrantReceipt struct {
	Endpoint string `json:"endpoint"`
	Token    string `json:"token"`
}
