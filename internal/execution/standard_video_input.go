package execution

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"slices"
	"strconv"
	"strings"

	"github.com/future-props-lab/fpl-core/internal/generationcatalog"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

type videoInputFile struct{ ID, Field string }

// Translate workshop input names without transmitting local resource IDs.
// The declared arrays carry ordering; ResourceIDs is only the authorization set.
func standardVideoInput(r protocol.Execution) (map[string]any, []videoInputFile, error) {
	row, declared, err := generationcatalog.StandardVideoTemplate(r.Model)
	if err != nil {
		return nil, nil, err
	}
	firstFrameField := "input_reference"
	if declared {
		// The gateway groups multipart files by field before assigning image
		// slots. Keep both frames in one ordered group.
		firstFrameField = "image[]"
	}
	body := map[string]any{"model": r.Model, "prompt": r.Prompt}
	files := []videoInputFile{}
	used := map[string]bool{}
	add := func(id, field string) error {
		if id == "" || used[id] || !slices.Contains(r.ResourceIDs, id) {
			return standardError("invalid_reference_layout", false)
		}
		used[id] = true
		files = append(files, videoInputFile{id, field})
		return nil
	}
	for _, entry := range []struct {
		key, field string
		single     bool
	}{
		{"first_frame_asset_id", firstFrameField, true}, {"last_frame_asset_id", "image[]", true},
		{"reference_asset_ids", "image[]", false}, {"audio_asset_ids", "audio[]", false}, {"video_asset_ids", "video[]", false},
	} {
		v, exists := r.Parameters[entry.key]
		if !exists || v == nil {
			continue
		}
		if entry.single {
			id, ok := v.(string)
			if !ok {
				return nil, nil, standardError("invalid_reference_layout", false)
			}
			if id != "" {
				if err := add(id, entry.field); err != nil {
					return nil, nil, err
				}
			}
			continue
		}
		raw, err := sdkJSONBody(map[string]any{"ids": v})
		if err != nil {
			return nil, nil, err
		}
		var list struct {
			IDs []string `json:"ids"`
		}
		if err := json.Unmarshal(raw, &list); err != nil {
			return nil, nil, standardError("invalid_reference_layout", false)
		}
		for _, id := range list.IDs {
			if err := add(id, entry.field); err != nil {
				return nil, nil, err
			}
		}
	}
	if len(files) > 0 && len(used) != len(r.ResourceIDs) {
		return nil, nil, standardError("invalid_reference_layout", false)
	}
	if len(files) == 0 {
		for _, id := range r.ResourceIDs {
			field := ""
			if len(r.ResourceIDs) == 1 {
				field = "input_reference"
			}
			if err := add(id, field); err != nil {
				return nil, nil, err
			}
		}
	}
	set := func(k string, v any) error {
		if _, exists := body[k]; exists {
			return standardError("conflicting_parameter", false)
		}
		body[k] = v
		return nil
	}
	for k, v := range r.Parameters {
		if v == nil {
			continue
		}
		switch k {
		case "first_frame_asset_id", "last_frame_asset_id", "reference_asset_ids", "audio_asset_ids", "video_asset_ids", "mode":
			continue
		case "model", "prompt", "input_reference", "file", "base_url", "api_key", "headers", "url":
			return nil, nil, standardError("reserved_parameter", false)
		case "seconds":
			k = "duration"
		case "workflow_mode":
			k = "mode"
		case "model_parameters":
			raw, err := json.Marshal(v)
			if err != nil {
				return nil, nil, err
			}
			var fields map[string]any
			decoder := json.NewDecoder(bytes.NewReader(raw))
			decoder.UseNumber()
			if decoder.Decode(&fields) != nil || fields == nil {
				return nil, nil, standardError("invalid_input", false)
			}
			var fieldsByName map[string]json.RawMessage
			if !declared || json.Unmarshal(row.ParameterFields, &fieldsByName) != nil {
				return nil, nil, fault.New(422, "missing_parameter_declaration", "当前模型缺少已确认的专用参数声明")
			}
			for key, value := range fields {
				if _, ok := fieldsByName[key]; !ok {
					return nil, nil, fault.New(422, "unknown_model_parameter", fmt.Sprintf("接口未确认参数 %s", key))
				}
				if key == "workflow_mode" {
					key = "mode"
				}
				if err := set(key, value); err != nil {
					return nil, nil, err
				}
			}
			continue
		case "workflow_parameters":
			raw, err := sdkJSONBody(map[string]any{"workflow": v})
			if err != nil {
				return nil, nil, err
			}
			var x struct {
				Workflow map[string]any `json:"workflow"`
			}
			dec := json.NewDecoder(bytes.NewReader(raw))
			dec.UseNumber()
			if dec.Decode(&x) != nil || x.Workflow == nil {
				return nil, nil, standardError("invalid_input", false)
			}
			for key, value := range x.Workflow {
				if !slices.Contains([]string{"width", "height", "seed", "megapixels", "upscale_factor", "video_subject_to_replace"}, key) {
					return nil, nil, standardError("reserved_parameter", false)
				}
				if value != nil {
					if err := set(key, value); err != nil {
						return nil, nil, err
					}
				}
			}
			continue
		}
		if err := set(k, v); err != nil {
			return nil, nil, err
		}
	}
	if len(files) > 64 {
		return nil, nil, fmt.Errorf("too many video reference files")
	}
	if declared {
		if err := validateDeclaredVideoParameters(row, body); err != nil {
			return nil, nil, err
		}
	} else if duration, ok := body["duration"]; ok {
		// Generic LiteLLM video submissions use seconds. The declared World
		// Line workflows require duration and reject seconds at the gateway.
		body["seconds"] = duration
		delete(body, "duration")
	}
	return body, files, nil
}

