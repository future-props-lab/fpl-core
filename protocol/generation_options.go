package protocol

import "encoding/json"

// GenerationOption exposes maintained provider parameter declarations, never
// endpoints, credentials, weights, prepared inputs or an execution capability.
type GenerationOption struct {
	ID                   string          `json:"id"`
	ProviderID           string          `json:"provider_id"`
	ProviderName         string          `json:"provider_name"`
	ProviderKind         string          `json:"provider_kind"`
	Icon                 string          `json:"icon"`
	Kind                 string          `json:"kind"`
	Slug                 string          `json:"slug"`
	Label                string          `json:"label"`
	Description          string          `json:"description"`
	ParameterFields      json.RawMessage `json:"parameter_fields,omitempty"`
	Sizes                []string        `json:"sizes"`
	MaxReferenceImages   int             `json:"max_reference_images"`
	SupportsSeed         *bool           `json:"supports_seed"`
	MaxPromptLength      *int            `json:"max_prompt_length"`
	VideoCapabilities    json.RawMessage `json:"video_capabilities"`
	WorkflowCapabilities json.RawMessage `json:"workflow_capabilities"`
	ReferenceMIMETypes   []string        `json:"reference_mime_types"`
}
type GenerationOptions struct {
	Models          []GenerationOption `json:"models"`
	ParameterModels []GenerationOption `json:"parameter_models,omitempty"`
}
