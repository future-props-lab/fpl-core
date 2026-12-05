package taskstore

import "encoding/json"

const modelQueryEvidence = "go_model_query_evidence_v1"

func hasModelQueryEvidence(task Task) bool {
	var record struct {
		Version int    `json:"version"`
		Binding string `json:"binding"`
	}
	if json.Unmarshal(task.extra[modelQueryEvidence], &record) != nil || record.Version != 1 {
		return false
	}
	binding, err := modelIssueBinding(task)
	return err == nil && record.Binding == binding
}
func markModelQueryEvidence(task *Task) error {
	binding, err := modelIssueBinding(*task)
	if err != nil {
		return err
	}
	if task.extra == nil {
		task.extra = map[string]json.RawMessage{}
	}
	task.extra[modelQueryEvidence], err = json.Marshal(struct {
		Version int    `json:"version"`
		Binding string `json:"binding"`
	}{1, binding})
	return err
}
