package execution

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/future-props-lab/fpl-core/internal/catalog"
	"github.com/future-props-lab/fpl-core/internal/providerresult"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	openai "github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
)

// This is the maintained LiteLLM-compatible jobs contract, not a removed
// OpenAI VideosService. Only the SDK's public transport extension is used.
type standardVideo struct {
	ID       string              `json:"id"`
	Status   string              `json:"status"`
	Progress int                 `json:"progress"`
	Error    *protocol.TaskError `json:"error,omitempty"`
}
type standardRecord struct {
	Version  int    `json:"version"`
	VideoID  string `json:"video_id,omitempty"`
	Slot     string `json:"slot,omitempty"`
	URL      string `json:"url,omitempty"`
	Expected int    `json:"expected,omitempty"`
}

func saveStandard(observe func(taskstore.ModelObservation) error, r standardRecord, query bool) error {
	r.Version = 1
	raw, _ := json.Marshal(map[string]any{"standard_model": r})
	if observe == nil || observe(taskstore.ModelObservation{Private: raw, QueryEvidence: query}) != nil {
		return standardError("model_observation_unconfirmed", true)
	}
	return nil
}

func (d *HTTPDriver) sdkVideo(ctx context.Context, r protocol.Execution, client openai.Client, id string, observe func(taskstore.ModelObservation) error) (json.RawMessage, error) {
	a, ok := CurrentModelAuthority(ctx)
	if !ok || d.Results == nil || observe == nil {
		return nil, standardError("model_observer_required", false)
	}
	if id == "" {
		if a.IsRecovery() {
			return nil, standardError("original_video_id_missing", true)
		}
		body, files, err := standardVideoInput(r)
		if err != nil {
			return nil, err
		}
		var form bytes.Buffer
		writer := multipart.NewWriter(&form)
		for key, value := range body {
			text, ok := value.(string)
			if !ok {
				raw, err := json.Marshal(value)
				if err != nil {
					return nil, standardError("invalid_input", false)
				}
				text = string(raw)
			}
			if err := writer.WriteField(key, text); err != nil {
				return nil, err
			}
		}
		for _, input := range files {
			file, info, err := d.inputResource(ctx, r.ApplicationID, input.ID)
			if err != nil {
				return nil, standardError("invalid_input", false)
			}
			if info.ByteSize > 32<<20 {
				file.Close()
				return nil, standardError("input_too_large", false)
			}
			field := input.Field
			if field == "" {
				for _, kind := range []string{"image", "audio", "video"} {
					if strings.HasPrefix(info.MIMEType, kind+"/") {
						field = kind + "[]"
						break
					}
				}
				if field == "" {
					file.Close()
					return nil, standardError("invalid_input", false)
				}
			}
			header := textproto.MIMEHeader{}
			header.Set("Content-Disposition", mime.FormatMediaType("form-data", map[string]string{"name": field, "filename": info.Name}))
			header.Set("Content-Type", info.MIMEType)
			part, err := writer.CreatePart(header)
			if err != nil {
				file.Close()
				return nil, err
			}
			n, err := io.Copy(part, io.LimitReader(file, 32<<20+1))
			file.Close()
			if err != nil {
				return nil, err
			}
			if n > 32<<20 {
				return nil, standardError("input_too_large", false)
			}
		}
		if err := writer.Close(); err != nil {
			return nil, err
		}
		if err := saveStandard(observe, standardRecord{}, false); err != nil {
			return nil, err
		}
		var video standardVideo
		e := client.Post(ctx, "videos", nil, &video, option.WithRequestBody(writer.FormDataContentType(), &form))
		if e != nil {
			return nil, sdkError(e)
		}
		id = video.ID
		if id == "" || len(id) > 2048 || id == "." || id == ".." {
			return nil, standardError("video_id_unconfirmed", true)
		}
		if e = saveStandard(observe, standardRecord{VideoID: id}, true); e != nil {
			return nil, e
		}
	}
	path := "videos/" + url.PathEscape(id)
	for {
		if e := a.Check(ctx); e != nil {
			return nil, standardError("model_authorization_unavailable", true)
		}
		var video standardVideo
		if e := client.Get(ctx, path, nil, &video); e != nil {
			return nil, standardError("video_query_unconfirmed", true)
		}
		if video.ID != "" && video.ID != id {
			return nil, standardError("video_id_conflict", true)
		}
		switch video.Status {
		case "completed", "succeeded":
			var response *http.Response
			if e := client.Get(ctx, path+"/content", nil, &response, option.WithHeader("Accept", "video/*")); e != nil {
				return nil, standardError("video_content_unconfirmed", true)
			}
			defer response.Body.Close()
			resource, e := d.saveStream(ctx, r, "video", responseMIME(response.Header, "video/mp4"), response.Body, observe)
			if e != nil {
				return nil, e
			}
			return json.Marshal(map[string]any{"resources": []protocol.Resource{resource}, "provider_task_id": id})
		case "failed", "cancelled":
			message := "模型服务确认视频任务已结束：" + video.Status
			if video.Error != nil {
				if reason := protocol.PublicModelReason(video.Error.Message); reason != "" {
					message += "：" + reason
				}
			}
			return nil, &OutcomeError{Code: "video_generation_" + video.Status, Message: message}
		case "queued", "in_progress", "processing", "running":
		default:
			return nil, standardError("unknown_video_status", true)
		}
		timer := time.NewTimer(500 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, standardError("video_result_unconfirmed", true)
		case <-timer.C:
		}
	}
}

