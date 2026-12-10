package catalog

import (
	"context"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/textutil"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func (c Catalog) TranscriptionParameters(ctx context.Context, r protocol.TranscriptionParameterRequest) (protocol.TranscriptionResolution, error) {
	var result protocol.TranscriptionResolution
	v, err := c.View(ctx)
	if err != nil {
		return result, err
	}
	found := false
	for _, p := range v.Providers {
		for _, m := range p.Models {
			if m.ID == r.ModelID {
				found = StandardKind(p.Kind) && p.Enabled && m.Enabled && slices.Contains(m.Capabilities, "speech_recognition")
			}
		}
	}
	if !found {
		return result, fault.New(409, "model_unavailable", "识别模型不可用")
	}
	if r.ByteSize < 1 || r.ByteSize > protocol.MaxTranscriptionBytes {
		return result, fault.New(413, "asr_input_too_large", "语音原件超过当前模型大小限制")
	}
	result.ByteLimit = protocol.MaxTranscriptionBytes
	if r.Mode == "galgame" {
		language, ok := r.Parameters["language"]
		if !ok {
			language = "auto"
		}
		result.Parameters = map[string]any{"language": language}
		return result, nil
	}
	language := "auto"
	if raw, ok := r.Parameters["language"]; ok && raw != nil {
		value, ok := raw.(string)
		if !ok || utf8.RuneCountInString(value) > 128 {
			return result, fault.New(422, "transcription_parameters_invalid", "识别参数不受当前模型支持")
		}
		value = textutil.Fold(strings.ReplaceAll(textutil.Trim(value), "_", "-"))
		primary := strings.SplitN(value, "-", 2)[0]
		if slices.Contains([]string{"auto", "zh", "en", "ja", "ko"}, value) {
			language = value
		} else if slices.Contains([]string{"zh", "en", "ja", "ko"}, primary) {
			language = primary
		}
	}
	if raw, ok := r.Parameters["target_language"]; ok && raw != nil {
		value, ok := raw.(string)
		if !ok || utf8.RuneCountInString(value) > 64 {
			return result, fault.New(422, "transcription_parameters_invalid", "识别参数不受当前模型支持")
		}
		// The current OpenAI-compatible contract advertises no target translation languages.
		if value != "" {
			return result, fault.New(409, "target_language_unsupported", "当前模型不支持所选输出语言")
		}
	}
	result.Parameters = map[string]any{"language": language, "target_language": nil, "enable_word_timestamps": false, "enable_text_edit": false, "enable_speaker_diarization": false, "max_speakers": nil, "enable_punctuation": false, "hotwords": nil, "abbreviations": false}
	return result, nil
}
