package taskstore

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

const modelObservationPrefix = ".model-observations-v1-"
const maxModelObservations = 32 << 20

// ModelObservation is received evidence, not an immutable final outcome. Private
// contains provider IDs/URLs and frozen inputs; only Partial is a public result.
// No public HTTP endpoint accepts these records.
type ModelObservation struct {
	Private       json.RawMessage `json:"private,omitempty"`
	Partial       json.RawMessage `json:"partial,omitempty"`
	Problem       *TaskError      `json:"problem,omitempty"`
	Interrupted   bool            `json:"interrupted"`
	QueryEvidence bool            `json:"query_evidence,omitempty"`
	Waiting       string          `json:"waiting,omitempty"`
}

func (ModelObservation) Format(state fmt.State, _ rune) {
	fmt.Fprint(state, "<private model observation>")
}

type modelObservations struct {
	Version int                `json:"version"`
	TaskID  string             `json:"task_id"`
	Binding string             `json:"binding"`
	Records []ModelObservation `json:"records"`
}

func (s *Store) modelObservationsPath(id string) (string, error) {
	if _, err := s.outcomePath(id); err != nil {
		return "", err
	}
	return filepath.Join(s.root, modelObservationPrefix+id+".json"), nil
}

func modelIssueBinding(task Task) (string, error) {
	if task.ExecutionProtocol != 2 || ExecutionOwner(task) != ModelOwner || !modelEverIssued(task) {
		return "", fault.New(409, "model_issue_required", "没有本地模型领取证据，未接管任务")
	}
	binding, err := outcomeBinding(task)
	if err != nil {
		return "", err
	}
	var proof struct {
		Version int    `json:"version"`
		Binding string `json:"binding"`
	}
	if json.Unmarshal(task.extra[modelIssuedOnce], &proof) != nil || proof.Version != 1 || proof.Binding != binding {
		return "", fault.New(409, "model_issue_conflict", "模型领取证据与原任务不匹配")
	}
	return binding, nil
}

func validateModelObservation(observation ModelObservation) error {
	if observation.Waiting != "" && observation.Waiting != "waiting_input" && observation.Waiting != "waiting_auth" && observation.Waiting != "processing" {
		return fault.New(422, "invalid_agent_wait", "远程智能体等待状态无效")
	}
	for _, raw := range []json.RawMessage{observation.Private, observation.Partial} {
		if len(raw) > 2<<20 || len(raw) != 0 && !json.Valid(raw) {
			return fault.New(422, "invalid_model_observation", "模型观察无效或超过限制")
		}
	}
	if observation.Interrupted && (observation.Problem == nil || observation.Problem.Code == "") {
		return fault.New(422, "invalid_model_observation", "未知结果须保留明确状态")
	}
	if observation.QueryEvidence && len(observation.Private) == 0 {
		return fault.New(422, "invalid_model_observation", "原任务核对提示缺少私有事实")
	}
	return nil
}

func readModelObservations(path, id, binding string) (modelObservations, error) {
	var value modelObservations
	raw, err := privatefile.Read(path, maxModelObservations)
	if err != nil {
		return value, err
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&value) != nil || decoder.Decode(new(any)) != io.EOF || value.Version != 1 || value.TaskID != id || value.Binding != binding || len(value.Records) == 0 || len(value.Records) > 4096 {
		return modelObservations{}, fault.New(409, "model_observation_conflict", "模型观察文件不能识别或绑定冲突；保留原件")
	}
	for _, record := range value.Records {
		if err := validateModelObservation(record); err != nil {
			return modelObservations{}, err
		}
	}
	return value, nil
}

// ObserveModel writes private evidence before its SQL projection. Unknown facts
// never become Outcome=interrupted, so a later confirmed receipt can settle.
// The original issued snapshot also retains evidence while SQL is unavailable.
func (s *Store) ObserveModel(ctx context.Context, issued Task, observation ModelObservation) (Task, error) {
	if err := validateModelObservation(observation); err != nil {
		return Task{}, err
	}
	binding, err := modelIssueBinding(issued)
	if err != nil {
		return Task{}, err
	}
	path, err := s.modelObservationsPath(issued.ID)
	if err != nil {
		return Task{}, err
	}
	s.outcomeMu.Lock()
	defer s.outcomeMu.Unlock()
	if current, err := s.Task(ctx, issued.ID); err == nil {
		actual, err := modelIssueBinding(current)
		if err != nil {
			return current, err
		}
		if actual != binding {
			return current, fault.New(409, "model_observation_conflict", "模型观察与任务不匹配")
		}
	} else {
		var problem *fault.Error
		if errors.As(err, &problem) {
			return Task{}, err
		}
	}
	journal, err := readModelObservations(path, issued.ID, binding)
	if os.IsNotExist(err) {
		journal = modelObservations{Version: 1, TaskID: issued.ID, Binding: binding}
	} else if err != nil {
		return Task{}, err
	}
	// A retained write whose SQL acknowledgement failed can be retried exactly.
	incoming, _ := json.Marshal(observation)
	duplicate := false
	for _, record := range journal.Records {
		prior, _ := json.Marshal(record)
		if bytes.Equal(prior, incoming) {
			duplicate = true
			break
		}
	}
	if !duplicate {
		journal.Records = append(journal.Records, observation)
	}
	raw, err := json.Marshal(journal)
	if err != nil {
		return Task{}, err
	}
	if len(raw) > maxModelObservations || len(journal.Records) > 4096 {
		return Task{}, fault.New(409, "model_observation_limit", "模型观察达到限制；未继续外部操作")
	}
	writeErr := privatefile.Write(path, raw)
	projected, projectErr := s.projectModelObservations(ctx, journal)
	return projected, errors.Join(writeErr, projectErr)
}

