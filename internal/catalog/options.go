package catalog

import (
	"context"
	"slices"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func TranscriptionCapabilities() protocol.TranscriptionParameterCapabilities {
	return protocol.TranscriptionParameterCapabilities{LanguageMode: "select", Languages: []protocol.LanguageOption{{Value: "auto", Label: "自动识别"}, {Value: "zh", Label: "中文"}, {Value: "en", Label: "English"}, {Value: "ja", Label: "日本語"}, {Value: "ko", Label: "한국어"}}, TargetLanguages: []protocol.LanguageOption{}, Defaults: protocol.TranscriptionParameters{Language: "auto"}}
}
func (c Catalog) Options(ctx context.Context) (protocol.ModelOptions, error) {
	view, err := c.View(ctx)
	if err != nil {
		return protocol.ModelOptions{}, err
	}
	result := protocol.ModelOptions{Models: []protocol.ApplicationModel{}, Transcription: protocol.TranscriptionOptions{Items: []protocol.TranscriptionModel{}, MaxInputBytes: protocol.MaxTranscriptionBytes, Extensions: []string{".wav", ".mp3", ".m4a", ".ogg", ".flac"}, MIMETypes: []string{"audio/wav", "audio/mpeg", "audio/mp4", "audio/ogg", "audio/flac"}}}
	for _, p := range view.Providers {
		if !p.Enabled {
			continue
		}
		for _, m := range p.Models {
			if !m.Enabled {
				continue
			}
			result.Models = append(result.Models, protocol.ApplicationModel{ByteLimit: protocol.MaxTranscriptionBytes, ID: m.ID, Label: p.Name + " · " + m.Label, ConnectionID: p.ID, ProviderID: p.ID, ProviderName: p.Name, Model: m.Slug, Capabilities: m.Capabilities})
			if StandardKind(p.Kind) && slices.Contains(m.Capabilities, "speech_recognition") {
				result.Transcription.Items = append(result.Transcription.Items, protocol.TranscriptionModel{ID: m.ID, ProviderID: p.ID, ProviderName: p.Name, ProviderKind: p.Kind, Slug: m.Slug, Label: m.Label, Description: m.Description, MaxInputBytes: protocol.MaxTranscriptionBytes, Parameters: TranscriptionCapabilities()})
			}
		}
	}
	return result, nil
}
