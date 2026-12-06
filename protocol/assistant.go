package protocol

import "encoding/json"

// Assistant records are shared within one authenticated Core account. The
// account and provider scope are deliberately absent from request parameters.
type AssistantRequest struct {
	SkillID      string `json:"skill_id,omitempty"`
	SkillVersion string `json:"skill_version,omitempty"`
	RelativePath string `json:"relative_path,omitempty"`

	FileKind         string          `json:"file_kind,omitempty"`
	FileName         string          `json:"file_name,omitempty"`
	ExpectedRevision *int64          `json:"expected_revision,omitempty"`
	ConversationID   string          `json:"conversation_id,omitempty"`
	RunID            string          `json:"run_id,omitempty"`
	MessageID        string          `json:"message_id,omitempty"`
	ActionID         string          `json:"action_id,omitempty"`
	QuestionID       string          `json:"question_id,omitempty"`
	Input            json.RawMessage `json:"input,omitempty"`
}
type AssistantWorkFile struct {
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256"`
}

// AssistantImageMetadata describes decoded bytes, never a local file path.
type AssistantImageMetadata struct {
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256"`
	MIME   string `json:"mime_type"`
	Width  int64  `json:"width"`
	Height int64  `json:"height"`
}
type AssistantImagePart struct {
	Type string `json:"type"`
	Data string `json:"data"`
	MIME string `json:"mimeType"`
}
type AssistantGeneratedImage struct {
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256"`
	MIME   string `json:"mime_type"`
	Width  int64  `json:"width"`
	Height int64  `json:"height"`
}
type AssistantRunInput struct {
	AgentID              string               `json:"agent_id"`
	AgentModel           string               `json:"agent_model"`
	ModelID              string               `json:"model_id"`
	Mode                 string               `json:"mode"`
	SourceRunID          *string              `json:"source_run_id"`
	Context              []json.RawMessage    `json:"context"`
	References           []AssistantReference `json:"references"`
	Capabilities         []string             `json:"capabilities"`
	ReasoningEffort      *string              `json:"reasoning_effort"`
	ModelVariant         *string              `json:"model_variant"`
	HarnessEffort        *string              `json:"harness_effort"`
	ServiceTier          *string              `json:"service_tier"`
	CodexImageGeneration bool                 `json:"codex_image_generation"`
}
type Conversation struct {
	ObservationOnly bool    `json:"observation_only,omitempty"`
	ID              string  `json:"id"`
	ExecutorKind    string  `json:"executor_kind"`
	AgentID         *string `json:"agent_id"`
	Title           string  `json:"title"`
	ModelID         *string `json:"model_id"`
	Revision        int64   `json:"revision"`
	CreatedAt       string  `json:"created_at"`
	UpdatedAt       string  `json:"updated_at"`
}
type ConversationProject struct {
	Resource string `json:"resource"`
	ID       string `json:"id"`
	Title    string `json:"title"`
}
type ConversationSummary struct {
	Conversation
	Projects        []ConversationProject `json:"projects"`
	LatestRunStatus *string               `json:"latest_run_status"`
}
type ConversationMessage struct {
	ID         string          `json:"id"`
	Role       string          `json:"role"`
	Content    string          `json:"content"`
	References json.RawMessage `json:"references"`
	RunID      *string         `json:"run_id"`
	Status     string          `json:"status"`
	Pinned     bool            `json:"pinned"`
	CreatedAt  string          `json:"created_at"`
}
type ConversationDetail struct {
	Conversation Conversation          `json:"conversation"`
	Messages     []ConversationMessage `json:"messages"`
	Actions      []json.RawMessage     `json:"actions"`
	Questions    []json.RawMessage     `json:"questions"`
}
type ConversationPatch struct {
	ExpectedRevision *int64  `json:"expected_revision"`
	Title            *string `json:"title"`
	ModelID          *string `json:"model_id"`
}
type ConversationMessageIn struct {
	ExpectedRevision *int64               `json:"expected_revision"`
	Role             string               `json:"role"`
	Content          string               `json:"content"`
	References       []AssistantReference `json:"references"`
}
type AssistantReference struct {
	ID          string           `json:"id"`
	WindowID    *int64           `json:"window_id,omitempty"`
	Application string           `json:"application"`
	Name        string           `json:"name"`
	Value       string           `json:"value"`
	Source      string           `json:"source"`
	Thumbnail   *string          `json:"thumbnail,omitempty"`
	Target      *AssistantTarget `json:"target,omitempty"`
}
type AssistantTarget struct {
	ProjectResource string  `json:"project_resource"`
	ProjectID       string  `json:"project_id"`
	ElementKind     string  `json:"element_kind"`
	ElementID       string  `json:"element_id"`
	ParentID        *string `json:"parent_id,omitempty"`
	Unsaved         bool    `json:"unsaved"`
}
type AssistantRunDetail struct {
	Run          json.RawMessage   `json:"run"`
	Events       []json.RawMessage `json:"events"`
	Instructions []json.RawMessage `json:"instructions"`
	CanReceive   bool              `json:"can_receive"`
}
