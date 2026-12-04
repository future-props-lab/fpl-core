package protocol

type AgentNamedOption struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}
type AgentModelOption struct {
	ID               string             `json:"id"`
	Label            string             `json:"label"`
	ReasoningEfforts []string           `json:"reasoning_efforts"`
	Variants         []AgentNamedOption `json:"variants"`
	FastAvailable    bool               `json:"fast_available"`
}
type CodeAgent struct {
	ID                  string             `json:"id"`
	Name                string             `json:"name"`
	Executable          string             `json:"executable"`
	Version             string             `json:"version"`
	Enabled             bool               `json:"enabled"`
	Available           bool               `json:"available"`
	Status              string             `json:"status"`
	Message             string             `json:"message"`
	Models              []AgentModelOption `json:"models"`
	HarnessOptionsModel *string            `json:"harness_options_model"`
	HarnessEfforts      []AgentNamedOption `json:"harness_efforts"`
	ModelCatalog        string             `json:"model_catalog"`
}
type CodeAgentCatalog struct {
	Items     []CodeAgent `json:"items"`
	CanEnable bool        `json:"can_enable"`
}
type CodeAgentQuery struct {
	HarnessModel string `json:"harness_model"`
}
type CodeAgentEnable struct {
	ID string `json:"id"`
}
