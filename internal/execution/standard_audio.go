package execution

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	openai "github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/packages/param"
)

// Audio generation uses the chat audio contract, distinct from text-to-speech.
// Music/SFX providers can be used when their gateway implements this contract.
func (d *HTTPDriver) sdkAudio(ctx context.Context, r protocol.Execution, client openai.Client, emit Emit, observe func(taskstore.ModelObservation) error) (json.RawMessage, error) {
	body, e := d.standardPayload(ctx, r, false)
	if e != nil {
		return nil, e
	}
	body["stream"] = false
	if body["modalities"] == nil {
		body["modalities"] = []string{"text", "audio"}
	}
	if body["audio"] == nil {
		body["audio"] = map[string]any{"voice": "alloy", "format": "wav"}
	}
	audio, ok := body["audio"].(map[string]any)
	if !ok {
		return nil, standardError("invalid_audio_parameters", false)
	}
	format, _ := audio["format"].(string)
	media := map[string]string{"wav": "audio/wav", "mp3": "audio/mpeg", "opus": "audio/ogg", "flac": "audio/flac", "aac": "audio/aac", "pcm16": "audio/pcm"}[format]
	if media == "" {
		return nil, standardError("unsupported_audio_format", false)
	}
	encoded, e := sdkJSONBody(body)
	if e != nil {
		return nil, e
	}
	result, e := client.Chat.Completions.New(ctx, param.Override[openai.ChatCompletionNewParams](encoded))
	if e != nil {
		return nil, sdkError(e)
	}
	if len(result.Choices) == 0 || len(result.Choices) > 64 {
		return nil, standardError("invalid_audio_result", true)
	}
	if e = saveStandard(observe, standardRecord{Expected: len(result.Choices)}, true); e != nil {
		return nil, e
	}
	out := []protocol.Resource{}
	for i, choice := range result.Choices {
		if choice.FinishReason == "" || choice.Message.Audio.Data == "" {
			return nil, standardError("incomplete_audio_result", true)
		}
		if e = emit(choice.Message.Content + choice.Message.Audio.Transcript); e != nil {
			return nil, e
		}
		resource, e := d.saveStream(ctx, r, "audio-"+strconv.Itoa(i), media, base64.NewDecoder(base64.StdEncoding, strings.NewReader(choice.Message.Audio.Data)), observe)
		if e != nil {
			return nil, e
		}
		out = append(out, resource)
	}
	return json.Marshal(map[string]any{"resources": out, "usage": result.Usage})
}