func validateDeclaredVideoParameters(row protocol.GenerationOption, body map[string]any) error {
	type fieldSpec struct {
		Type     string
		Label    string
		Minimum  *float64
		Maximum  *float64
		Step     *float64
		Choices  []string
		Required bool
		Default  any
	}
	fields := map[string]fieldSpec{}
	if len(row.ParameterFields) > 0 {
		var caps struct {
			SupportsPrompt *bool `json:"supports_prompt"`
		}
		if err := json.Unmarshal(row.VideoCapabilities, &caps); err != nil {
			return err
		}
		if caps.SupportsPrompt != nil && !*caps.SupportsPrompt {
			delete(body, "prompt")
		}
		if err := json.Unmarshal(row.ParameterFields, &fields); err != nil {
			return err
		}
		for key := range body {
			if key == "model" || key == "prompt" {
				continue
			}
			name := key
			if key == "mode" {
				name = "workflow_mode"
			}
			if _, ok := fields[name]; !ok && key != "duration" {
				return fault.New(422, "unknown_model_parameter", fmt.Sprintf("接口未确认参数 %s", key))
			}
		}
		if _, supportsDuration := fields["duration"]; !supportsDuration && body["duration"] != nil {
			return fault.New(422, "unsupported_video_duration", "当前视频工作流没有时长参数")
		}
	} else if len(row.WorkflowCapabilities) > 0 && string(row.WorkflowCapabilities) != "null" {
		var workflow struct {
			Parameters    map[string]fieldSpec
			SupportsRatio bool `json:"supports_ratio"`
		}
		if err := json.Unmarshal(row.WorkflowCapabilities, &workflow); err != nil {
			return err
		}
		for key, spec := range workflow.Parameters {
			spec.Type = "number"
			fields[key] = spec
		}
		if workflow.SupportsRatio {
			fields["ratio"] = fieldSpec{Type: "string", Choices: []string{"16:9", "9:16", "4:3", "3:4", "1:1"}}
		}
	}
	for key, spec := range fields {
		field := key
		if key == "workflow_mode" {
			field = "mode"
		}
		value, exists := body[field]
		if !exists || value == nil || value == "" {
			if spec.Required && spec.Default == nil {
				return fault.New(422, "missing_model_parameter", fmt.Sprintf("缺少必填参数 %s", key))
			}
			delete(body, field)
			continue
		}
		invalid := false
		switch spec.Type {
		case "number":
			n, e := strconv.ParseFloat(fmt.Sprint(value), 64)
			invalid = e != nil || math.IsNaN(n) || math.IsInf(n, 0)
			if _, boolValue := value.(bool); boolValue {
				invalid = true
			}
			if spec.Minimum != nil && n < *spec.Minimum || spec.Maximum != nil && n > *spec.Maximum {
				invalid = true
			}
			if spec.Step != nil && *spec.Step == 1 {
				exact, ok := new(big.Int).SetString(fmt.Sprint(value), 10)
				if !ok {
					invalid = true
				} else {
					n := new(big.Rat).SetInt(exact)
					if spec.Minimum != nil && n.Cmp(new(big.Rat).SetFloat64(*spec.Minimum)) < 0 ||
						spec.Maximum != nil && n.Cmp(new(big.Rat).SetFloat64(*spec.Maximum)) > 0 {
						invalid = true
					}
					if _, textual := value.(string); textual {
						body[field] = json.Number(exact.String())
					}
				}
			}
			if spec.Step != nil && *spec.Step > 0 && *spec.Step != 1 {
				base := 0.0
				if spec.Minimum != nil {
					base = *spec.Minimum
				}
				q := (n - base) / *spec.Step
				if math.Abs(q-math.Round(q)) > 1e-7 {
					invalid = true
				}
			}
		case "string":
			v, ok := value.(string)
			invalid = !ok || len(spec.Choices) > 0 && !slices.Contains(spec.Choices, v)
		case "boolean":
			_, ok := value.(bool)
			invalid = !ok
		}
		if invalid {
			return fault.New(422, "invalid_model_parameter", fmt.Sprintf("参数 %s 不符合接口声明的类型、范围或选项，请检查后重新提交", key))
		}
	}
	return nil
}

