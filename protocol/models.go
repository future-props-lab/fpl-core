package protocol

const MaxTranscriptionBytes int64 = 10 << 20

type ApplicationModel struct {
	ByteLimit    int64    `json:"byte_limit"`
	ID           string   `json:"id"`
	Label        string   `json:"label"`
	ConnectionID string   `json:"connection_id"`
	ProviderID   string   `json:"provider_id"`
	ProviderName string   `json:"provider_name"`
	Model        string   `json:"model"`
	Capabilities []string `json:"capabilities"`
}
type LanguageOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}
type TranscriptionParameters struct {
	Language           string  `json:"language"`
	TargetLanguage     *string `json:"target_language"`
	WordTimestamps     bool    `json:"enable_word_timestamps"`
	TextEdit           bool    `json:"enable_text_edit"`
	SpeakerDiarization bool    `json:"enable_speaker_diarization"`
	MaxSpeakers        *int    `json:"max_speakers"`
	Punctuation        bool    `json:"enable_punctuation"`
	Hotwords           *string `json:"hotwords"`
	Abbreviations      bool    `json:"abbreviations"`
}
type TranscriptionParameterCapabilities struct {
	LanguageMode       string                  `json:"language_mode"`
	Languages          []LanguageOption        `json:"language_options"`
	TargetLanguages    []LanguageOption        `json:"target_language_options"`
	WordTimestamps     bool                    `json:"supports_word_timestamps"`
	TextEdit           bool                    `json:"supports_text_edit"`
	SpeakerDiarization bool                    `json:"supports_speaker_diarization"`
	MaxSpeakers        bool                    `json:"supports_max_speakers"`
	Punctuation        bool                    `json:"supports_punctuation"`
	Hotwords           bool                    `json:"supports_hotwords"`
	Abbreviations      bool                    `json:"supports_abbreviations"`
	Defaults           TranscriptionParameters `json:"defaults"`
}
type TranscriptionModel struct {
	ID            string                             `json:"id"`
	ProviderID    string                             `json:"provider_id"`
	ProviderName  string                             `json:"provider_name"`
	ProviderKind  string                             `json:"provider_kind"`
	Slug          string                             `json:"slug"`
	Label         string                             `json:"label"`
	Description   string                             `json:"description"`
	MaxInputBytes int64                              `json:"max_input_bytes"`
	Parameters    TranscriptionParameterCapabilities `json:"parameter_capabilities"`
}
type TranscriptionOptions struct {
	Items         []TranscriptionModel `json:"items"`
	MaxInputBytes int64                `json:"max_input_bytes"`
	Extensions    []string             `json:"accepted_extensions"`
	MIMETypes     []string             `json:"accepted_mime_types"`
}
type ModelOptions struct {
	Models        []ApplicationModel   `json:"models"`
	Transcription TranscriptionOptions `json:"transcription"`
}

type TranscriptionParameterRequest struct {
	ModelID    string         `json:"model_id"`
	ByteSize   int64          `json:"byte_size"`
	Mode       string         `json:"mode,omitempty"`
	Parameters map[string]any `json:"parameters"`
}
type TranscriptionResolution struct {
	Parameters map[string]any `json:"parameters"`
	ByteLimit  int64          `json:"byte_limit"`
}