func (s *Store) projectModelObservations(ctx context.Context, journal modelObservations) (Task, error) {
	current, err := s.Task(ctx, journal.TaskID)
	if err != nil {
		return current, err
	}
	actual, err := modelIssueBinding(current)
	if err != nil {
		return current, err
	}
	if actual != journal.Binding {
		return current, fault.New(409, "model_observation_conflict", "模型观察与任务不匹配")
	}
	if current.Outcome != nil {
		return current, nil
	}
	return s.Transition(ctx, current.ID, current.Status, func(task *Task) error {
		if task.Outcome != nil {
			return fault.New(409, "model_outcome_confirmed", "任务已有确认结果，未覆盖")
		}
		for _, record := range journal.Records {
			if record.Waiting != "" && (task.Status == "running" || task.Status == "processing" || task.Status == "waiting_input" || task.Status == "waiting_auth") {
				task.Status = record.Waiting
			}
			if record.QueryEvidence {
				if err := markModelQueryEvidence(task); err != nil {
					return err
				}
			}
			if len(record.Partial) > 0 {
				task.Result = append(json.RawMessage(nil), record.Partial...)
			}
			if record.Interrupted {
				if task.Status != "cancelled" {
					task.Status = "interrupted"
				}
				problem := *record.Problem
				task.Error = &problem
			}
		}
		return nil
	})
}

// ModelEvidence is an account-private, read-only snapshot, never a live claim.
type ModelEvidence struct{ records []ModelObservation }

func (ModelEvidence) Format(state fmt.State, _ rune) { fmt.Fprint(state, "<private model evidence>") }
func (ModelEvidence) MarshalJSON() ([]byte, error) {
	return nil, fmt.Errorf("private model evidence cannot be serialized")
}
func (e ModelEvidence) Records() []ModelObservation {
	raw, _ := json.Marshal(e.records)
	var records []ModelObservation
	_ = json.Unmarshal(raw, &records)
	return records
}
func (s *Store) ModelEvidence(ctx context.Context, id string) (ModelEvidence, error) {
	s.outcomeMu.Lock()
	defer s.outcomeMu.Unlock()
	task, err := s.Task(ctx, id)
	if err != nil {
		return ModelEvidence{}, err
	}
	binding, err := modelIssueBinding(task)
	if err != nil {
		return ModelEvidence{}, err
	}
	path, err := s.modelObservationsPath(id)
	if err != nil {
		return ModelEvidence{}, err
	}
	journal, err := readModelObservations(path, id, binding)
	return ModelEvidence{records: journal.Records}, err
}

// FlushModelObservations only repairs local projections. It does not obtain a
// live claim, call a driver, poll a provider, or interpret an unknown as failed.
func (s *Store) FlushModelObservations(ctx context.Context) error {
	s.outcomeMu.Lock()
	defer s.outcomeMu.Unlock()
	entries, err := os.ReadDir(s.root)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), modelObservationPrefix) {
			continue
		}
		id := strings.TrimSuffix(strings.TrimPrefix(entry.Name(), modelObservationPrefix), ".json")
		path, err := s.modelObservationsPath(id)
		if err != nil {
			return err
		}
		if filepath.Base(path) != entry.Name() {
			return fault.New(409, "model_observation_conflict", "模型观察文件名无效")
		}
		task, err := s.Task(ctx, id)
		if err != nil {
			return err
		}
		binding, err := modelIssueBinding(task)
		if err != nil {
			return err
		}
		journal, err := readModelObservations(path, id, binding)
		if err != nil {
			return err
		}
		if _, err = s.projectModelObservations(ctx, journal); err != nil {
			return err
		}
	}
	return nil
}
