package taskstore

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

func (t Task) MarshalJSON() ([]byte, error) { type plain Task; return jsonio.Object(plain(t), t.extra) }
func (t *Task) UnmarshalJSON(raw []byte) error {
	type plain Task
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value plain
	if err := decoder.Decode(&value); err != nil {
		return err
	}
	var trailing any
	if decoder.Decode(&trailing) != io.EOF {
		return fmt.Errorf("task contains trailing JSON")
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return fmt.Errorf("task must be an object")
	}
	*t = Task(value)
	t.extra = fields
	for _, key := range []string{"id", "request", "connection", "status", "progress", "text", "result", "error", "provider_task_id", "result_url", "created_at", "updated_at", "execution_protocol", "go_credential_id", "execution_outcome"} {
		delete(t.extra, key)
	}
	return nil
}
