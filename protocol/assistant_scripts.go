package protocol

// AssistantScriptPlan crosses only a private Go-to-engine boundary. Workspace
// is prepared by the owned account provider, never decoded from a browser DTO.
type AssistantScriptPlan struct {
	Workspace     string `json:"workspace"`
	Kind          string `json:"kind"`
	Name          string `json:"name,omitempty"`
	Command       string `json:"command,omitempty"`
	SHA256        string `json:"sha256"`
	Data          []byte `json:"data,omitempty"`
	ToolDirectory string `json:"tool_directory,omitempty"`
}
type AssistantScriptResult struct {
	ExitCode  int    `json:"exit_code"`
	Output    string `json:"output"`
	Truncated bool   `json:"truncated"`
}
