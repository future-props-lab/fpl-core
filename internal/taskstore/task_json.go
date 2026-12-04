package taskstore

import (
	"encoding/json"
	"github.com/future-props-lab/fpl-kit/jsonio"
)

func (t Task) MarshalJSON() ([]byte, error) { type plain Task; return jsonio.Object(plain(t), t.extra) }
func (t *Task) UnmarshalJSON(raw []byte) error {
	type plain Task
	if err := json.Unmarshal(raw, (*plain)(t)); err != nil {
		return err
	}
	if err := json.Unmarshal(raw, &t.extra); err != nil {
		return err
	}
	for _, key := range []string{"id", "request", "connection", "status", "progress", "text", "result", "error", "provider_task_id", "result_url", "created_at", "updated_at", "execution_protocol", "go_credential_id", "execution_outcome"} {
		delete(t.extra, key)
	}
	return nil
}
