package speechexecution

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"math"
	"strconv"

	"github.com/future-props-lab/fpl-core/internal/localspeech"
	"github.com/future-props-lab/fpl-core/internal/modeldelivery"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/internal/videoresult"
	"github.com/future-props-lab/fpl-core/protocol"
	"github.com/google/uuid"
)

type envelope struct {
	Version int             `json:"version"`
	Stage   string          `json:"stage"`
	Facts   json.RawMessage `json:"facts"`
}
type attemptFacts struct {
	TaskID         string `json:"task_id"`
	ApplicationID  string `json:"application_id"`
	Model          string `json:"model"`
	PreparedSHA256 string `json:"prepared_sha256"`
	RootSHA256     string `json:"root_sha256"`
}

func digest(raw []byte) string { h := sha256.Sum256(raw); return hex.EncodeToString(h[:]) }
func validSHA(s string) bool {
	raw, e := hex.DecodeString(s)
	return e == nil && len(raw) == 32 && hex.EncodeToString(raw) == s
}
func decode(raw []byte, v any) error {
	if len(raw) > 128<<10 {
		return unknown("speech_observation_conflict", "原语音观察超过限制")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(v) != nil || d.Decode(new(any)) != io.EOF {
		return unknown("speech_observation_conflict", "原语音观察无法核验")
	}
	return nil
}
func save(observe modeldelivery.Observer, stage string, facts json.RawMessage, query bool) error {
	raw, e := json.Marshal(envelope{1, stage, facts})
	if e != nil {
		return e
	}
	return observe(taskstore.ModelObservation{Private: raw, QueryEvidence: query})
}
func member(s string, values ...string) bool {
	for _, v := range values {
		if s == v {
			return true
		}
	}
	return false
}
func validateObservation(o localspeech.Observation, a attemptFacts) error {
	id, e := uuid.Parse(o.JobID)
	if e != nil || id == uuid.Nil || id.String() != o.JobID || o.TaskID != a.TaskID || o.ApplicationID != a.ApplicationID || o.PreparedSHA256 != a.PreparedSHA256 || !o.Attempted || !member(o.State, "issued", "completed", "failed", "unconfirmed") {
		return unknown("speech_observation_conflict", "语音观察与原领取不匹配")
	}
	if o.Output != nil {
		if o.Output.Name != "speech.wav" || o.Output.MIMEType != "audio/wav" || o.Output.ByteSize <= 0 || o.Output.ByteSize > 256<<20 || !validSHA(o.Output.SHA256) {
			return unknown("speech_observation_conflict", "原语音输出摘要无效")
		}
	}
	if o.State == "completed" && (o.Output == nil || len(o.Metrics) == 0) {
		return unknown("speech_observation_conflict", "语音完成观察缺少原件或指标")
	}
	if len(o.Metrics) > 0 {
		if _, e := safeMetrics(o.Metrics); e != nil {
			return e
		}
	}
	return nil
}
func safeMetrics(raw json.RawMessage) (map[string]json.RawMessage, error) {
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil || m == nil {
		return nil, unknown("speech_metrics_invalid", "语音指标无法核验")
	}
	for _, key := range []string{"sample_rate", "duration_seconds", "elapsed_seconds", "peak_memory_bytes", "process_peak_memory_bytes"} {
		if len(m[key]) == 0 {
			return nil, unknown("speech_metrics_invalid", "原语音指标不完整")
		}
	}
	for key, value := range m {
		if member(key, "sample_rate", "duration_seconds", "elapsed_seconds", "peak_memory_bytes", "process_peak_memory_bytes", "seed") {
			var n json.Number
			if len(value) == 0 || value[0] == '"' || json.Unmarshal(value, &n) != nil {
				return nil, unknown("speech_metrics_invalid", "语音指标类型无效")
			}
			f, e := strconv.ParseFloat(n.String(), 64)
			if e != nil || math.IsInf(f, 0) || math.IsNaN(f) || f < 0 {
				return nil, unknown("speech_metrics_invalid", "语音指标无效")
			}
			if member(key, "sample_rate", "peak_memory_bytes", "process_peak_memory_bytes", "seed") {
				n, e := strconv.ParseUint(n.String(), 10, 64)
				if e != nil || key == "sample_rate" && n == 0 || key == "seed" && n > 1<<32-1 {
					return nil, unknown("speech_metrics_invalid", "语音整数指标无效")
				}
			}
		} else if key == "clone_mode" || key == "emotion" {
			var v string
			if json.Unmarshal(value, &v) != nil || key == "clone_mode" && !member(v, "embedding", "reference") || key == "emotion" && !member(v, "neutral", "happy", "angry", "sad", "serene", "scared", "confused") {
				return nil, unknown("speech_metrics_invalid", "语音控制指标无效")
			}
		} else if key == "controls" {
			if bytes.Equal(value, []byte("null")) {
				continue
			}
			var controls map[string]json.RawMessage
			if json.Unmarshal(value, &controls) != nil || len(controls) != 1 {
				return nil, unknown("speech_metrics_invalid", "语音控制指标无效")
			}
			for k, raw := range controls {
				var n json.Number
				if len(raw) == 0 || raw[0] == '"' || json.Unmarshal(raw, &n) != nil {
					return nil, unknown("speech_metrics_invalid", "语音控制指标类型无效")
				}
				f, e := strconv.ParseFloat(n.String(), 64)
				if !member(k, "emotions.happy", "emotions.angry", "emotions.sad", "emotions.serene", "emotions.scared", "emotions.confused") || e != nil || math.IsNaN(f) || math.IsInf(f, 0) || f < 0 || f > 8 {
					return nil, unknown("speech_metrics_invalid", "语音控制指标无效")
				}
			}
		} else {
			return nil, unknown("speech_metrics_invalid", "未知语音指标不作为公开结果")
		}
	}
	return m, nil
}

func matchingResource(resource protocol.Resource, facts localspeech.Observation) bool {
	return facts.Output != nil && resource.ID == videoresult.ResourceID(facts.TaskID) && resource.ApplicationID == facts.ApplicationID && resource.Name == facts.Output.Name && resource.MIMEType == facts.Output.MIMEType && resource.SHA256 == facts.Output.SHA256 && resource.ByteSize == facts.Output.ByteSize
}
func publicResult(resource protocol.Resource, metrics json.RawMessage) (json.RawMessage, error) {
	m, e := safeMetrics(metrics)
	if e != nil {
		return nil, e
	}
	m["ok"] = json.RawMessage(`true`)
	return json.Marshal(struct {
		Resources []protocol.Resource        `json:"resources"`
		Metrics   map[string]json.RawMessage `json:"metrics"`
	}{[]protocol.Resource{resource}, m})
}