func (d *HTTPDriver) RecoverObserved(ctx context.Context, r protocol.Execution, c catalog.Connection, recovery ModelRecovery, observe func(taskstore.ModelObservation) error) (json.RawMessage, error) {
	if c.Kind == "a2a" {
		state, err := originalA2A(recovery.Records)
		if err != nil {
			return nil, err
		}
		return d.executeA2A(ctx, r, c, func(string) error { return nil }, state, nil, observe)
	}
	a, ok := CurrentModelAuthority(ctx)
	if !ok || !a.IsRecovery() || d.Results == nil {
		return nil, standardError("model_authority_required", true)
	}
	records := map[string]standardRecord{}
	videoID := ""
	expected := 0
	for _, row := range recovery.Records {
		var v struct {
			Standard standardRecord `json:"standard_model"`
		}
		if json.Unmarshal(row.Private, &v) == nil && v.Standard.Version == 1 {
			if v.Standard.Expected > 0 {
				if expected != 0 && expected != v.Standard.Expected {
					return nil, standardError("result_count_conflict", true)
				}
				expected = v.Standard.Expected
			}
			if v.Standard.VideoID != "" {
				if videoID != "" && videoID != v.Standard.VideoID {
					return nil, standardError("video_id_conflict", true)
				}
				videoID = v.Standard.VideoID
			}
			if v.Standard.Slot != "" {
				records[v.Standard.Slot] = v.Standard
			}
		}
	}
	resources := []protocol.Resource{}
	slots := make([]string, 0, len(records))
	for slot := range records {
		slots = append(slots, slot)
	}
	sort.Strings(slots)
	for _, slot := range slots {
		record := records[slot]
		id := slotTask(a.TaskID(), slot)
		resource, present, e := d.Results.RecoverIfPresent(ctx, id, r.ApplicationID, a.Check, observe)
		if e == nil && !present {
			var selected *providerresult.InlineSummary
			for _, row := range recovery.Records {
				var v struct {
					Candidate struct {
						Record struct {
							TaskID string `json:"task_id"`
						} `json:"record"`
						Summary providerresult.InlineSummary `json:"summary"`
					} `json:"video_inline_candidate"`
				}
				if json.Unmarshal(row.Private, &v) == nil && v.Candidate.Record.TaskID == id && v.Candidate.Summary.Complete {
					copy := v.Candidate.Summary
					selected = &copy
				}
			}
			if selected != nil {
				resource, e = d.Results.RecoverSelectedInline(ctx, id, r.ApplicationID, *selected, a.Check, observe)
			} else if record.URL != "" {
				resource, e = d.Results.MaterializeMedia(ctx, id, r.ApplicationID, record.URL, a.Check, observe)
			} else {
				e = fmt.Errorf("original stream incomplete")
			}
		}
		if e != nil {
			return nil, standardError("original_result_unconfirmed", true)
		}
		resources = append(resources, resource)
	}
	if len(resources) > 0 {
		if (r.Capability == "image_generation" || r.Capability == "audio_generation") && (expected == 0 || len(resources) != expected) {
			return nil, standardError("original_results_incomplete", true)
		}
		return json.Marshal(map[string]any{"resources": resources})
	}
	if r.Capability == "video_generation" && videoID != "" {
		client, e := d.sdk(ctx, c)
		if e != nil {
			return nil, e
		}
		return d.sdkVideo(ctx, r, client, videoID, observe)
	}
	return nil, standardError("original_result_unconfirmed", true)
}
