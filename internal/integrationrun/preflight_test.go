package integrationrun

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/future-props-lab/fpl-core/internal/integrations"
)

func TestInvalidValidationPreparationRecordsFailedCheckWithoutExternalTask(t *testing.T) {
	m, tasks, repo, _, id, authority := fixture(t, "http://127.0.0.1:1/unused")
	m.deps.Preparer = prepareFunc(func(context.Context, integrations.ExecutionSnapshot, Request) (Invocation, error) {
		return nil, errors.New("synthetic private preparation details")
	})
	r := request(id)
	r.Operation = "validate"
	task, h, err := m.Start(context.Background(), authority, r)
	if err != nil || task.ID != "" || h == nil {
		t.Fatal(task, err)
	}
	result := wait(t, h)
	var value struct {
		Check struct {
			OK      bool
			Summary string
		}
	}
	if err = json.Unmarshal(result.Validation, &value); err != nil || value.Check.OK || value.Check.Summary == "" {
		t.Fatal(string(result.Validation), err)
	}
	row, err := repo.Record(context.Background(), "tool-apis", id)
	if err != nil || row["status"] != "failed" {
		t.Fatal(row, err)
	}
	if _, err = tasks.Find(context.Background(), "core", "", r.RequestID); err == nil {
		t.Fatal("pre-I/O validation failure created an external task")
	}
}
