package execution

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strconv"

	"github.com/future-props-lab/fpl-core/internal/generationcatalog"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/protocol"
)

type videoInputFile struct{ ID, Field string }

// Translate workshop input names without transmitting local resource IDs.
// The declared arrays carry ordering; ResourceIDs is only the authorization set.
func standardVideoInput(r protocol.Execution) (map[string]any, []videoInputFile, error) {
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
		{"first_frame_asset_id", "input_reference", true}, {"last_frame_asset_id", "image[]", true},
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
		case "duration":
			k = "seconds"
		case "workflow_mode":
			k = "mode"
		case "model_parameters":
			raw, err := json.Marshal(v)
			if err != nil {
				return nil, nil, err
			}
			var fields map[string]any
			if json.Unmarshal(raw, &fields) != nil || fields == nil {
				return nil, nil, standardError("invalid_input", false)
			}
			row, ok, err := generationcatalog.StandardVideoTemplate(r.Model)
			if err != nil {
				return nil, nil, err
			}
			var declared map[string]json.RawMessage
			if !ok || json.Unmarshal(row.ParameterFields, &declared) != nil {
				return nil, nil, fault.New(422, "missing_parameter_declaration", "当前模型缺少已确认的专用参数声明")
			}
			for key, value := range fields {
				if _, ok := declared[key]; !ok {
					return nil, nil, fault.New(422, "unknown_model_parameter", fmt.Sprintf("接口未确认参数 %s", key))
				}
				if key == "duration" {
					key = "seconds"
				} else if key == "workflow_mode" {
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
	if err := validateDeclaredVideoParameters(r.Model, body); err != nil {
		return nil, nil, err
	}
	return body, files, nil
}

func validateDeclaredVideoParameters(model string, body map[string]any) error {
	row, ok, err := generationcatalog.StandardVideoTemplate(model)
	if err != nil || !ok || len(row.ParameterFields) == 0 {
		return err
	}
	var fields map[string]struct {
		Type     string
		Label    string
		Minimum  *float64
		Maximum  *float64
		Step     *float64
		Choices  []string
		Required bool
		Default  any
	}
	if err := json.Unmarshal(row.ParameterFields, &fields); err != nil {
		return err
	}
	for key, spec := range fields {
		field := key
		if key == "duration" {
			field = "seconds"
		} else if key == "workflow_mode" {
			field = "mode"
		}
		value, exists := body[field]
		if !exists || value == nil || value == "" {
			if spec.Required && spec.Default == nil {
				return fault.New(422, "missing_model_parameter", fmt.Sprintf("缺少必填参数 %s", key))
			}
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
			if spec.Step != nil && *spec.Step > 0 {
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
		Limits   map[string]int `json:"reference_limits"`
		Minimums map[string]int `json:"reference_minimums"`
		MaxBytes int64          `json:"max_reference_bytes"`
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
		seconds, err := strconv.ParseFloat(fmt.Sprint(body["seconds"]), 64)
		if err != nil || math.IsNaN(seconds) || math.IsInf(seconds, 0) || seconds < 4 || seconds > 15 {
			return fault.New(422, "invalid_video_duration", "当前视频模型时长必须为4至15秒，请调整后重新提交")
		}
		for kind, count := range counts {
			if count > caps.Limits[kind] {
				label := map[string]string{"image": "图片", "audio": "音频", "video": "视频"}[kind]
				return fault.New(422, "invalid_video_references", fmt.Sprintf("当前模型最多支持%d份参考%s；请调整素材或切换模型", caps.Limits[kind], label))
			}
		}
		if caps.MaxBytes > 0 && total > caps.MaxBytes {
			return fault.New(413, "input_too_large", "参考素材总大小超过当前模型上限")
		}
	}
	return nil
}
