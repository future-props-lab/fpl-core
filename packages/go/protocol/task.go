package protocol

import "encoding/json"

type TaskEvent struct {
	Sequence  int64           `json:"seq"`
	Kind      string          `json:"kind"`
	Value     json.RawMessage `json:"value"`
	CreatedAt float64         `json:"created_at"`
}

type TaskError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// TaskOutcome records an executor acknowledgement separately from a user's
// cancellation. It never contains connection credentials or download URLs.
type TaskOutcome struct {
	Status     string          `json:"status"`
	Result     json.RawMessage `json:"result"`
	Error      *TaskError      `json:"error"`
	RecordedAt float64         `json:"recorded_at"`
}

// Task omits private connection snapshots and upstream download URLs.
type Task struct {
	ID             string          `json:"id"`
	Request        Execution       `json:"request"`
	Status         string          `json:"status"`
	Progress       int             `json:"progress"`
	Text           string          `json:"text"`
	Result         json.RawMessage `json:"result"`
	Error          *TaskError      `json:"error"`
	CreatedAt      float64         `json:"created_at"`
	UpdatedAt      float64         `json:"updated_at"`
	ProviderTaskID string          `json:"provider_task_id"`
	CanResume      bool            `json:"can_resume"`
	Outcome        *TaskOutcome    `json:"execution_outcome,omitempty"`
}
