package httpapi

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/future-props-lab/fpl-core/internal/tenants"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

func transcriptionSource(ctx context.Context, t *tenants.Tenant, application, id string) (protocol.TranscriptionSource, error) {
	var result protocol.TranscriptionSource
	if application != "core" && application != "dsh-audio-annotation" {
		return result, fault.New(403, "forbidden", "当前应用没有转录来源导入能力")
	}
	task, err := t.Store.Task(ctx, id)
	if err != nil {
		return result, err
	}
	if task.Status != "completed" || task.Request.Capability != "speech_recognition" || len(task.Request.ResourceIDs) != 1 {
		return result, fault.New(409, "transcription_not_importable", "需要已完成且保留原音频的识别任务")
	}
	resource, err := t.Store.Resource(ctx, task.Request.ResourceIDs[0])
	if err != nil {
		return result, err
	}
	if !strings.HasPrefix(resource.MIMEType, "audio/") || resource.ByteSize <= 0 || resource.ByteSize > 100<<20 {
		return result, fault.New(409, "transcription_source_unavailable", "原音频不可用于标注导入")
	}
	original, _, err := t.Resources.Content(ctx, resource.ID)
	if err != nil {
		return result, fault.New(409, "transcription_source_unavailable", "识别任务的原音频尚未就绪")
	}
	original.Close()
	result = protocol.TranscriptionSource{TaskID: task.ID, Resource: resource, Text: task.Text, Segments: []protocol.TranscriptSegment{}}
	if len(task.Result) > 0 && string(task.Result) != "null" {
		var payload struct {
			Text     string                       `json:"text"`
			Segments []protocol.TranscriptSegment `json:"segments"`
		}
		if err := json.Unmarshal(task.Result, &payload); err != nil {
			return result, fault.New(409, "transcription_segments_invalid", "识别任务的文本或分段格式无效")
		}
		if result.Text == "" {
			result.Text = payload.Text
		}
		if payload.Segments != nil {
			result.Segments = payload.Segments
		}
	}
	return result, nil
}