func validateStandardVideoModel(r protocol.Execution, counts map[string]int, total int64) error {
	row, ok, err := generationcatalog.StandardVideoTemplate(r.Model)
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}
	body, _, err := standardVideoInput(r)
	if err != nil {
		return err
	}
	var caps struct {
		Limits         map[string]int `json:"reference_limits"`
		Minimums       map[string]int `json:"reference_minimums"`
		MaxBytes       int64          `json:"max_reference_bytes"`
		PromptRequired bool           `json:"prompt_required"`
	}
	if len(row.ParameterFields) > 0 {
		if json.Unmarshal(row.VideoCapabilities, &caps) != nil {
			return standardError("invalid_model_declaration", false)
		}
		for _, kind := range []string{"image", "audio", "video"} {
			count := counts[kind]
			if count < caps.Minimums[kind] || count > caps.Limits[kind] {
				return fault.New(422, "invalid_video_references", fmt.Sprintf("%s 本次参与 %d 个，接口允许 %d–%d 个，请确认参与素材", kind, count, caps.Minimums[kind], caps.Limits[kind]))
			}
		}
	}
	if len(row.WorkflowCapabilities) > 0 && string(row.WorkflowCapabilities) != "null" {
		if json.Unmarshal(row.WorkflowCapabilities, &caps) != nil {
			return standardError("invalid_model_declaration", false)
		}
		caps.PromptRequired = true
		seconds, err := strconv.Atoi(fmt.Sprint(body["duration"]))
		if err != nil || seconds < 4 || seconds > 15 {
			return fault.New(422, "invalid_video_duration", "当前视频模型时长必须为4至15之间的整数秒，请调整后重新提交")
		}
		for kind, count := range counts {
			if count > caps.Limits[kind] {
				label := map[string]string{"image": "图片", "audio": "音频", "video": "视频"}[kind]
				return fault.New(422, "invalid_video_references", fmt.Sprintf("当前模型最多支持%d份参考%s；请调整素材或切换模型", caps.Limits[kind], label))
			}
		}
	}
	if caps.MaxBytes > 0 && total > caps.MaxBytes {
		return fault.New(413, "input_too_large", "参考素材总大小超过当前模型上限")
	}
	if caps.PromptRequired && strings.TrimSpace(r.Prompt) == "" {
		return fault.New(422, "missing_model_prompt", "当前视频模型需要填写提示词")
	}
	return nil
}
